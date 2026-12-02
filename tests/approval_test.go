package approval_test

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"tricky-ssh/internal/approval"
	"tricky-ssh/internal/console"
)

func TestNewToken(t *testing.T) {
	m, err := approval.New("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(m.Token()) != 48 {
		t.Fatalf("generated token length = %d, want 48", len(m.Token()))
	}

	if _, err := approval.New("short"); err == nil {
		t.Fatal("New accepted a short token")
	}

	m, err = approval.New("a-very-long-owner-password")
	if err != nil {
		t.Fatalf("New with explicit token: %v", err)
	}
	if !m.Authenticate("a-very-long-owner-password") {
		t.Fatal("Authenticate rejected the configured token")
	}
	if m.Authenticate("wrong") {
		t.Fatal("Authenticate accepted a wrong token")
	}
}

func TestEnsureIsIdempotent(t *testing.T) {
	m, _ := approval.New("owner-password-1234")
	first := m.Ensure("client-a", "10.0.0.1:1234", "browser")
	second := m.Ensure("client-a", "10.0.0.2:5678", "browser-2")

	if first.ID != second.ID {
		t.Fatalf("request id changed: %q then %q", first.ID, second.ID)
	}
	if second.Address != "10.0.0.1:1234" {
		t.Fatalf("address was overwritten: %q", second.Address)
	}
	if second.Status != approval.Pending {
		t.Fatalf("status = %q, want pending", second.Status)
	}
	if m.Approved("client-a") {
		t.Fatal("a new client is approved")
	}
}

func TestApproveAndDeny(t *testing.T) {
	m, _ := approval.New("owner-password-1234")
	req := m.Ensure("client-a", "10.0.0.1:1234", "browser")

	if !m.Approve(req.ID) {
		t.Fatal("Approve returned false")
	}
	if !m.Approved("client-a") {
		t.Fatal("client was not approved")
	}
	if got, _ := m.Status("client-a"); got.Status != approval.Approved || got.DecidedAt == nil {
		t.Fatalf("unexpected status after approve: %+v", got)
	}

	if !m.Deny(req.ID) {
		t.Fatal("Deny returned false")
	}
	if m.Approved("client-a") {
		t.Fatal("client is still approved after deny")
	}
	if got, _ := m.Status("client-a"); got.Status != approval.Denied {
		t.Fatalf("status after deny = %q, want denied", got.Status)
	}

	if m.Approve("missing") {
		t.Fatal("Approve accepted an unknown request")
	}
}

func TestRequestsOrderAndSnapshot(t *testing.T) {
	m, _ := approval.New("owner-password-1234")
	first := m.Ensure("client-a", "10.0.0.1:1", "a")
	second := m.Ensure("client-b", "10.0.0.2:2", "b")

	requests := m.Requests()
	if len(requests) != 2 || requests[0].ID != first.ID || requests[1].ID != second.ID {
		t.Fatalf("Requests = %+v", requests)
	}

	requests[0].Status = approval.Approved
	if got, _ := m.Status("client-a"); got.Status != approval.Pending {
		t.Fatal("Requests exposed the internal pointer")
	}
}

func TestNotifierFiresOnce(t *testing.T) {
	m, _ := approval.New("owner-password-1234")
	var seen []string
	m.SetNotifier(func(req approval.Request) { seen = append(seen, req.ID) })

	req := m.Ensure("client-a", "10.0.0.1:1", "a")
	m.Ensure("client-a", "10.0.0.1:1", "a")
	if len(seen) != 1 || seen[0] != req.ID {
		t.Fatalf("notifier calls = %v", seen)
	}
}

func TestClientID(t *testing.T) {
	id, err := approval.NewClientID()
	if err != nil {
		t.Fatalf("NewClientID: %v", err)
	}
	if !approval.ValidClientID(id) {
		t.Fatalf("generated id %q is not valid", id)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("z", 32), id + "0"} {
		if approval.ValidClientID(bad) {
			t.Fatalf("ValidClientID(%q) = true", bad)
		}
	}
}

func TestConsoleRunsApprovalCommands(t *testing.T) {
	m, _ := approval.New("owner-password-1234")
	req := m.Ensure("client-a", "10.0.0.1:1", "browser")

	c := console.New(io.Discard)
	m.RegisterConsole(c)

	if got := c.Execute("list", nil); !strings.Contains(got, req.ID) {
		t.Fatalf("list output = %q", got)
	}
	if got := c.Execute("approve", []string{req.ID}); !strings.Contains(got, "approved request") {
		t.Fatalf("approve output = %q", got)
	}
	if !m.Approved("client-a") {
		t.Fatal("console approve did not grant access")
	}
	if got := c.Execute("bogus", nil); !strings.Contains(got, "unknown command") {
		t.Fatalf("unknown command output = %q", got)
	}
}

func TestQueueIsBounded(t *testing.T) {
	const maxRequests = 1024
	m, _ := approval.New("owner-password-1234")
	for i := 0; i < maxRequests+50; i++ {
		m.Ensure(fmt.Sprintf("client-%d", i), "10.0.0.1:1", "a")
	}
	if got := len(m.Requests()); got > maxRequests {
		t.Fatalf("queue grew to %d, want <= %d", got, maxRequests)
	}
}

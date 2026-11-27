package app

import "testing"

func TestParseSSHServer(t *testing.T) {
	tests := []struct {
		input string
		host  string
		port  int
		user  string
		fail  bool
	}{
		{"localhost", "localhost", 0, "", false},
		{"localhost:2222", "localhost", 2222, "", false},
		{"root@example.com:22", "example.com", 22, "root", false},
		{"a@b@host", "host", 0, "a@b", false},
		{"[::1]:2222", "::1", 2222, "", false},
		{"[::1]", "::1", 0, "", false},
		{"::1", "::1", 0, "", false},
		{"host:22abc", "host:22abc", 0, "", false},
		{"", "", 0, "", true},
		{"@host", "", 0, "", true},
		{"host:0", "", 0, "", true},
		{"host:70000", "", 0, "", true},
		{"[::1", "", 0, "", true},
	}
	for _, test := range tests {
		host, port, user, err := parseSSHServer(test.input)
		if test.fail {
			if err == nil {
				t.Errorf("parseSSHServer(%q) unexpectedly succeeded", test.input)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseSSHServer(%q): %v", test.input, err)
			continue
		}
		if host != test.host || port != test.port || user != test.user {
			t.Errorf("parseSSHServer(%q) = (%q, %d, %q), want (%q, %d, %q)",
				test.input, host, port, user, test.host, test.port, test.user)
		}
	}
}

func TestShellSplit(t *testing.T) {
	got, err := shellSplit(`StrictHostKeyChecking=accept-new ProxyCommand="ssh -W %h:%p jump" -o Foo='bar baz'`)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"StrictHostKeyChecking=accept-new",
		"ProxyCommand=ssh -W %h:%p jump",
		"-o",
		"Foo=bar baz",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d fields, want %d: %q", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("field %d = %q, want %q", i, got[i], want[i])
		}
	}
	if _, err := shellSplit(`Foo="unterminated`); err == nil {
		t.Error("expected error for unterminated quote")
	}
}

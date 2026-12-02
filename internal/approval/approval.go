// Package approval implements the owner-approval gate for browser clients.
//
// When enabled, a browser is identified by an unguessable cookie and starts in
// the pending state. The server refuses every terminal/API request until the
// owner approves that request from the owner console or the owner web page.
package approval

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Status is the lifecycle state of a client request.
type Status string

const (
	Pending  Status = "pending"
	Approved Status = "approved"
	Denied   Status = "denied"
)

// maxRequests bounds the in-memory queue so an unauthenticated client cannot
// grow it without limit. Decided entries are evicted first; if the queue is
// still full, the oldest pending entry is dropped.
const maxRequests = 1024

// Request describes one browser asking for access. Client is intentionally not
// serialized: the owner sees the short request id, not the cookie secret.
type Request struct {
	ID          string     `json:"id"`
	Client      string     `json:"-"`
	Address     string     `json:"address"`
	UserAgent   string     `json:"user_agent"`
	RequestedAt time.Time  `json:"requested_at"`
	DecidedAt   *time.Time `json:"decided_at,omitempty"`
	Status      Status     `json:"status"`
}

// Manager tracks pending and decided client requests.
type Manager struct {
	mu       sync.Mutex
	token    string
	byClient map[string]*Request
	byID     map[string]*Request
	order    []string
	notify   func(Request)
}

// New creates a manager. An empty token generates a random owner password;
// a supplied token must be at least 16 characters so it is not trivially
// guessable.
func New(token string) (*Manager, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		generated, err := randomHex(24)
		if err != nil {
			return nil, err
		}
		token = generated
	} else if len(token) < 16 {
		return nil, fmt.Errorf("owner token must be at least 16 characters")
	}
	return &Manager{
		token:    token,
		byClient: make(map[string]*Request),
		byID:     make(map[string]*Request),
	}, nil
}

// Token returns the owner password used for the owner console and web page.
func (m *Manager) Token() string {
	return m.token
}

// Authenticate reports whether password matches the owner token.
func (m *Manager) Authenticate(password string) bool {
	return subtle.ConstantTimeCompare([]byte(password), []byte(m.token)) == 1
}

// SetNotifier registers a callback invoked when a new request is created. It is
// used to print an approval prompt on the server console.
func (m *Manager) SetNotifier(fn func(Request)) {
	m.mu.Lock()
	m.notify = fn
	m.mu.Unlock()
}

// Ensure returns the request for client, creating a pending one if needed.
func (m *Manager) Ensure(client, address, userAgent string) Request {
	m.mu.Lock()
	if req, ok := m.byClient[client]; ok {
		if req.Address == "" {
			req.Address = address
		}
		if req.UserAgent == "" {
			req.UserAgent = userAgent
		}
		copy := clone(req)
		m.mu.Unlock()
		return copy
	}

	m.pruneLocked()
	id := m.newIDLocked()
	req := &Request{
		ID:          id,
		Client:      client,
		Address:     address,
		UserAgent:   userAgent,
		RequestedAt: time.Now().UTC(),
		Status:      Pending,
	}
	m.byClient[client] = req
	m.byID[id] = req
	m.order = append(m.order, id)
	notify := m.notify
	copy := clone(req)
	m.mu.Unlock()

	if notify != nil {
		notify(copy)
	}
	return copy
}

// Status returns the current request for client.
func (m *Manager) Status(client string) (Request, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, ok := m.byClient[client]
	if !ok {
		return Request{}, false
	}
	return clone(req), true
}

// Approved reports whether client has been granted access.
func (m *Manager) Approved(client string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, ok := m.byClient[client]
	return ok && req.Status == Approved
}

// Requests returns a snapshot ordered by request time.
func (m *Manager) Requests() []Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Request, 0, len(m.order))
	for _, id := range m.order {
		if req, ok := m.byID[id]; ok {
			out = append(out, clone(req))
		}
	}
	return out
}

// clone returns a copy that does not share mutable fields with the stored
// request.
func clone(req *Request) Request {
	copy := *req
	if req.DecidedAt != nil {
		decided := *req.DecidedAt
		copy.DecidedAt = &decided
	}
	return copy
}

// Approve grants access to the request with the given id.
func (m *Manager) Approve(id string) bool {
	return m.decide(id, Approved)
}

// Deny revokes or refuses access to the request with the given id.
func (m *Manager) Deny(id string) bool {
	return m.decide(id, Denied)
}

func (m *Manager) decide(id string, status Status) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	req, ok := m.byID[id]
	if !ok {
		return false
	}
	req.Status = status
	now := time.Now().UTC()
	req.DecidedAt = &now
	return true
}

// NewClientID returns an unguessable identifier for the client cookie.
func NewClientID() (string, error) {
	return randomHex(16)
}

// ValidClientID reports whether id has the shape produced by NewClientID.
func ValidClientID(id string) bool {
	if len(id) != 32 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func (m *Manager) newIDLocked() string {
	for {
		id, err := randomHex(4)
		if err != nil {
			// crypto/rand failure is catastrophic; fall back to a unique
			// counter-ish value rather than panicking the server.
			id = fmt.Sprintf("%08x", time.Now().UnixNano())
		}
		if _, exists := m.byID[id]; !exists {
			return id
		}
	}
}

func (m *Manager) pruneLocked() {
	if len(m.order) < maxRequests {
		return
	}
	keep := m.order[:0]
	for _, id := range m.order {
		req, ok := m.byID[id]
		if ok && req.Status == Pending {
			keep = append(keep, id)
		} else if ok {
			delete(m.byID, id)
			delete(m.byClient, req.Client)
		}
	}
	m.order = keep
	if len(m.order) < maxRequests {
		return
	}
	// Still full of pending requests: drop the oldest.
	drop := len(m.order) - maxRequests + 1
	for _, id := range m.order[:drop] {
		if req, ok := m.byID[id]; ok {
			delete(m.byID, id)
			delete(m.byClient, req.Client)
		}
	}
	m.order = m.order[drop:]
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

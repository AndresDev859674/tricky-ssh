package pty

import (
	"sync"
	"time"
)

// SessionInfo is the JSON shape returned by /api/debug.
type SessionInfo struct {
	SID        string  `json:"sid"`
	Running    bool    `json:"running"`
	PID        int     `json:"pid"`
	FD         int     `json:"fd"`
	LastActive float64 `json:"last_active"`
}

// Manager holds all terminal sessions and the shared OpenSSH target.
type Manager struct {
	mu        sync.Mutex
	sessions  map[string]*session
	target    *SSHTarget
	workspace string
	env       []string
}

// NewManager creates a session manager and starts its stale-session collector.
func NewManager() *Manager {
	m := &Manager{
		sessions:  make(map[string]*session),
		workspace: WorkspaceDir(),
		env:       buildEnv(),
	}
	go m.cleanup()
	return m
}

// ConfigureSSH sets the OpenSSH server used by every new session.
func (m *Manager) ConfigureSSH(target *SSHTarget) {
	m.mu.Lock()
	m.target = target
	m.mu.Unlock()
	logf("ssh target configured: %s", target.String())
}

func (m *Manager) spawn(sid string, cols, rows int) (*session, error) {
	m.mu.Lock()
	target := m.target
	workspace := m.workspace
	env := m.env
	m.mu.Unlock()

	s, err := newSession(sid, target, cols, rows, workspace, env)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	old := m.sessions[sid]
	m.sessions[sid] = s
	m.mu.Unlock()
	if old != nil && old != s {
		old.Destroy()
	}
	return s, nil
}

// GetOrCreate returns a running session or spawns a new one (120x35).
func (m *Manager) GetOrCreate(sid string) (*session, error) {
	m.mu.Lock()
	if s, ok := m.sessions[sid]; ok && s.IsRunning() {
		s.Touch()
		m.mu.Unlock()
		return s, nil
	}
	m.mu.Unlock()
	return m.spawn(sid, 120, 35)
}

// Restart destroys the named session and spawns a fresh one with the given size.
func (m *Manager) Restart(sid string, cols, rows int) (*session, error) {
	m.Destroy(sid)
	return m.spawn(sid, cols, rows)
}

// Destroy terminates a session and removes it from the registry.
func (m *Manager) Destroy(sid string) {
	m.mu.Lock()
	s := m.sessions[sid]
	delete(m.sessions, sid)
	m.mu.Unlock()
	if s != nil {
		s.Destroy()
	}
}

// DebugInfo snapshots all sessions.
func (m *Manager) DebugInfo() []SessionInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	info := make([]SessionInfo, 0, len(m.sessions))
	for _, s := range m.sessions {
		info = append(info, s.Info())
	}
	return info
}

func (m *Manager) cleanup() {
	for {
		time.Sleep(30 * time.Second)
		now := time.Now()
		stale := []string{}
		m.mu.Lock()
		for sid, s := range m.sessions {
			if now.Sub(s.lastActiveTime()) > 600*time.Second || !s.IsRunning() {
				stale = append(stale, sid)
			}
		}
		m.mu.Unlock()
		for _, sid := range stale {
			m.Destroy(sid)
		}
	}
}

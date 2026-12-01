package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Manager owns one shared capture stream and fans it out to HTTP clients.
type Manager struct {
	cfg Config

	mu             sync.Mutex
	subscribers    map[uint64]chan []byte
	nextID         uint64
	gen            uint64
	stopCurrent    func()
	wake           chan struct{}
	status         Status
	disabledReason string
}

// New creates a manager. Call Start before serving HTTP requests.
func New(cfg Config) *Manager {
	return &Manager{
		cfg:         cfg,
		subscribers: make(map[uint64]chan []byte),
		wake:        make(chan struct{}, 1),
	}
}

// startupReason reports why capture must never start, or "" when it may run.
func (m *Manager) startupReason() string {
	switch strings.ToLower(strings.TrimSpace(m.cfg.Backend)) {
	case "off", "none", "disabled":
		return "audio backend disabled"
	}
	if m.cfg.Remote {
		host := strings.TrimSpace(m.cfg.SSHHost)
		if host == "" {
			host = "the remote SSH host"
		}
		return "audio capture is limited to the local SSH target; refusing to stream this machine's audio for " + host
	}
	return backendUnavailableReason(m.cfg.Backend)
}

// Start launches the supervisor. Capture remains idle until a client joins.
func (m *Manager) Start(ctx context.Context) {
	if reason := m.startupReason(); reason != "" {
		m.mu.Lock()
		m.disabledReason = reason
		m.mu.Unlock()
		m.setStatus(Status{Error: reason})
		logf("%s", reason)
		return
	}
	go m.supervise(ctx)
}

// DisabledReason returns the reason capture can never run, or "".
func (m *Manager) DisabledReason() string {
	m.mu.Lock()
	reason := m.disabledReason
	m.mu.Unlock()
	if reason == "" {
		reason = m.startupReason()
	}
	return reason
}

// Status returns a snapshot of the current backend and client count.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.status
	status.Clients = len(m.subscribers)
	reason := m.disabledReason
	if reason == "" {
		reason = m.startupReason()
	}
	if reason != "" {
		status.Disabled = true
		status.Running = false
		status.Error = reason
	}
	return status
}

func (m *Manager) setStatus(status Status) {
	m.mu.Lock()
	m.setStatusLocked(status)
	m.mu.Unlock()
}

func (m *Manager) setStatusLocked(status Status) {
	status.Clients = len(m.subscribers)
	m.status = status
}

func (m *Manager) signalWake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Subscribe registers a listener and returns its id and MP3 byte stream.
func (m *Manager) Subscribe() (uint64, <-chan []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := m.nextID
	m.nextID++
	ch := make(chan []byte, 16)
	m.subscribers[id] = ch
	m.signalWake()
	return id, ch
}

// Unsubscribe removes a listener and stops capture when the last one leaves.
func (m *Manager) Unsubscribe(id uint64) {
	m.mu.Lock()
	delete(m.subscribers, id)
	if len(m.subscribers) == 0 && m.stopCurrent != nil {
		m.stopCurrent()
	}
	m.signalWake()
	m.mu.Unlock()
}

func (m *Manager) waitForSubscribers(ctx context.Context) bool {
	for {
		m.mu.Lock()
		count := len(m.subscribers)
		m.mu.Unlock()
		if count > 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-m.wake:
		}
	}
}

func sleep(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (m *Manager) supervise(ctx context.Context) {
	backoff := time.Second
	for {
		if !m.waitForSubscribers(ctx) {
			return
		}

		capture, err := openCapture(m.cfg)
		if err != nil {
			m.setStatus(Status{Error: err.Error()})
			logf("capture failed to start: %v", err)
			if !sleep(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}
		backoff = time.Second

		quit := make(chan struct{})
		var once sync.Once
		stop := func() {
			once.Do(func() {
				close(quit)
				// Closing the capture unblocks a Read that is waiting for the
				// next MP3 frame so the stream is drained immediately when the
				// last client leaves.
				capture.Close()
			})
		}
		m.mu.Lock()
		m.gen++
		generation := m.gen
		m.stopCurrent = stop
		m.setStatusLocked(Status{Backend: capture.label, Running: true})
		// Every listener may have left while the backend was starting; do not
		// leave a capture running with nobody to receive it.
		if len(m.subscribers) == 0 {
			stop()
		}
		m.mu.Unlock()
		logf("%s started", capture.label)

		runErr := m.pump(ctx, capture.reader, quit)

		m.mu.Lock()
		if m.gen == generation {
			m.stopCurrent = nil
		}
		status := Status{Backend: capture.label}
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			status.Error = runErr.Error()
		}
		m.setStatusLocked(status)
		m.mu.Unlock()
		capture.Close()
		stop()
		logf("%s stopped: %v", capture.label, runErr)

		if ctx.Err() != nil {
			return
		}
		if !sleep(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff)
	}
}

func nextBackoff(current time.Duration) time.Duration {
	current *= 2
	if current > 10*time.Second {
		return 10 * time.Second
	}
	return current
}

func (m *Manager) pump(ctx context.Context, reader io.Reader, quit <-chan struct{}) error {
	buffer := make([]byte, 8192)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-quit:
			return nil
		default:
		}
		n, err := reader.Read(buffer)
		if n > 0 {
			m.broadcast(buffer[:n])
		}
		if err != nil {
			// Closing the stream is how stop() wakes this loop; that is a
			// clean shutdown, not a capture failure.
			select {
			case <-quit:
				return nil
			default:
			}
			if errors.Is(err, io.EOF) {
				return fmt.Errorf("audio source ended")
			}
			return err
		}
	}
}

func (m *Manager) broadcast(data []byte) {
	chunk := append([]byte(nil), data...)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ch := range m.subscribers {
		select {
		case ch <- chunk:
		default:
			// Drop the oldest queued chunk so slow clients stay live rather
			// than delaying the whole broadcast.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- chunk:
			default:
			}
		}
	}
}

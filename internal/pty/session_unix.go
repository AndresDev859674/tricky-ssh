//go:build !windows

package pty

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"

	"tricky-ssh/internal/security"
)

type readResult struct {
	data []byte
	err  error
}

// incrementalDecoder mirrors codecs.getincrementaldecoder("utf-8")("replace"):
// incomplete sequences are held until the next chunk arrives (or until EOF).
type incrementalDecoder struct {
	pending []byte
}

func (d *incrementalDecoder) Decode(data []byte) string {
	buf := make([]byte, 0, len(d.pending)+len(data))
	buf = append(buf, d.pending...)
	buf = append(buf, data...)
	d.pending = nil

	var out strings.Builder
	for len(buf) > 0 {
		// FullRune is true for invalid encodings too (they decode as a
		// one-byte RuneError), so only genuinely truncated sequences are
		// held for the next chunk.
		if !utf8.FullRune(buf) {
			d.pending = append(d.pending, buf...)
			break
		}
		r, size := utf8.DecodeRune(buf)
		out.WriteRune(r)
		buf = buf[size:]
	}
	return out.String()
}

func (d *incrementalDecoder) Final() string {
	if len(d.pending) == 0 {
		return ""
	}
	// Python emits one replacement character for a truncated sequence.
	s := "\uFFFD"
	d.pending = nil
	return s
}

// session is one PTY-backed terminal.
type session struct {
	sid string

	mu         sync.Mutex
	master     *os.File
	cmd        *exec.Cmd
	lastActive time.Time
	decoder    incrementalDecoder
	alive      bool
	destroyed  bool
	eof        bool

	output chan readResult
	done   chan struct{}
	exited chan struct{}

	guard     *security.MiningGuard
	blocked   bool
	inputTail []byte
}

func clamp(v, min, max int) int {
	if v < min {
		return min
	}
	if v > max {
		return max
	}
	return v
}

func newSession(sid string, target *SSHTarget, cols, rows int, workspace string, env []string) (*session, error) {
	master, slave, err := pty.Open()
	if err != nil {
		return nil, err
	}

	cols = clamp(cols, 10, 500)
	rows = clamp(rows, 5, 200)
	if err := pty.Setsize(master, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}); err != nil {
		logf("setsize failed sid=%s err=%v", sid, err)
	}

	command, err := resolveCommand(target)
	if err != nil {
		master.Close()
		slave.Close()
		return nil, err
	}

	cmd := exec.Command(command[0], command[1:]...)
	cmd.Env = env
	if workspace != "" && pathExists(workspace) {
		cmd.Dir = workspace
	}
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}

	logf("spawn sid=%s cmd=%v cwd=%s cols=%d rows=%d", sid, command, cmd.Dir, cols, rows)
	if err := cmd.Start(); err != nil {
		logf("spawn FAILED sid=%s cmd=%v err=%v", sid, command, err)
		master.Close()
		slave.Close()
		return nil, err
	}
	slave.Close()

	s := &session{
		sid:        sid,
		master:     master,
		cmd:        cmd,
		lastActive: time.Now(),
		alive:      true,
		output:     make(chan readResult, 256),
		done:       make(chan struct{}),
		exited:     make(chan struct{}),
	}
	if target != nil && target.BlockMining {
		s.guard = security.NewMiningGuard()
	}
	go s.pump()
	go func() {
		_ = cmd.Wait()
		close(s.exited)
	}()
	logf("spawned sid=%s pid=%d fd=%d", sid, cmd.Process.Pid, int(master.Fd()))
	return s, nil
}

func (s *session) push(result readResult) bool {
	select {
	case s.output <- result:
		return true
	case <-s.done:
		return false
	}
}

func (s *session) pump() {
	fd := s.master
	buf := make([]byte, 16384)
	for {
		n, err := fd.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])
			if !s.push(readResult{data: chunk}) {
				return
			}
		}
		if err != nil || n == 0 {
			s.mu.Lock()
			s.eof = true
			s.mu.Unlock()
			if err != nil && err.Error() != "EOF" {
				logf("read OSError sid=%s err=%v", s.sid, err)
			}
			s.push(readResult{err: err})
			return
		}
	}
}

func (s *session) isEOF() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.eof
}

func (s *session) IsRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.master == nil || s.cmd == nil || s.cmd.Process == nil {
		return false
	}
	select {
	case <-s.exited:
		return false
	default:
		return true
	}
}

func (s *session) Touch() {
	s.mu.Lock()
	s.lastActive = time.Now()
	s.mu.Unlock()
}

func (s *session) lastActiveTime() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastActive
}

// readOutput returns decoded output. The boolean reports EOF/no-more-data,
// matching the None return of Python's read_session_output.
func (s *session) ReadOutput(timeout time.Duration) (string, bool) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var first readResult
	select {
	case first = <-s.output:
	case <-timer.C:
		return "", s.isEOF() && !s.IsRunning()
	}

	chunks := make([][]byte, 0, 4)
	if len(first.data) > 0 {
		chunks = append(chunks, first.data)
	}
	reachedEOF := first.err != nil

	// Drain everything already buffered, like the Python select(..., timeout=0) loop.
drain:
	for {
		select {
		case result := <-s.output:
			if len(result.data) > 0 {
				chunks = append(chunks, result.data)
			}
			if result.err != nil {
				reachedEOF = true
			}
		default:
			break drain
		}
	}

	if len(chunks) == 0 {
		if reachedEOF || s.isEOF() {
			return s.finishDecoder(), true
		}
		return "", !s.IsRunning() && s.isEOF()
	}

	text := s.decode(bytes.Join(chunks, nil))
	if reachedEOF {
		text += s.finishDecoder()
	}
	if match := s.miningMatch([]byte(text)); match != "" {
		text += string(s.miningWarning(match))
		go s.Destroy()
	}
	return text, false
}

func (s *session) decode(data []byte) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.decoder.Decode(data)
}

func (s *session) finishDecoder() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.decoder.Final()
}

func (s *session) recordInput(data []byte) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inputTail = append(s.inputTail, data...)
	if len(s.inputTail) > 512 {
		s.inputTail = s.inputTail[len(s.inputTail)-512:]
	}
	return append([]byte(nil), s.inputTail...)
}

// miningMatch inspects session data and returns the indicator that triggered a
// block. Only the first match per session is reported.
func (s *session) miningMatch(data []byte) string {
	if s.guard == nil {
		return ""
	}
	match, ok := s.guard.Inspect(data)
	if !ok {
		return ""
	}
	s.mu.Lock()
	if s.blocked {
		s.mu.Unlock()
		return ""
	}
	s.blocked = true
	s.mu.Unlock()
	logf("blocked suspected cryptomining sid=%s match=%q", s.sid, match)
	return match
}

func (s *session) miningWarning(match string) []byte {
	return []byte(fmt.Sprintf("\r\n[tricky-ssh] blocked suspected cryptomining traffic (%s); session terminated.\r\n", match))
}

func (s *session) WriteInput(data []byte) bool {
	s.mu.Lock()
	fd := s.master
	running := s.isRunningLocked()
	s.mu.Unlock()
	if fd == nil || !running {
		return false
	}
	if match := s.miningMatch(s.recordInput(data)); match != "" {
		s.push(readResult{data: s.miningWarning(match)})
		go s.Destroy()
		return true
	}
	for len(data) > 0 {
		n, err := fd.Write(data)
		if err != nil || n == 0 {
			return false
		}
		data = data[n:]
	}
	return true
}

func (s *session) isRunningLocked() bool {
	if s.master == nil || s.cmd == nil || s.cmd.Process == nil {
		return false
	}
	select {
	case <-s.exited:
		return false
	default:
		return true
	}
}

func (s *session) SetSize(cols, rows int) error {
	s.mu.Lock()
	fd := s.master
	s.mu.Unlock()
	if fd == nil {
		return os.ErrClosed
	}
	return pty.Setsize(fd, &pty.Winsize{
		Rows: uint16(clamp(rows, 5, 200)),
		Cols: uint16(clamp(cols, 10, 500)),
	})
}

func (s *session) Info() SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	pid := 0
	fd := -1
	if s.cmd != nil && s.cmd.Process != nil {
		pid = s.cmd.Process.Pid
	}
	if s.master != nil {
		fd = int(s.master.Fd())
	}
	running := s.isRunningLocked()
	return SessionInfo{
		SID:        s.sid,
		Running:    running,
		PID:        pid,
		FD:         fd,
		LastActive: float64(s.lastActive.UnixNano()) / 1e9,
	}
}

func (s *session) Destroy() {
	s.mu.Lock()
	if s.destroyed {
		s.mu.Unlock()
		return
	}
	s.destroyed = true
	s.alive = false
	close(s.done)
	fd := s.master
	s.master = nil
	cmd := s.cmd
	s.mu.Unlock()

	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-s.exited:
		case <-time.After(time.Second):
			_ = cmd.Process.Kill()
			select {
			case <-s.exited:
			case <-time.After(time.Second):
			}
		}
	}
	if fd != nil {
		_ = fd.Close()
	}
}

//go:build windows

package pty

import (
	"errors"
	"time"
)

var errUnsupported = errors.New("pty unsupported on windows")

type session struct {
	sid string
}

func newSession(sid string, target *SSHTarget, cols, rows int, workspace string, env []string) (*session, error) {
	return nil, errUnsupported
}

func (s *session) IsRunning() bool                                 { return false }
func (s *session) Touch()                                          {}
func (s *session) lastActiveTime() time.Time                       { return time.Time{} }
func (s *session) ReadOutput(timeout time.Duration) (string, bool) { return "", true }
func (s *session) WriteInput(data []byte) bool                     { return false }
func (s *session) SetSize(cols, rows int) error                    { return errUnsupported }
func (s *session) Info() SessionInfo                               { return SessionInfo{SID: s.sid} }
func (s *session) Destroy()                                        {}

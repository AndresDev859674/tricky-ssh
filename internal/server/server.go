// Package server implements the tricky-ssh HTTP interface.
// It is a direct port of main.py's TerminalHandler and helpers.
package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"time"

	"tricky-ssh/internal/approval"
	"tricky-ssh/internal/audio"
	"tricky-ssh/internal/pty"
)

var logMu sync.Mutex

func logf(format string, args ...any) {
	if os.Getenv("TRICKY_DEBUG") == "0" {
		return
	}
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Fprintf(os.Stderr, "[%sZ] HTTP %s\n", time.Now().UTC().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

// Server serves the web terminal and its JSON API.
type Server struct {
	manager     *pty.Manager
	sound       *audio.Manager
	html        []byte
	appJS       []byte
	styleCSS    []byte
	welcomeHTML []byte
	imageServer http.Handler
	cdnServer   http.Handler
	approvals   *approval.Manager
	welcome     bool
	workspace   string
}

// New creates an HTTP server backed by the given session and audio managers.
func New(manager *pty.Manager, html []byte, appJS []byte, styleCSS []byte, welcomeHTML []byte, images fs.FS, cdnFS fs.FS, approvals *approval.Manager, welcome bool, sound *audio.Manager) *Server {
	if sound == nil {
		sound = audio.New(audio.Config{Backend: "off"})
	}
	var imageServer http.Handler
	if images != nil {
		imageServer = http.FileServer(http.FS(images))
	}
	var cdnServer http.Handler
	if cdnFS != nil {
		cdnServer = http.FileServer(http.FS(cdnFS))
	}
	return &Server{
		manager:     manager,
		sound:       sound,
		html:        html,
		appJS:       appJS,
		styleCSS:    styleCSS,
		welcomeHTML: welcomeHTML,
		imageServer: imageServer,
		cdnServer:   cdnServer,
		approvals:   approvals,
		welcome:     welcome,
		workspace:   pty.WorkspaceDir(),
	}
}

func writeJSON(w http.ResponseWriter, payload any, status int) {
	data, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func writeEmpty(w http.ResponseWriter, status int) {
	w.WriteHeader(status)
}

func sessionID(r *http.Request) string {
	if sid := r.URL.Query().Get("sid"); sid != "" {
		return sid
	}
	return "default_session"
}

func doubleUnquote(raw string) string {
	once, err := url.QueryUnescape(raw)
	if err != nil {
		return raw
	}
	twice, err := url.QueryUnescape(once)
	if err != nil {
		return once
	}
	return twice
}

func absPath(raw string) string {
	target, err := filepath.Abs(raw)
	if err != nil {
		return raw
	}
	return target
}

// confinePath resolves raw to an absolute path and reports whether it stays
// inside workspace. Symlinks that escape the workspace are rejected too, so a
// client cannot read or delete files outside the intended directory tree.
func confinePath(raw, workspace string) (string, bool) {
	target := absPath(doubleUnquote(raw))
	ws := absPath(workspace)
	if info, err := os.Lstat(target); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if real, err := filepath.EvalSymlinks(target); err == nil {
			target = real
		}
	}
	if target == ws || strings.HasPrefix(target, ws+string(os.PathSeparator)) {
		return target, true
	}
	return target, false
}

// ServeHTTP implements prefix-based routing with the same precedence as the
// original handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	logf("%s %s %s", r.RemoteAddr, r.Method, r.URL.RequestURI())
	if s.approvals != nil {
		if strings.HasPrefix(r.URL.Path, "/owner") {
			s.serveOwner(w, r)
			return
		}
		clientID := s.clientID(w, r)
		if !s.approvalAllowed(r) && !s.approvals.Approved(clientID) {
			s.denyUnapproved(w, clientID)
			return
		}
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		s.doGet(w, r)
	case http.MethodPost:
		s.doPost(w, r)
	default:
		http.Error(w, fmt.Sprintf("501 Unsupported method (%s)", r.Method), http.StatusNotImplemented)
	}
}

func (s *Server) doGet(w http.ResponseWriter, r *http.Request) {
	uri := r.URL.RequestURI()
	path := r.URL.Path
	sid := sessionID(r)

	switch {
	case strings.HasPrefix(uri, "/proxy/"):
		s.handleProxy(w, r)
	case uri == "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(s.html)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(s.html)
	case uri == "/app.js":
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(s.appJS)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(s.appJS)
	case uri == "/style.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(s.styleCSS)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(s.styleCSS)
	case path == "/api/welcome":
		writeJSON(w, struct {
			Enabled bool   `json:"enabled"`
			HTML    string `json:"html"`
		}{Enabled: s.welcome, HTML: string(s.welcomeHTML)}, http.StatusOK)
	case path == "/api/approval":
		s.approvalStatus(w, r)
	case strings.HasPrefix(path, "/api/disk_details"):
		writeJSON(w, diskDetails(s.workspace), http.StatusOK)
	case strings.HasPrefix(path, "/api/files/download_dir"):
		s.downloadDir(w, r)
	case strings.HasPrefix(path, "/api/files/download"):
		s.downloadFile(w, r)
	case strings.HasPrefix(path, "/api/files"):
		s.listFiles(w, r)
	case strings.HasPrefix(path, "/api/procs"):
		writeJSON(w, processes(), http.StatusOK)
	case strings.HasPrefix(path, "/api/stats"):
		writeJSON(w, systemStats(), http.StatusOK)
	case strings.HasPrefix(path, "/api/system"):
		writeJSON(w, systemSpecs(), http.StatusOK)
	case strings.HasPrefix(path, "/api/ping"):
		data := []byte("pong")
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	case strings.HasPrefix(path, "/api/debug"):
		cwd, _ := os.Getwd()
		shellPath := ""
		for _, candidate := range []string{"fish", "bash", "sh"} {
			if found, err := exec.LookPath(candidate); err == nil {
				shellPath = found
				break
			}
		}
		writeJSON(w, struct {
			OK        bool              `json:"ok"`
			Sessions  []pty.SessionInfo `json:"sessions"`
			CWD       string            `json:"cwd"`
			Workspace string            `json:"workspace"`
			ShellPath string            `json:"shell_path"`
		}{true, s.manager.DebugInfo(), cwd, s.workspace, shellPath}, http.StatusOK)
	case strings.HasPrefix(path, "/api/download"):
		root := filepath.Dir(s.workspace)
		if root == "" {
			root = "/"
		}
		member := filepath.Base(s.workspace)
		if member == "" || member == "." {
			member = "."
		}
		s.tarStream(w, root, member, "tricky-workspace.tar")
	case strings.HasPrefix(path, "/api/read"):
		sess, err := s.manager.GetOrCreate(sid)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		text, eof := sess.ReadOutput(400 * time.Millisecond)
		exited := eof && !sess.IsRunning()
		logf("/api/read sid=%s bytes=%d exited=%t running=%t", sid, len([]byte(text)), exited, sess.IsRunning())
		writeJSON(w, struct {
			Output string `json:"output"`
			Exited bool   `json:"exited"`
		}{text, exited}, http.StatusOK)
	case strings.HasPrefix(path, "/api/stream"):
		s.stream(w, r, sid)
	case strings.HasPrefix(path, "/api/audio/status"):
		writeJSON(w, s.sound.Status(), http.StatusOK)
	case strings.HasPrefix(path, "/api/audio"):
		s.audio(w, r)
	case path == "/favicon.ico":
		if s.imageServer == nil {
			http.NotFound(w, r)
			return
		}
		// Browsers ask for /favicon.ico by default even when index.html
		// declares a PNG icon, so point that legacy path at the real file.
		http.Redirect(w, r, "/images/favicon.png", http.StatusMovedPermanently)
	case strings.HasPrefix(path, "/images/"):
		if s.imageServer == nil {
			http.NotFound(w, r)
			return
		}
		http.StripPrefix("/images/", s.imageServer).ServeHTTP(w, r)
	case strings.HasPrefix(path, "/cdn/"):
		if s.cdnServer == nil {
			http.NotFound(w, r)
			return
		}
		http.StripPrefix("/cdn/", s.cdnServer).ServeHTTP(w, r)
	default:
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	}
}

type fileEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"is_dir"`
	Size  string `json:"size"`
}

type filesPayload struct {
	CurrentPath string      `json:"current_path"`
	ParentPath  *string     `json:"parent_path"`
	Files       []fileEntry `json:"files"`
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("path")
	if raw == "" {
		raw = s.workspace
	}
	target, ok := confinePath(raw, s.workspace)
	if !ok {
		writeEmpty(w, http.StatusForbidden)
		return
	}
	if info, err := os.Stat(target); err != nil || !info.IsDir() {
		target = s.workspace
	}

	entries, err := os.ReadDir(target)
	if err != nil {
		writeEmpty(w, http.StatusInternalServerError)
		return
	}
	files := make([]fileEntry, 0, len(entries))
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		size := "-"
		if !entry.IsDir() {
			size = formatBytes(info.Size())
		}
		files = append(files, fileEntry{
			Name: entry.Name(), Path: filepath.Join(target, entry.Name()), IsDir: entry.IsDir(), Size: size,
		})
	}
	sortFiles(files)
	var parent *string
	if target != "/" {
		p := filepath.Dir(target)
		parent = &p
	}
	writeJSON(w, filesPayload{CurrentPath: target, ParentPath: parent, Files: files}, http.StatusOK)
}

func sortFiles(files []fileEntry) {
	for i := 1; i < len(files); i++ {
		for j := i; j > 0; j-- {
			a, b := files[j-1], files[j]
			swap := a.IsDir == b.IsDir && strings.ToLower(a.Name) > strings.ToLower(b.Name)
			if !a.IsDir && b.IsDir {
				swap = true
			}
			if !swap {
				break
			}
			files[j-1], files[j] = files[j], files[j-1]
		}
	}
}

func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request) {
	target, ok := confinePath(r.URL.Query().Get("path"), s.workspace)
	if !ok {
		writeEmpty(w, http.StatusForbidden)
		return
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(target)))
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	w.WriteHeader(http.StatusOK)
	file, err := os.Open(target)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = io.Copy(w, file)
}

func (s *Server) downloadDir(w http.ResponseWriter, r *http.Request) {
	target, ok := confinePath(r.URL.Query().Get("path"), s.workspace)
	if !ok {
		writeEmpty(w, http.StatusForbidden)
		return
	}
	info, err := os.Stat(target)
	if err != nil || !info.IsDir() {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}
	clean := strings.TrimRight(target, "/")
	name := filepath.Base(clean)
	if name == "" || name == "." || name == "/" {
		name = "root"
	}
	root := filepath.Dir(clean)
	if root == "" {
		root = "/"
	}
	member := filepath.Base(clean)
	if member == "" || member == "." {
		member = "."
	}
	s.tarStream(w, root, member, name+".tar")
}

func (s *Server) tarStream(w http.ResponseWriter, root, member, filename string) {
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.WriteHeader(http.StatusOK)

	args := []string{
		"--ignore-failed-read", "--warning=no-file-changed", "-cf", "-",
		"--exclude=proc", "--exclude=sys", "--exclude=dev", "--exclude=run",
		"--exclude=tmp", "--exclude=mnt", "--exclude=media", "--exclude=lost+found",
		"-C", root, member,
	}
	cmd := exec.Command("tar", args...)
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return
	}
	if err := cmd.Start(); err != nil {
		return
	}
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 65536)
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				break
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if readErr != nil {
			break
		}
	}
	if cmd.Process != nil && cmd.ProcessState == nil {
		_ = cmd.Process.Kill()
	}
	_ = cmd.Wait()
}

func sseData(w http.ResponseWriter, flusher http.Flusher, payload any) bool {
	data, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
		return false
	}
	if flusher != nil {
		flusher.Flush()
	}
	return true
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request, sid string) {
	logf("/api/stream CONNECT sid=%s from=%s", sid, r.RemoteAddr)
	sess, err := s.manager.GetOrCreate(sid)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher, _ := w.(http.Flusher)
	if _, err := io.WriteString(w, ": connected\n\n"); err != nil {
		return
	}
	if flusher != nil {
		flusher.Flush()
	}

	lastKeepalive := time.Now()
	sentBytes := 0
	for {
		select {
		case <-r.Context().Done():
			logf("/api/stream DISCONNECT sid=%s", sid)
			return
		default:
		}
		text, eof := sess.ReadOutput(50 * time.Millisecond)
		if eof {
			if !sess.IsRunning() {
				if !sseData(w, flusher, struct {
					Output string `json:"output"`
				}{"\r\n[process exited]\r\n"}) {
					return
				}
				sentBytes++
			}
			logf("/api/stream END sid=%s sent=%d running=%t", sid, sentBytes, sess.IsRunning())
			return
		}
		if text != "" {
			if !sseData(w, flusher, struct {
				Output string `json:"output"`
			}{text}) {
				return
			}
			sentBytes += len(text)
		} else if time.Since(lastKeepalive) >= 10*time.Second {
			if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			lastKeepalive = time.Now()
		}
	}
}

func (s *Server) audio(w http.ResponseWriter, r *http.Request) {
	if reason := s.sound.DisabledReason(); reason != "" {
		http.Error(w, reason, http.StatusServiceUnavailable)
		return
	}

	flusher, _ := w.(http.Flusher)
	id, chunks := s.sound.Subscribe()
	defer s.sound.Unsubscribe(id)
	logf("/api/audio SUBSCRIBE id=%d clients=%d", id, s.sound.Status().Clients)
	defer logf("/api/audio DISCONNECT id=%d", id)

	// Wait for the first frame (or a failed start) before committing to a
	// 200 response. A backend that is installed but cannot run (missing
	// daemon, device, or runtime library) would otherwise leave the browser
	// waiting forever on an empty stream.
	var first []byte
	select {
	case <-r.Context().Done():
		return
	case chunk, ok := <-chunks:
		if !ok {
			http.Error(w, "audio capture stopped", http.StatusServiceUnavailable)
			return
		}
		first = chunk
	case <-time.After(10 * time.Second):
		// Auto mode may spend a few seconds probing each backend before it
		// reports a failure, so allow a generous window before giving up.
		if status := s.sound.Status(); status.Error != "" && !status.Running {
			http.Error(w, status.Error, http.StatusServiceUnavailable)
			return
		}
	}

	w.Header().Set("Content-Type", "audio/mpeg")
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	if len(first) > 0 {
		if _, err := w.Write(first); err != nil {
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case chunk, ok := <-chunks:
			if !ok {
				return
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func (s *Server) handleProxy(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(r.URL.RequestURI(), "/", 4)
	port := ""
	if len(parts) >= 3 && isDigits(parts[2]) {
		port = parts[2]
	} else {
		http.Error(w, "Invalid proxy path format. Use /proxy/<port>/", http.StatusBadRequest)
		return
	}
	subpath := "/"
	if len(parts) > 3 {
		subpath = "/" + parts[3]
	}
	targetURL := "http://127.0.0.1:" + port + subpath

	var body io.Reader
	if r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch {
		data, err := io.ReadAll(io.LimitReader(r.Body, r.ContentLength))
		if err == nil {
			body = bytes.NewReader(data)
		}
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, body)
	if err != nil {
		proxyError(w, port)
		return
	}
	for key, values := range r.Header {
		lower := strings.ToLower(key)
		if lower == "host" || lower == "connection" {
			continue
		}
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			resp.Body.Close()
		}
		proxyError(w, port)
		return
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		proxyError(w, port)
		return
	}
	for key, values := range resp.Header {
		lower := strings.ToLower(key)
		if lower == "transfer-encoding" || lower == "content-length" || lower == "connection" {
			continue
		}
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(data)
}

func proxyError(w http.ResponseWriter, port string) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusBadGateway)
	if port == "" {
		_, _ = io.WriteString(w, "Proxy Error.")
	} else {
		_, _ = io.WriteString(w, "Proxy Error: Could not connect to local service on port "+port+".")
	}
}

func decodeJSON(r *http.Request, target any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(target)
}

func jsonInt(raw json.RawMessage, fallback int) int {
	if len(raw) == 0 {
		return fallback
	}
	var n int
	if err := json.Unmarshal(raw, &n); err == nil {
		return n
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		if value, err := strconv.Atoi(text); err == nil {
			return value
		}
	}
	return fallback
}

func (s *Server) doPost(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	sid := sessionID(r)
	switch {
	case strings.HasPrefix(r.URL.RequestURI(), "/proxy/"):
		s.handleProxy(w, r)
	case strings.HasPrefix(path, "/api/files/delete"):
		var data struct {
			Path string `json:"path"`
		}
		if err := decodeJSON(r, &data); err != nil {
			writeEmpty(w, http.StatusBadRequest)
			return
		}
		target, ok := confinePath(data.Path, s.workspace)
		if !ok {
			writeEmpty(w, http.StatusForbidden)
			return
		}
		if info, err := os.Stat(target); err == nil {
			if info.IsDir() {
				_ = os.RemoveAll(target)
			} else {
				_ = os.Remove(target)
			}
		}
		writeEmpty(w, http.StatusOK)
	case strings.HasPrefix(path, "/api/kill"):
		var data struct {
			PID json.RawMessage `json:"pid"`
		}
		if err := decodeJSON(r, &data); err != nil {
			writeEmpty(w, http.StatusBadRequest)
			return
		}
		pid := jsonInt(data.PID, 0)
		if pid > 1 {
			_ = killPID(pid)
		}
		writeEmpty(w, http.StatusOK)
	case strings.HasPrefix(path, "/api/upload"):
		s.upload(w, r)
	case strings.HasPrefix(path, "/api/input"):
		var data struct {
			Input string `json:"input"`
		}
		if err := decodeJSON(r, &data); err != nil {
			writeEmpty(w, http.StatusBadRequest)
			return
		}
		sess, err := s.manager.GetOrCreate(sid)
		if err != nil {
			writeEmpty(w, http.StatusBadRequest)
			return
		}
		ok := true
		if data.Input != "" {
			ok = sess.WriteInput([]byte(data.Input))
		}
		logf("/api/input sid=%s bytes=%d ok=%t running=%t", sid, len([]byte(data.Input)), ok, sess.IsRunning())
		writeEmpty(w, http.StatusOK)
	case strings.HasPrefix(path, "/api/resize"):
		var data struct {
			Cols json.RawMessage `json:"cols"`
			Rows json.RawMessage `json:"rows"`
		}
		if err := decodeJSON(r, &data); err != nil {
			writeEmpty(w, http.StatusBadRequest)
			return
		}
		cols := jsonInt(data.Cols, 80)
		rows := jsonInt(data.Rows, 24)
		sess, err := s.manager.GetOrCreate(sid)
		if err != nil {
			writeEmpty(w, http.StatusBadRequest)
			return
		}
		if err := sess.SetSize(cols, rows); err != nil {
			logf("/api/resize ERROR sid=%s err=%v", sid, err)
		}
		logf("/api/resize sid=%s cols=%d rows=%d", sid, cols, rows)
		writeEmpty(w, http.StatusOK)
	case strings.HasPrefix(path, "/api/restart"):
		var data struct {
			Cols json.RawMessage `json:"cols"`
			Rows json.RawMessage `json:"rows"`
		}
		if r.ContentLength != 0 {
			if err := decodeJSON(r, &data); err != nil {
				writeEmpty(w, http.StatusInternalServerError)
				return
			}
		}
		cols := jsonInt(data.Cols, 120)
		rows := jsonInt(data.Rows, 35)
		logf("/api/restart sid=%s cols=%d rows=%d", sid, cols, rows)
		if _, err := s.manager.Restart(sid, cols, rows); err != nil {
			logf("/api/restart ERROR sid=%s err=%v", sid, err)
			writeEmpty(w, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"status":"ok"}`)
	default:
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
	}
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	rawName := r.Header.Get("X-File-Name")
	if rawName == "" {
		rawName = "uploaded_file"
	}
	name := doubleUnquote(rawName)
	rawTarget := r.URL.Query().Get("target_dir")
	if rawTarget == "" {
		rawTarget = s.workspace
	}
	targetDir, ok := confinePath(rawTarget, s.workspace)
	if !ok {
		writeEmpty(w, http.StatusForbidden)
		return
	}
	filepath := filepath.Join(targetDir, filepath.Base(name))

	file, err := os.Create(filepath)
	if err != nil {
		writeEmpty(w, http.StatusInternalServerError)
		return
	}
	defer file.Close()
	remaining := r.ContentLength
	buf := make([]byte, 65536)
	for remaining > 0 {
		chunk := int64(len(buf))
		if remaining < chunk {
			chunk = remaining
		}
		n, err := io.ReadFull(r.Body, buf[:chunk])
		if n > 0 {
			if _, writeErr := file.Write(buf[:n]); writeErr != nil {
				writeEmpty(w, http.StatusInternalServerError)
				return
			}
		}
		remaining -= int64(n)
		if err != nil {
			break
		}
	}
	writeJSON(w, struct {
		Status string `json:"status"`
	}{"ok"}, http.StatusOK)
}

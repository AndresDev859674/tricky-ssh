// Package audio provides a shared, on-demand system-audio capture layer.
//
// The old implementation spawned an ffmpeg process for every HTTP client and
// captured the default PulseAudio source (usually a microphone). This package
// instead selects a sink-monitor backend once, captures the audio currently
// being played, encodes it once, and fans the resulting MP3 stream out to all
// listeners. Nothing is captured while no client is connected.
package audio

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config controls backend selection and encoder settings.
type Config struct {
	Backend  string // auto, pipewire, pulse, alsa, off
	Device   string // explicit PipeWire node / Pulse source / ALSA device
	Rate     int
	Channels int
	Bitrate  string
	Volume   string
}

// ConfigFromEnv reads the TRICKY_AUDIO_* environment variables.
func ConfigFromEnv() Config {
	backend := strings.TrimSpace(os.Getenv("TRICKY_AUDIO_BACKEND"))
	if backend == "" {
		backend = "auto"
	}
	rate := envInt("TRICKY_AUDIO_RATE", 44100)
	if rate < 8000 || rate > 192000 {
		rate = 44100
	}
	channels := envInt("TRICKY_AUDIO_CHANNELS", 2)
	if channels < 1 || channels > 8 {
		channels = 2
	}
	bitrate := strings.TrimSpace(os.Getenv("TRICKY_AUDIO_BITRATE"))
	if bitrate == "" {
		bitrate = "128k"
	}
	volume := strings.TrimSpace(os.Getenv("TRICKY_AUDIO_VOLUME"))
	if volume == "" {
		// The old 2.5 gain clipped normal playback and sounded like static.
		volume = "1.0"
	}
	return Config{
		Backend:  backend,
		Device:   strings.TrimSpace(os.Getenv("TRICKY_AUDIO_DEVICE")),
		Rate:     rate,
		Channels: channels,
		Bitrate:  bitrate,
		Volume:   volume,
	}
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func logf(format string, args ...any) {
	if os.Getenv("TRICKY_DEBUG") == "0" {
		return
	}
	ts := time.Now().UTC().Format("2006-01-02 15:04:05")
	fmt.Fprintf(os.Stderr, "[%sZ] [audio] %s\n", ts, fmt.Sprintf(format, args...))
}

// Status is the JSON shape returned by /api/audio/status.
type Status struct {
	Backend string `json:"backend"`
	Running bool   `json:"running"`
	Clients int    `json:"clients"`
	Error   string `json:"error,omitempty"`
}

// Pipeline owns the capture/encoder processes and the final MP3 stream.
type Pipeline struct {
	cmds   []*exec.Cmd
	stdout io.ReadCloser
	label  string
}

// Close terminates every process in the pipeline.
func (p *Pipeline) Close() {
	for i := len(p.cmds) - 1; i >= 0; i-- {
		if cmd := p.cmds[i]; cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}
	for _, cmd := range p.cmds {
		_ = cmd.Wait()
	}
	if p.stdout != nil {
		_ = p.stdout.Close()
	}
}

// Backend starts a capture pipeline for one audio driver.
type Backend interface {
	Name() string
	Open(ctx context.Context, cfg Config) (*Pipeline, error)
}

type pipewireBackend struct{}
type pulseBackend struct{}
type alsaBackend struct{}

func (*pipewireBackend) Name() string { return "pipewire" }
func (*pulseBackend) Name() string    { return "pulse" }
func (*alsaBackend) Name() string     { return "alsa" }

var defaultSinkPattern = regexp.MustCompile(`\*\s+(\d+)\.`)

func hasCommand(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func commandOutput(ctx context.Context, name string, args ...string) string {
	limited, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(limited, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func quotedField(line string) string {
	start := strings.IndexByte(line, '"')
	if start < 0 {
		return ""
	}
	rest := line[start+1:]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// pipeWireTarget converts a wpctl node id into a target that pw-record
// understands. --target takes the object serial (or node name), NOT the id
// printed by wpctl; passing the id silently selects a different node such as
// a microphone, which sounds like static.
func pipeWireTarget(ctx context.Context, id string) string {
	info := commandOutput(ctx, "pw-cli", "info", id)
	for _, line := range strings.Split(info, "\n") {
		if strings.Contains(line, "object.serial") {
			if serial := quotedField(line); serial != "" {
				return serial
			}
		}
	}
	for _, line := range strings.Split(info, "\n") {
		if strings.Contains(line, "node.name") {
			if name := quotedField(line); name != "" {
				return name
			}
		}
	}
	return ""
}

// defaultPipeWireSink resolves the starred sink in `wpctl status` to a
// pw-record target. An empty result means PipeWire cannot be used safely.
func defaultPipeWireSink(ctx context.Context) string {
	status := commandOutput(ctx, "wpctl", "status")
	if status == "" {
		return ""
	}
	section := status
	if index := strings.Index(section, "Sinks:"); index >= 0 {
		section = section[index:]
	}
	if index := strings.Index(section, "Sources:"); index >= 0 {
		section = section[:index]
	}
	match := defaultSinkPattern.FindStringSubmatch(section)
	if len(match) != 2 {
		return ""
	}
	return pipeWireTarget(ctx, match[1])
}

func pulseSources(ctx context.Context) []string {
	out := commandOutput(ctx, "pactl", "list", "short", "sources")
	sources := make([]string, 0)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) >= 2 && strings.TrimSpace(fields[1]) != "" {
			sources = append(sources, strings.TrimSpace(fields[1]))
		}
	}
	return sources
}

func defaultPulseSink(ctx context.Context) string {
	if out := commandOutput(ctx, "pactl", "get-default-sink"); out != "" {
		return strings.TrimSpace(out)
	}
	info := commandOutput(ctx, "pactl", "info")
	for _, line := range strings.Split(info, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "Default Sink:") {
			return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "Default Sink:"))
		}
	}
	return ""
}

// pulseDevice selects a monitor of the default sink so system playback is
// captured instead of the default microphone.
func pulseDevice(ctx context.Context, cfg Config) string {
	if cfg.Device != "" {
		return cfg.Device
	}
	sources := pulseSources(ctx)
	if sink := defaultPulseSink(ctx); sink != "" {
		monitor := sink + ".monitor"
		for _, source := range sources {
			if source == monitor {
				return monitor
			}
		}
	}
	for _, source := range sources {
		if strings.HasSuffix(source, ".monitor") {
			return source
		}
	}
	return "default"
}

func encoderArgs(cfg Config, inputArgs []string) []string {
	args := []string{
		"-hide_banner", "-loglevel", "error",
	}
	args = append(args, inputArgs...)
	args = append(args,
		"-acodec", "libmp3lame",
		"-b:a", cfg.Bitrate,
		// The limiter keeps a user-requested gain from hard-clipping into
		// crackling distortion.
		"-af", "volume="+cfg.Volume+",alimiter=limit=0.95:level=false",
		"-f", "mp3", "-",
	)
	return args
}

func newEncoder(ctx context.Context, cfg Config, inputArgs []string, label string, stdin io.Reader) (*Pipeline, error) {
	encoder := exec.CommandContext(ctx, "ffmpeg", encoderArgs(cfg, inputArgs)...)
	encoder.Stdin = stdin
	encoder.Stderr = io.Discard
	stdout, err := encoder.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := encoder.Start(); err != nil {
		return nil, err
	}
	return &Pipeline{cmds: []*exec.Cmd{encoder}, stdout: stdout, label: label}, nil
}

// pipeWireCaptureArgs builds the pw-record command. --raw is essential:
// without it pw-record wraps the samples in a 24-bit AU container, which the
// ffmpeg s16le decoder turns into loud hiss/static.
func pipeWireCaptureArgs(cfg Config, target string) []string {
	return []string{
		"--raw",
		"--target", target,
		"--format", "s16",
		"--rate", strconv.Itoa(cfg.Rate),
		"--channels", strconv.Itoa(cfg.Channels),
		"-",
	}
}

// pipeWireDevice accepts a serial, a node name, or a wpctl node id and
// normalizes numeric node ids to the serial pw-record expects.
func pipeWireDevice(ctx context.Context, cfg Config) string {
	device := strings.TrimSpace(cfg.Device)
	if device == "" {
		return defaultPipeWireSink(ctx)
	}
	if _, err := strconv.Atoi(device); err == nil {
		if resolved := pipeWireTarget(ctx, device); resolved != "" {
			return resolved
		}
	}
	return device
}

func (*pipewireBackend) Open(ctx context.Context, cfg Config) (*Pipeline, error) {
	target := pipeWireDevice(ctx, cfg)
	if target == "" {
		return nil, fmt.Errorf("could not determine the default PipeWire sink; set TRICKY_AUDIO_DEVICE")
	}

	capture := exec.CommandContext(ctx, "pw-record", pipeWireCaptureArgs(cfg, target)...)
	capture.Stderr = io.Discard
	captureOut, err := capture.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := capture.Start(); err != nil {
		return nil, err
	}

	inputArgs := []string{
		"-f", "s16le",
		"-ar", strconv.Itoa(cfg.Rate),
		"-ac", strconv.Itoa(cfg.Channels),
		"-i", "-",
	}
	pipeline, err := newEncoder(ctx, cfg, inputArgs, "pipewire:"+target, captureOut)
	if err != nil {
		_ = capture.Process.Kill()
		_ = capture.Wait()
		return nil, err
	}
	pipeline.cmds = append([]*exec.Cmd{capture}, pipeline.cmds...)
	return pipeline, nil
}

func (*pulseBackend) Open(ctx context.Context, cfg Config) (*Pipeline, error) {
	device := pulseDevice(ctx, cfg)
	inputArgs := []string{"-f", "pulse", "-i", device}
	return newEncoder(ctx, cfg, inputArgs, "pulse:"+device, nil)
}

func (*alsaBackend) Open(ctx context.Context, cfg Config) (*Pipeline, error) {
	device := cfg.Device
	if device == "" {
		device = "default"
	}
	inputArgs := []string{"-f", "alsa", "-i", device}
	return newEncoder(ctx, cfg, inputArgs, "alsa:"+device, nil)
}

// SelectBackend chooses a backend from configuration and installed tools.
func SelectBackend(ctx context.Context, cfg Config) (Backend, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.Backend)) {
	case "", "auto":
		if hasCommand("pw-record") && (cfg.Device != "" || defaultPipeWireSink(ctx) != "") {
			return &pipewireBackend{}, nil
		}
		if hasCommand("pactl") {
			return &pulseBackend{}, nil
		}
		return &alsaBackend{}, nil
	case "pipewire", "pw":
		if !hasCommand("pw-record") {
			return nil, fmt.Errorf("PipeWire backend requires pw-record")
		}
		return &pipewireBackend{}, nil
	case "pulse", "pulseaudio", "pa":
		return &pulseBackend{}, nil
	case "alsa":
		return &alsaBackend{}, nil
	case "off", "none", "disabled":
		return nil, nil
	default:
		return nil, fmt.Errorf("unknown audio backend %q (use auto, pipewire, pulse, alsa, or off)", cfg.Backend)
	}
}

// Manager owns one shared capture pipeline and fans it out to HTTP clients.
type Manager struct {
	cfg Config

	mu          sync.Mutex
	subscribers map[uint64]chan []byte
	nextID      uint64
	gen         uint64
	stopCurrent func()
	wake        chan struct{}
	status      Status
}

// New creates a manager. Call Start before serving HTTP requests.
func New(cfg Config) *Manager {
	return &Manager{
		cfg:         cfg,
		subscribers: make(map[uint64]chan []byte),
		wake:        make(chan struct{}, 1),
	}
}

// Start launches the supervisor. Capture remains idle until a client joins.
func (m *Manager) Start(ctx context.Context) {
	if strings.EqualFold(m.cfg.Backend, "off") ||
		strings.EqualFold(m.cfg.Backend, "none") ||
		strings.EqualFold(m.cfg.Backend, "disabled") {
		m.setStatus(Status{Error: "audio backend disabled"})
		return
	}
	go m.supervise(ctx)
}

// Status returns a snapshot of the current backend and client count.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	status := m.status
	status.Clients = len(m.subscribers)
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

		backend, err := SelectBackend(ctx, m.cfg)
		if err == nil && backend == nil {
			m.setStatus(Status{Error: "audio backend disabled"})
			if !sleep(ctx, backoff) {
				return
			}
			continue
		}
		if err != nil {
			m.setStatus(Status{Error: err.Error()})
			logf("backend selection failed: %v", err)
			if !sleep(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}

		pipeline, err := backend.Open(ctx, m.cfg)
		if err != nil {
			m.setStatus(Status{Error: err.Error()})
			logf("%s failed to start: %v", backend.Name(), err)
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
				// Unblock a Read that is waiting for the next MP3 frame so the
				// pipe is drained immediately when the last client leaves.
				if pipeline.stdout != nil {
					_ = pipeline.stdout.Close()
				}
			})
		}
		m.mu.Lock()
		m.gen++
		generation := m.gen
		m.stopCurrent = stop
		m.setStatusLocked(Status{Backend: pipeline.label, Running: true})
		// Every listener may have left while the backend was starting; do not
		// leave a capture running with nobody to receive it.
		if len(m.subscribers) == 0 {
			stop()
		}
		m.mu.Unlock()
		logf("%s started", pipeline.label)

		runErr := m.pump(ctx, pipeline.stdout, quit)

		m.mu.Lock()
		if m.gen == generation {
			m.stopCurrent = nil
		}
		status := Status{Backend: pipeline.label}
		if runErr != nil && !errors.Is(runErr, context.Canceled) {
			status.Error = runErr.Error()
		}
		m.setStatusLocked(status)
		m.mu.Unlock()
		pipeline.Close()
		stop()
		logf("%s stopped: %v", pipeline.label, runErr)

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
			// Closing the pipe is how stop() wakes this loop; that is a clean
			// shutdown, not a capture failure.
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

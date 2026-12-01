// Package audio provides a shared, on-demand system-audio capture layer.
//
// Capture and MP3 encoding are implemented in C (internal/audio/*.c) so the
// package can talk to PipeWire, PulseAudio, and ALSA directly instead of
// spawning pw-record/pactl/ffmpeg. The Go side only supervises the shared
// stream and fans it out to HTTP listeners.
//
// Audio is deliberately restricted to the machine that the terminal's SSH
// sessions connect to. When the SSH target is a different machine, capture is
// refused: streaming the web server's own audio would leak whatever the host
// is playing instead of the audio belonging to the SSH session.
package audio

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Config controls backend selection and encoder settings.
type Config struct {
	Backend  string // auto, pipewire, pulse, alsa, off
	Device   string // explicit PipeWire target / Pulse source / ALSA device
	Rate     int
	Channels int
	Bitrate  string
	Volume   string

	// SSHHost is the host the PTY sessions connect to. Remote is true when
	// that host is not this machine; in that case capture is refused.
	SSHHost string
	Remote  bool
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

// bitrateKbps converts values such as "128k" or "192" to a lame bitrate.
func bitrateKbps(raw string) int {
	value := strings.ToLower(strings.TrimSpace(raw))
	value = strings.TrimSuffix(value, "kbps")
	value = strings.TrimSuffix(value, "k")
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < 32 || n > 320 {
		return 128
	}
	return n
}

// volumeGain accepts a positive gain factor and rejects nonsense.
func volumeGain(raw string) float64 {
	value, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || value <= 0 || value > 16 {
		return 1.0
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
	Backend  string `json:"backend"`
	Running  bool   `json:"running"`
	Clients  int    `json:"clients"`
	Error    string `json:"error,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

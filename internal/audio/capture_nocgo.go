//go:build !cgo || !linux

package audio

import "fmt"

func backendUnavailableReason(string) string {
	return "audio capture requires a cgo build on Linux; this build cannot capture system audio"
}

func openCapture(cfg Config) (*capture, error) {
	return nil, fmt.Errorf("audio capture requires a cgo build on Linux with the PipeWire, PulseAudio, or ALSA runtime libraries")
}

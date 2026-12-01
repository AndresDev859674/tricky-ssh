//go:build !cgo

package audio

import "fmt"

func openCapture(cfg Config) (*capture, error) {
	return nil, fmt.Errorf("audio capture requires cgo and the PipeWire, PulseAudio, ALSA, and LAME development libraries")
}

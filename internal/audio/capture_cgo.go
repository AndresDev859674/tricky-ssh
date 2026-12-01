//go:build cgo && linux

package audio

/*
#cgo CFLAGS: -std=c11 -O2 -Wall -Wextra -Wno-unused-parameter -D_GNU_SOURCE -D_REENTRANT -fno-strict-aliasing -pthread
#cgo CFLAGS: -I/usr/include/pipewire-0.3 -I/usr/include/spa-0.2 -I/usr/local/include/pipewire-0.3 -I/usr/local/include/spa-0.2
#cgo LDFLAGS: -ldl -lm -pthread
#include <stdlib.h>
#include "audio.h"
*/
import "C"

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

// backendUnavailableReason reports why the configured backend can never
// start in this build, or "" when it may run. It only considers compile-time
// support; a compiled-in backend can still fail at runtime if its daemon or
// shared library is missing.
func backendUnavailableReason(backend string) string {
	mask := int(C.ts_audio_native_backends())
	if mask == 0 {
		return "this build has no native audio backend; install the PipeWire, PulseAudio, or ALSA development headers and rebuild"
	}
	switch strings.ToLower(strings.TrimSpace(backend)) {
	case "", "auto":
		return ""
	case "pipewire", "pw":
		if mask&C.TS_AUDIO_BACKEND_PIPEWIRE == 0 {
			return "PipeWire capture support was not compiled into this build; install the PipeWire development headers and rebuild"
		}
	case "pulse", "pulseaudio", "pa":
		if mask&C.TS_AUDIO_BACKEND_PULSE == 0 {
			return "PulseAudio capture support was not compiled into this build; install the PulseAudio development headers and rebuild"
		}
	case "alsa":
		if mask&C.TS_AUDIO_BACKEND_ALSA == 0 {
			return "ALSA capture support was not compiled into this build; install the ALSA development headers and rebuild"
		}
	}
	return ""
}

func openCapture(cfg Config) (*capture, error) {
	cBackend := C.CString(cfg.Backend)
	defer C.free(unsafe.Pointer(cBackend))
	cDevice := C.CString(cfg.Device)
	defer C.free(unsafe.Pointer(cDevice))

	ccfg := C.ts_audio_config{
		backend:      cBackend,
		device:       cDevice,
		rate:         C.int(cfg.Rate),
		channels:     C.int(cfg.Channels),
		bitrate_kbps: C.int(bitrateKbps(cfg.Bitrate)),
		volume:       C.double(volumeGain(cfg.Volume)),
	}

	var errBuf [512]C.char
	handle := C.ts_audio_open(&ccfg, &errBuf[0], C.size_t(len(errBuf)))
	if handle == nil {
		message := C.GoString(&errBuf[0])
		if message == "" {
			message = "could not open audio capture"
		}
		return nil, fmt.Errorf("%s", message)
	}

	fd := C.ts_audio_fd(handle)
	if fd < 0 {
		C.ts_audio_close(handle)
		return nil, fmt.Errorf("audio capture did not provide a stream")
	}
	// The C side hands the read end to Go. Make it pollable so closing the
	// file from another goroutine wakes a blocked Read.
	if err := syscall.SetNonblock(int(fd), true); err != nil {
		C.ts_audio_close(handle)
		_ = syscall.Close(int(fd))
		return nil, fmt.Errorf("could not configure audio stream: %w", err)
	}
	file := os.NewFile(uintptr(fd), "tricky-audio")
	if file == nil {
		C.ts_audio_close(handle)
		_ = syscall.Close(int(fd))
		return nil, fmt.Errorf("could not wrap audio stream")
	}

	label := C.GoString(C.ts_audio_label(handle))
	if label == "" {
		label = "audio"
	}
	return &capture{
		reader: file,
		label:  label,
		closeFn: func() {
			C.ts_audio_close(handle)
		},
	}, nil
}

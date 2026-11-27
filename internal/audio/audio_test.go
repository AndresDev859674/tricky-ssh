package audio

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("TRICKY_AUDIO_BACKEND", "pipewire")
	t.Setenv("TRICKY_AUDIO_DEVICE", "42")
	t.Setenv("TRICKY_AUDIO_RATE", "48000")
	t.Setenv("TRICKY_AUDIO_CHANNELS", "1")
	t.Setenv("TRICKY_AUDIO_BITRATE", "192k")
	t.Setenv("TRICKY_AUDIO_VOLUME", "1.0")

	cfg := ConfigFromEnv()
	if cfg.Backend != "pipewire" || cfg.Device != "42" || cfg.Rate != 48000 ||
		cfg.Channels != 1 || cfg.Bitrate != "192k" || cfg.Volume != "1.0" {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	t.Setenv("TRICKY_AUDIO_RATE", "not-a-number")
	if got := ConfigFromEnv().Rate; got != 44100 {
		t.Fatalf("invalid rate fell back to %d, want 44100", got)
	}

	t.Setenv("TRICKY_AUDIO_VOLUME", "")
	if got := ConfigFromEnv().Volume; got != "1.0" {
		t.Fatalf("default volume = %q, want 1.0", got)
	}
}

func TestDefaultPipeWireSinkResolvesTarget(t *testing.T) {
	dir := t.TempDir()
	writeScript := func(name, body string) {
		if err := os.WriteFile(dir+"/"+name, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeScript("wpctl", "printf '%s\\n' 'Sinks:' ' *   35. Test Sink' 'Sources:' ' *   64. Test Source'\n")
	writeScript("pw-cli", "printf '%s\\n' '*  object.serial = \"65\"' '*  node.name = \"test.sink\"'\n")
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	if got := defaultPipeWireSink(context.Background()); got != "65" {
		t.Fatalf("target = %q, want the object serial 65 (a pwctl node id would capture the mic)", got)
	}

	writeScript("pw-cli", "printf '%s\\n' '*  node.name = \"test.sink\"'\n")
	if got := defaultPipeWireSink(context.Background()); got != "test.sink" {
		t.Fatalf("target fallback = %q, want the node name", got)
	}

	writeScript("pw-cli", "printf '%s\\n' '*  object.serial = \"65\"' '*  node.name = \"test.sink\"'\n")
	if got := pipeWireDevice(context.Background(), Config{Device: "35"}); got != "65" {
		t.Fatalf("explicit wpctl id resolved to %q, want 65", got)
	}
}

func TestPipeWireCaptureIsRaw(t *testing.T) {
	args := pipeWireCaptureArgs(Config{Rate: 48000, Channels: 2}, "35")
	found := false
	for i, arg := range args {
		if arg == "--raw" {
			found = true
		}
		if arg == "--format" && i+1 < len(args) && args[i+1] != "s16" {
			t.Errorf("format = %q, want s16", args[i+1])
		}
	}
	if !found {
		t.Fatalf("pw-record args must request raw PCM, got %v", args)
	}

	encoder := encoderArgs(Config{Volume: "1.0"}, []string{"-f", "s16le"})
	joined := strings.Join(encoder, " ")
	if !strings.Contains(joined, "alimiter") {
		t.Fatalf("encoder must limit to avoid clipping, got %v", encoder)
	}
}

func TestSelectBackend(t *testing.T) {
	backend, err := SelectBackend(context.Background(), Config{Backend: "off"})
	if err != nil || backend != nil {
		t.Fatalf("off backend = (%v, %v), want (nil, nil)", backend, err)
	}
	if _, err := SelectBackend(context.Background(), Config{Backend: "bogus"}); err == nil {
		t.Fatal("expected error for unknown backend")
	}
}

func TestManagerFanout(t *testing.T) {
	manager := New(Config{Backend: "off"})
	first, firstCh := manager.Subscribe()
	second, secondCh := manager.Subscribe()
	if status := manager.Status(); status.Clients != 2 {
		t.Fatalf("clients = %d, want 2", status.Clients)
	}

	manager.broadcast([]byte("mp3"))
	for name, ch := range map[string]<-chan []byte{"first": firstCh, "second": secondCh} {
		select {
		case chunk := <-ch:
			if string(chunk) != "mp3" {
				t.Errorf("%s received %q", name, chunk)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s received no audio", name)
		}
	}

	manager.Unsubscribe(first)
	manager.Unsubscribe(second)
	if status := manager.Status(); status.Clients != 0 {
		t.Fatalf("clients after unsubscribe = %d, want 0", status.Clients)
	}
}

func TestLivePipeline(t *testing.T) {
	if os.Getenv("TRICKY_AUDIO_TEST_LIVE") != "1" {
		t.Skip("set TRICKY_AUDIO_TEST_LIVE=1 to exercise the local audio stack")
	}
	cfg := ConfigFromEnv()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	backend, err := SelectBackend(ctx, cfg)
	if err != nil || backend == nil {
		t.Fatalf("backend selection failed: backend=%v err=%v", backend, err)
	}
	pipeline, err := backend.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pipeline.Close()

	buffer := make([]byte, 8192)
	n, err := pipeline.stdout.Read(buffer)
	if err != nil {
		t.Fatalf("reading %s: %v", pipeline.label, err)
	}
	if n == 0 {
		t.Fatalf("%s produced no bytes", pipeline.label)
	}
	t.Logf("%s produced %d bytes", pipeline.label, n)
}

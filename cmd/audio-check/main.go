package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"tricky-ssh/internal/audio"
)

func main() {
	cfg := audio.ConfigFromEnv()
	if len(os.Args) > 1 {
		cfg.Backend = os.Args[1]
	}
	fmt.Printf("config: backend=%s device=%q rate=%d channels=%d bitrate=%s volume=%s\n",
		cfg.Backend, cfg.Device, cfg.Rate, cfg.Channels, cfg.Bitrate, cfg.Volume)

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	manager := audio.New(cfg)
	manager.Start(ctx)
	id, chunks := manager.Subscribe()
	defer manager.Unsubscribe(id)

	out, err := os.Create("/tmp/opencode/capture.mp3")
	if err != nil {
		panic(err)
	}
	defer out.Close()

	var total int
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			break
		case chunk, ok := <-chunks:
			if !ok {
				break
			}
			total += len(chunk)
			_, _ = out.Write(chunk)
		}
		if total > 0 && time.Now().After(deadline) {
			break
		}
	}
	fmt.Printf("received %d MP3 bytes\n", total)
	fmt.Printf("status: %+v\n", manager.Status())
}

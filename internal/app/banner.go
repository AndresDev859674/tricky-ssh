package app

import (
	"fmt"
	"io"
)

// banner is the shaded wordmark printed once at startup, before the server
// logs. Keeping it in one constant makes it easy to tweak without touching the
// startup path.
const banner = `
░        ░░       ░░░        ░░░      ░░░  ░░░░  ░░  ░░░░  ░░░      ░░░░      ░░░  ░░░░  ░
▒▒▒▒  ▒▒▒▒▒  ▒▒▒▒  ▒▒▒▒▒  ▒▒▒▒▒  ▒▒▒▒  ▒▒  ▒▒▒  ▒▒▒▒  ▒▒  ▒▒▒  ▒▒▒▒▒▒▒▒  ▒▒▒▒▒▒▒▒  ▒▒▒▒  ▒
▓▓▓▓  ▓▓▓▓▓       ▓▓▓▓▓▓  ▓▓▓▓▓  ▓▓▓▓▓▓▓▓     ▓▓▓▓▓▓▓    ▓▓▓▓▓      ▓▓▓▓      ▓▓▓        ▓
████  █████  ███  ██████  █████  ████  ██  ███  ██████  ███████████  ████████  ██  ████  █
████  █████  ████  ██        ███      ███  ████  █████  ██████      ████      ███  ████  █

tricky-ssh 2.0.0
License: MIT License
=====================

`

func printBanner(w io.Writer) {
	fmt.Fprint(w, banner)
}

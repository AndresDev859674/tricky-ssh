// Command tricky-ssh-server is the browser-based web terminal (formerly
// main.py and server.py).
package main

import (
	"os"

	"tricky-ssh/internal/app"
)

func main() {
	os.Exit(app.Main(os.Args))
}

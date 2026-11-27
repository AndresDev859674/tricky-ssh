// Command tricky-ssh is the companion CLI (formerly src/cli/tricky-ssh.c).
package main

import (
	"os"

	"tricky-ssh/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args))
}

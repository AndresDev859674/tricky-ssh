package web

import (
	"strings"
	"testing"
)

func TestTerminalPaletteUsesBlueForBlue(t *testing.T) {
	if !strings.Contains(Page, "blue: '#0000aa'") {
		t.Fatal("terminal theme must map blue to a blue color")
	}
	if !strings.Contains(Page, "brightBlue: '#5555ff'") {
		t.Fatal("terminal theme must map brightBlue to a bright blue color")
	}
	if strings.Contains(Page, "blue: '#00aa00'") || strings.Contains(Page, "brightBlue: '#55ff55'") {
		t.Fatal("terminal theme still maps blue to green")
	}
}

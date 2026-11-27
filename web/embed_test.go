package web

import (
	"strings"
	"testing"
)

func TestControlsUseSystemInsteadOfDebug(t *testing.T) {
	if !strings.Contains(Page, `onclick="openSystemModal()"`) {
		t.Fatal("bottom bar must expose the System button")
	}
	if !strings.Contains(Page, `/api/system`) {
		t.Fatal("System modal must load specifications from /api/system")
	}
	if strings.Contains(Page, "DevTools/Debug") || strings.Contains(Page, "openDebugModal") {
		t.Fatal("DevTools/Debug control must be removed")
	}
	moreStart := strings.Index(Page, `id="more-panel"`)
	download := strings.Index(Page, "downloadWorkspace()")
	panelEnd := -1
	if moreStart >= 0 {
		if relative := strings.Index(Page[moreStart:], "</div>"); relative >= 0 {
			panelEnd = moreStart + relative
		}
	}
	if moreStart < 0 || download < moreStart || download > panelEnd {
		t.Fatal("Download Workspace must live inside the More panel")
	}
}

func TestStatsWarningIcon(t *testing.T) {
	if !strings.Contains(Page, `id="stats-warning"`) {
		t.Fatal("stats bar must include the warning icon")
	}
	if !strings.Contains(Page, "updateStatsWarning(data, ramPct, diskPct)") {
		t.Fatal("stats refresh must update the warning icon")
	}
	if !strings.Contains(Page, "#ffcc00") {
		t.Fatal("warning icon must use a yellow accent")
	}
}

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

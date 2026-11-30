//go:build windows

package cli

func uptimeSeconds() int64                { return 0 }
func diskInfo() (usedGB, totalGB float64) { return 0, 0 }

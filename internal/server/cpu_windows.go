//go:build windows

package server

func cpuStatPercent() (float64, bool) { return 0, false }

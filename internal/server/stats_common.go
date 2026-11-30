package server

import (
	"math"
	"strconv"
)

func roundTo(v float64, digits int) float64 {
	f := math.Pow(10, float64(digits))
	return math.Round(v*f) / f
}

func formatBytes(size int64) string {
	v := float64(size)
	switch {
	case v >= 1073741824:
		return strconv.FormatFloat(v/1073741824, 'f', 2, 64) + " GB"
	case v >= 1048576:
		return strconv.FormatFloat(v/1048576, 'f', 2, 64) + " MB"
	case v >= 1024:
		return strconv.FormatFloat(v/1024, 'f', 2, 64) + " KB"
	default:
		return strconv.FormatInt(size, 10) + " B"
	}
}

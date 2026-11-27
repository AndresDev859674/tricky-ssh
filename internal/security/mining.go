// Package security contains hardening helpers used by the tricky-ssh server.
package security

import (
	"regexp"
	"strings"
)

// MiningGuard detects commands and connections associated with common
// cryptomining bots (Monero miners in particular). It is deliberately a
// deny-list: matches are blocked and the owning session is terminated.
type MiningGuard struct {
	patterns []string
	port     *regexp.Regexp
	context  []string
}

// NewMiningGuard returns a guard with the built-in mining deny-list.
func NewMiningGuard() *MiningGuard {
	return &MiningGuard{
		patterns: []string{
			"stratum+tcp://",
			"stratum+ssl://",
			"stratum+tcps://",
			"xmrig",
			"minerd",
			"cgminer",
			"bfgminer",
			"ethminer",
			"nanominer",
			"teamredminer",
			"phoenixminer",
			"lolminer",
			"nbminer",
			"srbminer",
			"minexmr.com",
			"minergate.com",
			"moneroocean.stream",
			"supportxmr.com",
			"nanopool.org",
			"2miners.com",
			"f2pool.com",
			"herominers.com",
		},
		port: regexp.MustCompile(`\b(3333|4444|5555|6666|7777|8888|9999|14433|16333|19999|33333)\b`),
		context: []string{
			"pool",
			"miner",
			"monero",
			"xmr",
			"stratum",
		},
	}
}

// Inspect returns the matching indicator when data looks like cryptomining
// traffic. A bare port number is only treated as a match when the same input
// also mentions a mining-related term, which keeps ordinary traffic (for
// example "ssh -p 4444") from being blocked.
func (g *MiningGuard) Inspect(data []byte) (string, bool) {
	text := strings.ToLower(string(data))
	for _, pattern := range g.patterns {
		if strings.Contains(text, pattern) {
			return pattern, true
		}
	}
	if g.port.MatchString(text) {
		for _, word := range g.context {
			if strings.Contains(text, word) {
				return "mining pool port", true
			}
		}
	}
	return "", false
}

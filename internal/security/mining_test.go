package security

import "testing"

func TestMiningGuardInspect(t *testing.T) {
	guard := NewMiningGuard()
	cases := []struct {
		name  string
		input string
		hit   bool
	}{
		{"xmrig with pool", "xmrig -o pool.minexmr.com:4444 -u x", true},
		{"stratum url", "minerd -a scrypt -o stratum+tcp://xmr.pool.example:3333", true},
		{"known pool host", "curl https://moneroocean.stream", true},
		{"port with mining context", "./miner --port 3333", true},
		{"plain port", "ssh -p 4444 backup.example.com", false},
		{"unrelated command", "ls -la /workspace", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			match, ok := guard.Inspect([]byte(tc.input))
			if ok != tc.hit {
				t.Fatalf("Inspect(%q) = (%q, %v); want hit=%v", tc.input, match, ok, tc.hit)
			}
		})
	}
}

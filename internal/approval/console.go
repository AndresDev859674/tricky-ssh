package approval

import "tricky-ssh/internal/console"

// RegisterConsole adds the approval commands to the shared server console.
// The console itself is always available; these commands exist only when
// --owner-approval is enabled.
func (m *Manager) RegisterConsole(c *console.Console) {
	if c == nil {
		return
	}

	c.Register(console.Command{
		Name:    "list",
		Aliases: []string{"requests", "pending"},
		Summary: "show browser approval requests",
		Run: func([]string) {
			requests := m.Requests()
			if len(requests) == 0 {
				c.Printf("[approval] no requests yet")
				return
			}
			for _, req := range requests {
				c.Printf("[approval] %s  %-8s  %s  %s", req.ID, req.Status, req.Address, req.UserAgent)
			}
		},
	})

	c.Register(console.Command{
		Name:    "approve",
		Usage:   "<id>",
		Summary: "grant a browser access",
		Run: func(args []string) {
			if len(args) != 1 {
				c.Printf("usage: approve <request-id>")
				return
			}
			if m.Approve(args[0]) {
				c.Printf("[approval] approved request %s", args[0])
			} else {
				c.Printf("[approval] unknown request %s", args[0])
			}
		},
	})

	c.Register(console.Command{
		Name:    "deny",
		Usage:   "<id>",
		Summary: "refuse or revoke a browser",
		Run: func(args []string) {
			if len(args) != 1 {
				c.Printf("usage: deny <request-id>")
				return
			}
			if m.Deny(args[0]) {
				c.Printf("[approval] denied request %s", args[0])
			} else {
				c.Printf("[approval] unknown request %s", args[0])
			}
		},
	})
}

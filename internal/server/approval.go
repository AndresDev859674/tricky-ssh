package server

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"tricky-ssh/internal/approval"
)

// clientCookie identifies one browser across requests. It is HttpOnly so page
// scripts cannot read or copy it.
const clientCookie = "tricky_client"

// clientID returns the browser's approval id, issuing a fresh cookie when the
// request does not carry a valid one.
func (s *Server) clientID(w http.ResponseWriter, r *http.Request) string {
	if cookie, err := r.Cookie(clientCookie); err == nil && approval.ValidClientID(cookie.Value) {
		return cookie.Value
	}
	id, err := approval.NewClientID()
	if err != nil {
		// crypto/rand failure is catastrophic, but the server should still
		// answer requests; this fallback is unique enough to avoid collisions.
		id = fmt.Sprintf("%032x", time.Now().UnixNano())
	}
	cookie := &http.Cookie{
		Name:     clientCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	if r.TLS != nil {
		cookie.Secure = true
	}
	http.SetCookie(w, cookie)
	r.AddCookie(cookie)
	return id
}

// approvalAllowed lists the routes needed to render the pending page. Every
// terminal, file, process, proxy, and audio route is gated.
func (s *Server) approvalAllowed(r *http.Request) bool {
	switch path := r.URL.Path; {
	case path == "/", path == "/app.js", path == "/style.css", path == "/favicon.ico":
		return true
	case strings.HasPrefix(path, "/images/"):
		return true
	case path == "/api/approval", path == "/api/ping":
		return true
	default:
		return false
	}
}

func (s *Server) denyUnapproved(w http.ResponseWriter, clientID string) {
	status := approval.Pending
	requestID := ""
	if req, ok := s.approvals.Status(clientID); ok {
		status = req.Status
		requestID = req.ID
	}
	message := "owner approval required"
	if status == approval.Denied {
		message = "access denied by the owner"
	}
	writeJSON(w, struct {
		Error     string          `json:"error"`
		Status    approval.Status `json:"status"`
		RequestID string          `json:"request_id"`
	}{message, status, requestID}, http.StatusForbidden)
}

// approvalStatus is polled by the browser while it waits for the owner.
func (s *Server) approvalStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
		return
	}
	if s.approvals == nil {
		writeJSON(w, struct {
			Enabled bool `json:"enabled"`
		}{false}, http.StatusOK)
		return
	}
	clientID := s.clientID(w, r)
	req := s.approvals.Ensure(clientID, clientAddress(r), r.UserAgent())
	writeJSON(w, struct {
		Enabled     bool            `json:"enabled"`
		Status      approval.Status `json:"status"`
		RequestID   string          `json:"request_id"`
		Address     string          `json:"address"`
		RequestedAt time.Time       `json:"requested_at"`
	}{true, req.Status, req.ID, req.Address, req.RequestedAt}, http.StatusOK)
}

func clientAddress(r *http.Request) string {
	addr := r.RemoteAddr
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

func (s *Server) ownerAuthorized(r *http.Request) bool {
	_, password, ok := r.BasicAuth()
	if !ok {
		return false
	}
	return s.approvals.Authenticate(password)
}

// serveOwner exposes the owner console. It is protected with HTTP Basic auth
// so the password never appears in a URL or the request log.
func (s *Server) serveOwner(w http.ResponseWriter, r *http.Request) {
	if s.approvals == nil {
		http.NotFound(w, r)
		return
	}
	if !s.ownerAuthorized(r) {
		w.Header().Set("WWW-Authenticate", `Basic realm="tricky-ssh owner", charset="UTF-8"`)
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "owner authentication required", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Cache-Control", "no-store")

	switch r.URL.Path {
	case "/owner", "/owner/":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, "GET, HEAD")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, ownerPageHTML)
	case "/owner/api/requests":
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			methodNotAllowed(w, "GET, HEAD")
			return
		}
		writeJSON(w, struct {
			Requests []approval.Request `json:"requests"`
		}{s.approvals.Requests()}, http.StatusOK)
	case "/owner/api/approve", "/owner/api/deny":
		if r.Method != http.MethodPost {
			methodNotAllowed(w, "POST")
			return
		}
		// A custom header cannot be set by a cross-origin HTML form, and a
		// cross-origin fetch that sets it triggers a preflight this server does
		// not allow. That keeps a logged-in owner console safe from CSRF.
		if r.Header.Get("X-Tricky-Owner") != "1" {
			writeJSON(w, struct {
				Error string `json:"error"`
			}{"missing owner header"}, http.StatusForbidden)
			return
		}
		var data struct {
			ID string `json:"id"`
		}
		if err := decodeJSON(r, &data); err != nil || data.ID == "" {
			writeJSON(w, struct {
				Error string `json:"error"`
			}{"missing request id"}, http.StatusBadRequest)
			return
		}
		ok := false
		if r.URL.Path == "/owner/api/approve" {
			ok = s.approvals.Approve(data.ID)
		} else {
			ok = s.approvals.Deny(data.ID)
		}
		if !ok {
			writeJSON(w, struct {
				Error string `json:"error"`
			}{"unknown request"}, http.StatusNotFound)
			return
		}
		writeJSON(w, struct {
			Status string `json:"status"`
		}{"ok"}, http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}

func methodNotAllowed(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	http.Error(w, http.StatusText(http.StatusMethodNotAllowed), http.StatusMethodNotAllowed)
}

const ownerPageHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>tricky-ssh owner console</title>
<style>
  :root {
    color-scheme: dark;
    --bg: #0a0a0a;
    --panel: #111111;
    --border: #262626;
    --text: #d4d4d4;
    --strong: #fafafa;
    --muted: #8f8f8f;
    --ok: #50e3a4;
    --bad: #ff5f56;
    --warn: #f5c542;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    background: var(--bg);
    color: var(--text);
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    font-size: 14px;
  }
  header {
    padding: 24px;
    border-bottom: 1px solid var(--border);
    display: flex;
    gap: 16px;
    align-items: flex-start;
    justify-content: space-between;
    flex-wrap: wrap;
  }
  h1 {
    margin: 0 0 6px;
    font-size: 18px;
    color: var(--strong);
    font-weight: 600;
    letter-spacing: .02em;
  }
  .muted { color: var(--muted); }
  main { padding: 24px; overflow-x: auto; }
  table { width: 100%; border-collapse: collapse; }
  th {
    text-align: left;
    padding: 8px 10px;
    border-bottom: 1px solid var(--border);
    color: var(--muted);
    font-size: 11px;
    text-transform: uppercase;
    letter-spacing: .08em;
  }
  td { padding: 10px; border-bottom: 1px solid #1a1a1a; vertical-align: top; }
  .mono { color: var(--strong); }
  .ua {
    color: var(--muted);
    font-size: 11px;
    max-width: 420px;
    overflow-wrap: anywhere;
  }
  .badge {
    display: inline-block;
    padding: 2px 7px;
    border: 1px solid var(--border);
    border-radius: 999px;
    font-size: 11px;
    text-transform: uppercase;
    letter-spacing: .06em;
  }
  .badge.pending { color: var(--warn); border-color: var(--warn); }
  .badge.approved { color: var(--ok); border-color: var(--ok); }
  .badge.denied { color: var(--bad); border-color: var(--bad); }
  .actions { white-space: nowrap; }
  button {
    background: #141414;
    color: var(--text);
    border: 1px solid #2a2a2a;
    padding: 5px 10px;
    font: inherit;
    font-size: 12px;
    cursor: pointer;
    border-radius: 3px;
    margin-right: 6px;
  }
  button:hover { background: #1f1f1f; }
  button.approve { color: var(--ok); border-color: #2f6b55; }
  button.deny { color: var(--bad); border-color: #6b2f2f; }
  #status { font-size: 12px; }
</style>
</head>
<body>
<header>
  <div>
    <h1>tricky-ssh owner console</h1>
    <div class="muted">Approve or deny browsers before they reach the terminal.</div>
  </div>
  <div id="status" class="muted">loading...</div>
</header>
<main>
  <table>
    <thead><tr><th>Request</th><th>Client</th><th>Requested</th><th>Status</th><th>Action</th></tr></thead>
    <tbody id="rows"><tr><td colspan="5" class="muted">loading...</td></tr></tbody>
  </table>
</main>
<script>
(function () {
  var rows = document.getElementById('rows');
  var statusEl = document.getElementById('status');

  function esc(value) {
    return String(value == null ? '' : value).replace(/[&<>"']/g, function (ch) {
      return {'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[ch];
    });
  }

  function when(value) {
    if (!value) return '';
    var date = new Date(value);
    return isNaN(date.getTime()) ? esc(value) : date.toLocaleString();
  }

  function decide(id, action) {
    return fetch('/owner/api/' + action, {
      method: 'POST',
      headers: {'Content-Type': 'application/json', 'X-Tricky-Owner': '1'},
      body: JSON.stringify({id: id})
    }).then(function (res) {
      if (!res.ok) throw new Error('HTTP ' + res.status);
      return refresh();
    }).catch(function (err) {
      statusEl.textContent = 'error: ' + err.message;
    });
  }

  function refresh() {
    return fetch('/owner/api/requests', {cache: 'no-store'}).then(function (res) {
      if (!res.ok) throw new Error('HTTP ' + res.status);
      return res.json();
    }).then(function (data) {
      var requests = data.requests || [];
      var pending = 0;
      requests.forEach(function (req) { if (req.status === 'pending') pending++; });
      statusEl.textContent = pending + ' pending / ' + requests.length + ' total';
      if (!requests.length) {
        rows.innerHTML = '<tr><td colspan="5" class="muted">no requests yet</td></tr>';
        return;
      }
      rows.innerHTML = requests.map(function (req) {
        var id = esc(req.id);
        var actions = '';
        if (req.status === 'approved') {
          actions = '<button class="deny" data-id="' + id + '" data-action="deny">revoke</button>';
        } else {
          actions = '<button class="approve" data-id="' + id + '" data-action="approve">approve</button>' +
                    '<button class="deny" data-id="' + id + '" data-action="deny">deny</button>';
        }
        return '<tr>' +
          '<td class="mono">' + id + '</td>' +
          '<td><div>' + esc(req.address || 'unknown') + '</div><div class="ua">' + esc(req.user_agent || '') + '</div></td>' +
          '<td>' + when(req.requested_at) + '</td>' +
          '<td><span class="badge ' + esc(req.status) + '">' + esc(req.status) + '</span></td>' +
          '<td class="actions">' + actions + '</td>' +
          '</tr>';
      }).join('');
    }).catch(function (err) {
      statusEl.textContent = 'error: ' + err.message;
    });
  }

  rows.addEventListener('click', function (event) {
    var button = event.target.closest('button[data-id]');
    if (!button) return;
    decide(button.getAttribute('data-id'), button.getAttribute('data-action'));
  });

  refresh();
  setInterval(refresh, 2000);
}());
</script>
</body>
</html>
`

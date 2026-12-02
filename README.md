<div>
    <img width="90" alt="Logo" src="web/images/logo.png" style="margin-right:10px" align=left alt="logo"><H1>tricky-ssh</H1><br>
</div>

A web interface for your OpenSSH server.

> [!IMPORTANT]
> tricky-ssh needs a mode (`--private`, `--network`, `--public`, or `--cloudflared`) **and** an SSH server (`--ssh-server`). It will not start without both.

Tricky-ssh opens an OpenSSH connection inside a browser terminal, so you work on your own server with the tools, files, and permissions you already have. It also provides a file browser with upload/download, live CPU/memory/disk stats, a process list, a local-service reverse proxy, and a small companion CLI.

The web server, PTY manager, and companion CLI are written in Go; no Python runtime is required.

tricky-ssh can also serve as a frontend and backend for the OpenSSH infrastructure.

## Requirements

- Go 1.27+ to build from source (or use the Docker image, which ships prebuilt binaries)
- An OpenSSH client (`ssh`) and a reachable SSH server, or the Docker image below, which runs its own server
- Optional tools: `tar` for folder downloads, `ps` for the process list, and the PipeWire, PulseAudio, or ALSA runtime libraries for live audio, `fail2ban` for the local jail, and `tor` for `--proxy onion`

## Build

```sh
make build
# produces bin/tricky-ssh-server and bin/tricky-ssh
```

## Start the web interface

Listen on loopback only (use your own SSH tunnel or reverse proxy to reach it):

```sh
./bin/tricky-ssh-server --private --ssh-server localhost:22
```

Listen on this machine's LAN/home IP address, so only devices on your own network can reach the page:

```sh
./bin/tricky-ssh-server --network --ssh-server localhost:22
```

Listen on all interfaces so any reachable machine can open the page:

```sh
./bin/tricky-ssh-server --public --ssh-server user@example.com:22
```

Publish through a Cloudflare Quick Tunnel instead of exposing your IP address:

```sh
./bin/tricky-ssh-server --cloudflared --ssh-server localhost:22
```

`--cloudflared` binds the web server to loopback, starts `cloudflared tunnel --url http://127.0.0.1:8000`, and prints the generated `https://<name>.trycloudflare.com` URL. Stopping tricky-ssh also stops the tunnel; if the tunnel exits, the web server shuts down.

You can also run it directly with `go run ./cmd/tricky-ssh-server <flags>`. Then open the printed URL (`http://127.0.0.1:8000` for private, `http://<your-lan-ip>:8000` for network, `http://<your-host>:8000` for public, or the tunnel URL for `--cloudflared`) and authenticate with your SSH credentials in the terminal.

### Flags

| Flag | Description |
| --- | --- |
| `--private` | Bind the web interface to `127.0.0.1` only. |
| `--network` | Bind to this machine's detected LAN/home IP address (override with `TRICKY_NETWORK_HOST`). Only devices on your network can reach it. |
| `--public` | Bind the web interface to `0.0.0.0`. Protect it with a firewall or authenticated reverse proxy. |
| `--cloudflared` | Bind to `127.0.0.1` and publish through a Cloudflare Tunnel, hiding your IP address. Requires the `cloudflared` binary. |
| `--ssh-server [USER@]HOST[:PORT]` | Required SSH target for the terminal, e.g. `localhost:22`, `root@example.com`, `[::1]:2222`. |
| `--ssh-user USER` | SSH user; overrides the user in `--ssh-server`, then `TRICKY_SSH_USER`, then the current user. |
| `--ssh-key PATH` | Private key to pass to `ssh -i` (`TRICKY_SSH_KEY`). |
| `--ssh-opt OPTION` | Extra OpenSSH `-o` option, repeatable (`TRICKY_SSH_OPTS`), e.g. `StrictHostKeyChecking=accept-new`. |
| `--port PORT` | Web server port (default `8000`, or `TRICKY_PORT`/`PORT`). |
| `--secure[=BOOL]` | Master switch for the non-password hardening below. Enabled by default; `--secure=false` restores the legacy permissive behavior. |
| `--pass-auth yes\|no` | Set SSH password authentication. Also available as `--password-authentication`. Defaults to `yes`; use `no` to require key auth. |
| `--no-root` | Refuse to connect as `root`; sets `PermitRootLogin no` in the bundled container. Enabled under `--secure`. |
| `--fail2ban[=BOOL]` | Start a local `sshd` fail2ban jail when fail2ban is installed; skipped silently when it is not. Enabled under `--secure`. |
| `--block-mining[=BOOL]` | Block cryptomining traffic (Monero miners in particular), disable SSH forwarding/agent forwarding, and terminate matching sessions. Enabled under `--secure`. |
| `--proxy onion\|custom` | Bind the web UI to loopback and publish it through Tor (`onion`) or a user-supplied tunnel URL (`custom`). |
| `--owner-approval[=BOOL]` | Require the owner to approve each new browser client before it can open a terminal. Also available as `--require-approval`; env `TRICKY_OWNER_APPROVAL`. |

Exactly one mode and `--ssh-server` are required.

With the default `--secure`, tricky-ssh permits password authentication but rejects root logins, blocks forwarding, and refuses known mining pools/commands in terminal sessions. Password authentication is allowed by default; use `--pass-auth no` (or `TRICKY_PASS_AUTH=no`) to require key-based login. `--secure=false` also restores root access and disables the fail2ban/mining protections.

`--proxy onion` requires the `tor` binary and prints an `http://<name>.onion` address; `--proxy custom` requires `TRICKY_PROXY_URL` and only displays the URL you already configured. In both cases the origin web server is bound to `127.0.0.1` so it cannot be reached directly.

## Server console

`tricky-ssh-server` keeps a live command terminal on its own stdin/stdout. Press `:` to open it; unlike the old line-based console, no Enter is needed to enter command mode. Type a command and press Enter, use Up/Down for history and Tab to complete command names, and press Esc (or run `exit`) to leave command mode. `help` lists every command.

The terminal UI is written in Perl and embedded in the server binary; the server needs `perl` (and the standard `stty` command) at runtime. The Go side still runs the commands, so features keep their handlers in-process. If Perl is unavailable the server still runs, but the interactive terminal is disabled and console messages are written directly to stdout.

Server log lines are routed through the terminal, so they appear above the prompt instead of overwriting what you are typing.

The console is always available, even without `--owner-approval`, and features register the commands they need. When stdin is not a terminal, commands can still be piped in one per line.

## Owner approval

`--owner-approval` (or `TRICKY_OWNER_APPROVAL=1`) puts every new browser behind an approval gate. The browser is identified by an HttpOnly cookie and starts as `pending`; the terminal, file browser, process list, proxy, upload, and audio endpoints all return `403` until the owner approves that request. The page shows a waiting screen with the short request id and polls until the decision is made.

The owner approves from either place:

- **Owner console** — open the printed `Owner console` URL. It uses HTTP Basic auth; the password is printed at startup, or supplied with `TRICKY_OWNER_TOKEN`. Approve, deny, or revoke clients from the table.
- **Server console** — press `:` to open the live command terminal (no Enter needed), then run `list`, `approve <id>`, `deny <id>`, or `help` (for example `approve 46c3c044`). A lone `:` shows the command list, and new requests print their id with ready-to-paste commands. These commands are registered only while `--owner-approval` is enabled.

Approvals live in memory for the lifetime of the process. Restarting the server clears them and asks every browser again. The owner token is never placed in a URL or the request log.

| Variable | Default | Purpose |
| --- | --- | --- |
| `TRICKY_OWNER_APPROVAL` | `0` | Same as `--owner-approval`. |
| `TRICKY_OWNER_TOKEN` | generated | Fixed owner password (at least 16 characters) for the owner console. |

Useful environment variables: `TRICKY_WORKSPACE` sets the starting directory for new sessions, `TRICKY_NETWORK_HOST` overrides the address chosen by `--network`, `TRICKY_DEBUG=0` quiets request logging, `TRICKY_CLOUDFLARED_BIN` selects a custom cloudflared executable, and `TRICKY_CLOUDFLARED_ARGS` appends extra arguments to `cloudflared tunnel`. Security defaults can also be set with `TRICKY_SECURE`, `TRICKY_PASS_AUTH`, `TRICKY_NO_ROOT`, `TRICKY_FAIL2BAN`, and `TRICKY_BLOCK_MINING`; `TRICKY_PROXY` and `TRICKY_PROXY_URL` mirror `--proxy`.

## Unicode icons (Nerd Font / powerline)

The web terminal prefers an installed Nerd Font and otherwise loads JetBrains Mono Nerd Font (Mono variant) from a CDN. Powerline separators like ``, directory/file icons, and Font Awesome glyphs patched into Nerd Fonts therefore render instead of showing a square. For fully offline use, install a Nerd Font such as `JetBrainsMono Nerd Font Mono` on the client machine.

Sessions are started with a UTF-8 `LANG`/`LC_ALL` and `PYTHONIOENCODING=utf-8`, so prompts can emit those characters and they pass through the PTY unchanged.

```fish
function fish_prompt
    printf '%s%s%s  ' (set_color brgreen) (prompt_pwd) (set_color normal)
end
```

## Live system audio

The `[Audio: ON]` button opens `/api/audio`, an endless MP3 stream of the audio the SSH target is currently playing (not the microphone). Capture and encoding are native C (`internal/audio/*_linux.c`) built with cgo: the package talks to PipeWire, PulseAudio, and ALSA directly and encodes with LAME. It does not spawn `pw-record`, `pactl`, or `ffmpeg`.

Native audio is Linux-only and optional at build time. Each backend is compiled only when its development headers are available, and the shared libraries plus LAME are opened with `dlopen` at runtime. A Debian host with `build-essential` but no `pipewire-dev`, `libpulse-dev`, or `libasound2-dev` still builds; a build with none of them reports audio as disabled instead of failing. Non-cgo and Windows builds compile the endpoint as disabled. To use audio, install the matching runtime packages (`libpipewire-0.3-0`, `libpulse0`, or `libasound2`, plus `libmp3lame0`) on the machine running the server.

The stream is shared and on demand:

- Capture starts when the first browser connects and stops when the last one disconnects; nothing polls the audio API while nobody is listening.
- One capture pipeline and one MP3 encoder feed all listeners, so many browser tabs cost the same as one.
- A failed driver is retried with backoff, and the next available driver can be forced with an environment variable. `/api/audio` waits briefly for the first frame and returns `503` with the error if no backend can start, so a missing daemon never leaves the browser on a silent stream.

**Audio only follows the SSH target.** If `--ssh-server` points at a different machine, capture is refused and `/api/audio` returns `503`. The web server never streams its own machine's playback for a remote SSH session, because that would expose whatever the host happens to be playing. The default Docker setup connects to `localhost:22` inside the container, so audio works there and captures the container's virtual sink.

Drivers are auto-detected in this order:

1. **PipeWire** — a capture stream is connected with `stream.capture.sink=true`, so it follows the default sink's monitor. This is the path that works with mpv and other native PipeWire players.
2. **PulseAudio** — the default sink is read from the server and its `.monitor` source is captured.
3. **ALSA** — direct ALSA capture. ALSA requires an explicit `TRICKY_AUDIO_DEVICE`; the layer refuses to guess `default` because that is usually the microphone.

| Variable | Default | Purpose |
| --- | --- | --- |
| `TRICKY_AUDIO_BACKEND` | `auto` | `auto`, `pipewire`, `pulse`, `alsa`, or `off`. |
| `TRICKY_AUDIO_DEVICE` | default sink | PipeWire target object (serial or node name), PulseAudio source, or ALSA device. Required for ALSA. |
| `TRICKY_AUDIO_RATE` | `44100` | Capture sample rate in Hz. |
| `TRICKY_AUDIO_CHANNELS` | `2` | Capture channel count. |
| `TRICKY_AUDIO_BITRATE` | `128k` | MP3 encoder bitrate. |
| `TRICKY_AUDIO_VOLUME` | `1.0` | Encoder gain; a limiter prevents clipping at higher values. |

`GET /api/audio/status` reports the active backend, whether capture is running, the connected listener count, and any error:

```json
{"backend":"pipewire:default","running":true,"clients":1}
```

When the SSH target is remote the response includes `"disabled":true` and a reason, and the web UI switches the button to `[Audio: OFF]` instead of retrying a stream that can never produce audio. Set `TRICKY_AUDIO_BACKEND=off` to disable the audio layer entirely.

## Docker

The included Alpine image installs an OpenSSH server, the web interface, Cloudflared, Tor, fail2ban, and a practical set of development tools. It starts its own `sshd` and connects the web terminal to it by default.

```sh
docker compose up --build
```

Open `http://localhost:8000`. With the default `TRICKY_SECURE=1`, the container disables root SSH, creates a non-root user (`tricky` by default), generates an Ed25519 key at `/workspace/tricky-ssh_ed25519`, and connects the web terminal with that key. Password authentication remains enabled by default; set `TRICKY_PASS_AUTH=no` to require the key. The container's SSH server is mapped to host port `2222`, but root login is refused. To use the old `root`/password setup, set `TRICKY_SECURE=0` and `SSH_PASSWORD` to a strong value.

The non-root account is added to `wheel` and given `SSH_PASSWORD` as its password, so `sudo <command>` works from the web terminal. sshd prints a short "avoid root" warning from `/etc/motd` at login; edit that file inside the container to change it.

The CPU, RAM and DISK badges report the host's numbers, matching tools like `htop` even when the server runs in Docker. CPU usage is sampled from `/proc/stat` between UI refreshes (not the lagging load average), and RAM usage is `MemTotal - MemFree - Buffers - Cached`, so page cache is not counted as used.

Pass `COMPLETE=1` at build time for the full interactive image: both root and the non-root user log in with **zsh** and **Starship**, plus fzf, fd, ripgrep, bat, eza, lazygit, micro, and zsh autosuggestions/syntax highlighting.

```sh
COMPLETE=1 docker compose up --build
# or
docker build --build-arg COMPLETE=1 -t tricky-ssh-complete .
```

To build and run without Compose:

```sh
docker build -t tricky-ssh .
docker run -d --name tricky-ssh \
  -p 8000:8000 -p 2222:22 \
  -e TRICKY_SSH_SERVER='localhost:22' \
  tricky-ssh
```

The generated private key is written to `/workspace/tricky-ssh_ed25519` inside the container; mount `/workspace` to persist it. Alternatively, supply `TRICKY_SSH_PUBLIC_KEY` and mount your own private key at `TRICKY_SSH_KEY`.

To point the web terminal at an external server instead, set `TRICKY_SSH_SERVER` to that host. Mount a directory at `/workspace` (or set `TRICKY_WORKSPACE`) to keep session files outside the container.

| Variable | Default | Purpose |
| --- | --- | --- |
| `TRICKY_MODE` | `public` | `--private`, `--network`, `--public`, or `--cloudflared` used when no arguments are passed to the container. |
| `TRICKY_SSH_SERVER` | `localhost:22` | SSH target for the web terminal. |
| `SSH_PASSWORD` | `tricky` | Password for the container's `root` account and for `sudo` as the non-root SSH user. |
| `TRICKY_PORT` | `8000` | Web interface port inside the container. |
| `TRICKY_WORKSPACE` | `/workspace` | Session starting directory. |
| `TRICKY_NETWORK_HOST` | detected address | Bind address used by `TRICKY_MODE=network` (the container's own address by default). |
| `TRICKY_SSH_OPTS` | `StrictHostKeyChecking=accept-new` | Extra `ssh -o` options (set in Compose for the local throwaway server). |
| `TRICKY_SECURE` | `1` | Enables non-root, fail2ban, and mining protection; set to `0` for legacy behavior. |
| `TRICKY_PASS_AUTH` | `yes` | `yes` or `no`; set to `no` to require key-based SSH authentication. |
| `TRICKY_NO_ROOT` | derived from `TRICKY_SECURE` | Set to `1` to refuse root SSH access. |
| `TRICKY_FAIL2BAN` | derived from `TRICKY_SECURE` | Set to `0` to skip the local `sshd` jail. |
| `TRICKY_BLOCK_MINING` | derived from `TRICKY_SECURE` | Set to `0` to allow forwarding and mining traffic. |
| `TRICKY_FAIL2BAN_LOG` | `/var/log/messages` | Auth log watched by the fail2ban jail (busybox syslogd's default in the image). |
| `TRICKY_SSH_PUBLIC_KEY` | empty | Public key authorized for the generated non-root user instead of the generated key pair. |
| `TRICKY_PROXY` | empty | `onion` to publish the web UI over Tor, or `custom` to use `TRICKY_PROXY_URL`. |
| `TRICKY_PROXY_URL` | empty | URL shown when `TRICKY_PROXY=custom`. |
| `TRICKY_OWNER_APPROVAL` | `0` | Set to `1` to require owner approval for each new browser client. |
| `TRICKY_OWNER_TOKEN` | generated | Fixed owner password (16+ characters) for the owner console. |
| `TRICKY_CLOUDFLARED_BIN` | `cloudflared` | Cloudflared executable used by `TRICKY_MODE=cloudflared`. |
| `TRICKY_CLOUDFLARED_ARGS` | empty | Extra arguments appended to `cloudflared tunnel` (shell-style quoting is supported). |

Arguments passed to `docker run tricky-ssh <flags>` are forwarded to `tricky-ssh-server`, so you can override the defaults entirely, e.g. `docker run ... tricky-ssh --private --ssh-server myhost:22`. In Docker, `--network` binds the container's own address; use `--public` with published ports if you want the host's network interfaces to serve the page.

For a tunnel without exposing the container or host IP:

```sh
docker run -d --name tricky-ssh \
  -p 2222:22 \
  -e TRICKY_MODE=cloudflared \
  -e SSH_PASSWORD='choose-a-password' \
  -e TRICKY_SSH_SERVER='localhost:22' \
  tricky-ssh
```

The generated `trycloudflare.com` URL is printed in `docker logs tricky-ssh`.

For a Tor onion service instead:

```sh
docker run -d --name tricky-ssh \
  -p 2222:22 \
  -e TRICKY_PROXY=onion \
  -e TRICKY_SSH_SERVER='localhost:22' \
  tricky-ssh
```

The `http://<name>.onion` address is printed in `docker logs tricky-ssh`. The web interface is bound to loopback inside the container; publish port `8000` only if you also need direct LAN access.

To stream the **host's** audio, mount its PipeWire socket into the runtime directory the image uses:

```sh
docker run -d --name tricky-ssh \
  -p 8000:8000 -p 2222:22 \
  -v /run/user/1000/pipewire-0:/tmp/runtime-root/pipewire-0 \
  -e XDG_RUNTIME_DIR=/tmp/runtime-root \
  -e TRICKY_AUDIO_BACKEND=pipewire \
  tricky-ssh
```

Without a mounted socket, the container falls back to the PulseAudio null sink started by `docker/entrypoint.sh`, so audio played inside the SSH session is still streamed to the browser.

## Companion CLI

The `tricky-ssh` Go command (also installed in the Docker image) is built from `cmd/tricky-ssh`:

```sh
make build
./bin/tricky-ssh --help
./bin/tricky-ssh --info
./bin/tricky-ssh --mem
./bin/tricky-ssh --top
./bin/tricky-ssh --bench
```

## Security

- `--secure` is enabled by default: root is refused, agent/X11/TCP forwarding is blocked, and terminal traffic matching common Monero/mining indicators is terminated. Password authentication is allowed by default, so a normal `user@host` target can prompt for a password. In Docker, `sshd` is configured with `PasswordAuthentication yes` and `PermitRootLogin no`.
- `--pass-auth no` adds `PasswordAuthentication=no` and `KbdInteractiveAuthentication=no` to the SSH client; supply `--ssh-key` or use an SSH agent. In Docker the same setting is applied to `sshd_config`.
- `--no-root` rejects a `root` SSH target or `--ssh-user root` before any session starts. In Docker, it also disables root login in `sshd_config`.
- `--fail2ban` starts a local `sshd` jail when `fail2ban-client`/`fail2ban-server` are installed. It writes a managed jail to `/etc/fail2ban/jail.d/tricky-ssh.conf` and skips cleanly if the package is missing. Kernel-level banning still needs a working firewall (the Docker image installs `iptables`; Docker may require `NET_ADMIN` for bans to apply).
- `--block-mining` blocks known mining pools (for example `pool.minexmr.com`, `moneroocean.stream`), `stratum+tcp://` URLs, common miner binaries, and mining ports used with pool keywords. Matching input or output is logged and the session is terminated.
- `--proxy onion` is the recommended way to reach the web UI from outside your machine: Tor publishes a hidden service and the origin only listens on loopback. `--proxy custom` does the same for a tunnel you configured via `TRICKY_PROXY_URL`.
- `--owner-approval` gates every new browser behind an owner decision. Use it when the page is reachable by people who should not get immediate terminal access; combine it with `--proxy` or `--cloudflared` so the login page itself is not the only barrier.
- The web terminal still runs with the privileges of the SSH user you connect as. Do not expose `--public` directly to the internet; put it behind a VPN or an authenticated reverse proxy.
- `--network` limits the listener to your LAN/home address, but anyone on that network can still open the page.
- `--secure=false` restores the previous permissive behavior. If you use it, change the default Docker SSH password and keep the interface on a trusted network.
- `--private` is the safest listener mode when the interface is only used from the same machine.

## Contrib

<table>
  <tbody>
    <tr>
      <td align="center" valign="top" width="14.28%"><img src="https://codeberg.org/avatars/6497ffe1597f5fb6406f06a4bb716218ddfbb5c99dd1fee3d48b2a947ea8be59" width="100px;" alt="PascalX"/><br /><sub><b>pascalX</b></sub></a><br /><a href="https://codeberg.org/pascalX" title="Code">💻</a></td>
    </tr>
  </tbody>
</table>

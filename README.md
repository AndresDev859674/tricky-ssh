<div>
    <img width="90" alt="Logo" src="images/logo.png" style="margin-right:10px" align=left alt="logo"><H1>tricky-ssh</H1><br>
</div>

A web interface for your OpenSSH server.

> [!IMPORTANT]
> tricky-ssh needs a mode (`--private`, `--network`, `--public`, or `--cloudflared`) **and** an SSH server (`--ssh-server`). It will not start without both.

Tricky-ssh opens an OpenSSH connection inside a browser terminal, so you work on your own server with the tools, files, and permissions you already have. It also provides a file browser with upload/download, live CPU/memory/disk stats, a process list, a local-service reverse proxy, and a small companion CLI.

The web server, PTY manager, and companion CLI are written in Go; no Python runtime is required.

## Requirements

- Go 1.27+ to build from source (or use the Docker image, which ships prebuilt binaries)
- An OpenSSH client (`ssh`) and a reachable SSH server, or the Docker image below, which runs its own server
- Optional tools: `tar` for folder downloads, `ps` for the process list, and `ffmpeg` plus PipeWire (`pw-record`/`wpctl`), PulseAudio (`pactl`), or ALSA for live audio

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

Exactly one mode and `--ssh-server` are required.

Useful environment variables: `TRICKY_WORKSPACE` sets the starting directory for new sessions, `TRICKY_NETWORK_HOST` overrides the address chosen by `--network`, `TRICKY_DEBUG=0` quiets request logging, `TRICKY_CLOUDFLARED_BIN` selects a custom cloudflared executable, and `TRICKY_CLOUDFLARED_ARGS` appends extra arguments to `cloudflared tunnel`.

## Unicode icons (Nerd Font / powerline)

The web terminal prefers an installed Nerd Font and otherwise loads JetBrains Mono Nerd Font (Mono variant) from a CDN. Powerline separators like ``, directory/file icons, and Font Awesome glyphs patched into Nerd Fonts therefore render instead of showing a square. For fully offline use, install a Nerd Font such as `JetBrainsMono Nerd Font Mono` on the client machine.

Sessions are started with a UTF-8 `LANG`/`LC_ALL` and `PYTHONIOENCODING=utf-8`, so prompts can emit those characters and they pass through the PTY unchanged.

```fish
function fish_prompt
    printf '%s%s%s  ' (set_color brgreen) (prompt_pwd) (set_color normal)
end
```

## Live system audio

The `[Audio: ON]` button opens `/api/audio`, an endless MP3 stream of the audio the machine is currently playing (not the microphone). The audio layer is a shared, on-demand driver:

- Capture starts when the first browser connects and stops when the last one disconnects; nothing polls the audio API while nobody is listening.
- One capture process and one encoder feed all listeners, so many browser tabs cost the same as one.
- A failed driver is retried with backoff, and the next available driver can be forced with an environment variable.

Drivers are auto-detected in this order:

1. **PipeWire** — `wpctl status` finds the default sink and `pw-record` captures it. This is the path that works with mpv and other native PipeWire players.
2. **PulseAudio** — `pactl` finds the default sink's `.monitor` source and `ffmpeg` captures it.
3. **ALSA** — direct ALSA capture when neither PipeWire nor PulseAudio tools are present.

| Variable | Default | Purpose |
| --- | --- | --- |
| `TRICKY_AUDIO_BACKEND` | `auto` | `auto`, `pipewire`, `pulse`, `alsa`, or `off`. |
| `TRICKY_AUDIO_DEVICE` | default sink | PipeWire object serial or node name (a numeric `wpctl status` id is resolved to the right target automatically), PulseAudio source, or ALSA device. |
| `TRICKY_AUDIO_RATE` | `44100` | Capture sample rate in Hz. |
| `TRICKY_AUDIO_CHANNELS` | `2` | Capture channel count. |
| `TRICKY_AUDIO_BITRATE` | `128k` | MP3 encoder bitrate. |
| `TRICKY_AUDIO_VOLUME` | `1.0` | Encoder gain; a limiter prevents clipping at higher values. |

`GET /api/audio/status` reports the active backend, whether capture is running, the connected listener count, and any error:

```json
{"backend":"pipewire:35","running":true,"clients":1}
```

Set `TRICKY_AUDIO_BACKEND=off` to disable the audio layer entirely.

## Docker

The included Alpine image installs an OpenSSH server, the web interface, Cloudflared, and a practical set of development tools. It starts its own `sshd` and connects the web terminal to it by default.

```sh
docker compose up --build
```

Open `http://localhost:8000`. The container's SSH server is mapped to host port `2222` (`root` / password `tricky` by default — change it).

Pass `COMPLETE=1` at build time for the full interactive image: root logs in with **zsh** and **Starship**, plus fzf, fd, ripgrep, bat, eza, lazygit, micro, and zsh autosuggestions/syntax highlighting.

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
  -e SSH_PASSWORD='choose-a-password' \
  -e TRICKY_SSH_SERVER='localhost:22' \
  tricky-ssh
```

To point the web terminal at an external server instead, set `TRICKY_SSH_SERVER` to that host. Mount a directory at `/workspace` (or set `TRICKY_WORKSPACE`) to keep session files outside the container.

| Variable | Default | Purpose |
| --- | --- | --- |
| `TRICKY_MODE` | `public` | `--private`, `--network`, `--public`, or `--cloudflared` used when no arguments are passed to the container. |
| `TRICKY_SSH_SERVER` | `localhost:22` | SSH target for the web terminal. |
| `SSH_PASSWORD` | `tricky` | Password for the container's `root` SSH account. |
| `TRICKY_PORT` | `8000` | Web interface port inside the container. |
| `TRICKY_WORKSPACE` | `/workspace` | Session starting directory. |
| `TRICKY_NETWORK_HOST` | detected address | Bind address used by `TRICKY_MODE=network` (the container's own address by default). |
| `TRICKY_SSH_OPTS` | `StrictHostKeyChecking=accept-new` | Extra `ssh -o` options (set in Compose for the local throwaway server). |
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

- The web terminal runs with the privileges of the SSH user you connect as. Do not expose `--public` directly to the internet; put it behind a VPN or an authenticated reverse proxy.
- `--network` limits the listener to your LAN/home address, but anyone on that network can still open the page.
- Change the default Docker SSH password, or use key authentication on an external server.
- `--private` is the safest mode when the interface is only used from the same machine.

## Contrib

<table>
  <tbody>
    <tr>
      <td align="center" valign="top" width="14.28%"><img src="https://codeberg.org/avatars/6497ffe1597f5fb6406f06a4bb716218ddfbb5c99dd1fee3d48b2a947ea8be59" width="100px;" alt="PascalX"/><br /><sub><b>pascalX</b></sub></a><br /><a href="https://codeberg.org/pascalX" title="Code">💻</a></td>
    </tr>
  </tbody>
</table>

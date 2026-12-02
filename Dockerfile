FROM golang:1.27-alpine AS builder

# The audio layer is native C, so the builder needs a toolchain. The audio
# development headers are optional at compile time, but installing them builds
# every backend into the image. LAME is loaded at runtime and needs no header.
RUN apk add --no-cache \
      build-base \
      alsa-lib-dev \
      pulseaudio-dev \
      pipewire-dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY web ./web

RUN CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/tricky-ssh-server ./cmd/tricky-ssh-server \
 && CGO_ENABLED=1 go build -trimpath -ldflags="-s -w" -o /out/tricky-ssh ./cmd/tricky-ssh

FROM alpine:latest

# Set COMPLETE=1 at build time to include the full shell/tool bundle.
ARG COMPLETE=0
ENV COMPLETE=${COMPLETE}

ENV TRICKY_MODE=public \
    TRICKY_SSH_SERVER=localhost:22 \
    TRICKY_PORT=8000 \
    TRICKY_WORKSPACE=/workspace \
    SSH_PASSWORD=tricky \
    TRICKY_SSH_OPTS=StrictHostKeyChecking=accept-new \
    TRICKY_SECURE=1 \
    TRICKY_PROXY="" \
    TRICKY_PROXY_URL="" \
    TRICKY_OWNER_APPROVAL=0 \
    TRICKY_OWNER_TOKEN="" \
    TRICKY_FAIL2BAN_LOG=/var/log/messages \
    TRICKY_FAIL2BAN_CONFIG=""

WORKDIR /app

# Runtime and practical development tools. The web server and companion CLI
# are built with cgo for the native audio layer, so the final image needs the
# PipeWire, PulseAudio, ALSA, and LAME runtime libraries (build-base is kept
# for in-container development).
RUN apk add --no-cache \
      ca-certificates \
      bash \
      fish \
      openssh \
      openssh-server \
      build-base \
      cmake \
      git \
      curl \
      wget \
      tar \
      tmux \
      htop \
      nano \
      vim \
      tree \
      jq \
      unzip \
      procps \
      pciutils \
      ffmpeg \
      perl \
      lsblk \
      sudo \
      fastfetch

# Optional extras; skip anything unavailable on the current Alpine release.
RUN apk add --no-cache \
      gdb \
      espeak-ng \
      chafa \
      stress-ng \
      imagemagick \
      pulseaudio \
      pulseaudio-utils \
      alsa-utils \
      alsa-lib \
      lame-libs \
      libgcc \
      fail2ban \
      tor \
      iptables \
    || echo "Warning: some optional packages could not be installed" >&2

# PipeWire driver for the shared audio layer. Containers normally have no
# PipeWire daemon: mount the host runtime socket to capture host playback, or
# rely on the PulseAudio null sink started by the entrypoint.
RUN apk add --no-cache \
      pipewire \
      pipewire-tools \
      wireplumber \
    || echo "Warning: PipeWire packages could not be installed; audio will use PulseAudio/ALSA" >&2

# Cloudflared powers --cloudflared. The official release is a static Go
# binary, so it works on Alpine without a compatibility layer.
RUN set -eu; \
    arch="$(apk --print-arch)"; \
    case "$arch" in \
      x86_64) cf_arch=amd64 ;; \
      aarch64) cf_arch=arm64 ;; \
      armv7|armv7l|armhf) cf_arch=arm ;; \
      x86) cf_arch=386 ;; \
      *) echo "Unsupported architecture for cloudflared: $arch" >&2; exit 1 ;; \
    esac; \
    curl -fsSL "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-${cf_arch}" \
      -o /usr/local/bin/cloudflared; \
    chmod +x /usr/local/bin/cloudflared; \
    cloudflared --version

# COMPLETE=1 adds a full zsh-based interactive environment. Starship is the
# prompt; optional helpers are installed individually so one package being
# unavailable on an Alpine release does not skip the rest of the bundle.
RUN if [ "$COMPLETE" = "1" ]; then \
      apk add --no-cache zsh starship neovim; \
      for pkg in zsh-autosuggestions zsh-syntax-highlighting fzf fd ripgrep \
                 bat eza lazygit micro; do \
        apk add --no-cache "$pkg" \
          || echo "Warning: COMPLETE package $pkg could not be installed" >&2; \
      done; \
    fi

COPY --from=builder /out/tricky-ssh-server /usr/local/bin/tricky-ssh-server
COPY --from=builder /out/tricky-ssh /usr/local/bin/tricky-ssh

RUN mkdir -p /etc/fish/conf.d \
  && printf '%s\n' \
       'alias reboot="tricky-ssh --reboot"' \
       'alias shutdown="tricky-ssh --shutdown"' \
       'alias r-shell="tricky-ssh --r-shell"' \
       > /etc/fish/conf.d/tricky_aliases.fish

# sshd prints this after login; edit /etc/motd in a running container to
# customize the warning (the entrypoint enables PrintMotd explicitly).
RUN printf '%s\n' \
      'Welcome to tricky-ssh-server.' \
      '' \
      'It is best not to use the root account on tricky-ssh-server.' \
      'Sign in as a regular user and use sudo for administrative commands.' \
      'You may change this message by editing /etc/motd.' \
      > /etc/motd

# In COMPLETE images root logs in through zsh with Starship and the same
# convenience aliases. /etc/skel gives any later user the same prompt.
RUN if [ "$COMPLETE" = "1" ]; then \
      mkdir -p /etc/skel; \
      for rc in /root/.zshrc /etc/skel/.zshrc; do \
        printf '%s\n' \
          '# tricky-ssh COMPLETE shell' \
          'export HISTFILE="$HOME/.zsh_history"' \
          'export HISTSIZE=10000' \
          'export SAVEHIST=10000' \
          'setopt SHARE_HISTORY' \
          'mkdir -p "$HOME/.config"' \
          '[ -f "$HOME/.config/starship.toml" ] || starship preset jetpack -o "$HOME/.config/starship.toml" >/dev/null 2>&1 || true' \
          'eval "$(starship init zsh)"' \
          '[ -f /usr/share/zsh/plugins/zsh-autosuggestions/zsh-autosuggestions.zsh ] && source /usr/share/zsh/plugins/zsh-autosuggestions/zsh-autosuggestions.zsh' \
          '[ -f /usr/share/zsh/plugins/zsh-syntax-highlighting/zsh-syntax-highlighting.zsh ] && source /usr/share/zsh/plugins/zsh-syntax-highlighting/zsh-syntax-highlighting.zsh' \
          'alias reboot="tricky-ssh --reboot"' \
          'alias shutdown="tricky-ssh --shutdown"' \
          'alias r-shell="tricky-ssh --r-shell"' \
          > "$rc"; \
      done; \
      sed -i 's#^\(root:[^:]*:[^:]*:[^:]*:[^:]*:[^:]*:\).*$#\1/bin/zsh#' /etc/passwd; \
    fi

COPY docker/entrypoint.sh /usr/local/bin/tricky-entrypoint
RUN chmod +x /usr/local/bin/tricky-entrypoint \
  && mkdir -p /var/run/sshd /tmp/runtime-root /workspace \
  && chmod 700 /tmp/runtime-root

EXPOSE 22 8000

ENTRYPOINT ["/usr/local/bin/tricky-entrypoint"]

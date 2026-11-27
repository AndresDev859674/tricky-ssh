FROM golang:1.27-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
COPY web ./web

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tricky-ssh-server ./cmd/tricky-ssh-server \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/tricky-ssh ./cmd/tricky-ssh

FROM alpine:latest

ENV TRICKY_MODE=public \
    TRICKY_SSH_SERVER=localhost:22 \
    TRICKY_PORT=8000 \
    TRICKY_WORKSPACE=/workspace \
    SSH_PASSWORD=tricky \
    TRICKY_SSH_OPTS=StrictHostKeyChecking=accept-new

WORKDIR /app

# Runtime and practical development tools. The web server and companion CLI
# are static Go binaries, so Python and a C compiler toolchain are not needed
# to run tricky-ssh (build-base is kept for in-container development).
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
      ffmpeg \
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
    || echo "Warning: some optional packages could not be installed" >&2

# PipeWire driver for the shared audio layer. Containers normally have no
# PipeWire daemon: mount the host runtime socket to capture host playback, or
# rely on the PulseAudio null sink started by the entrypoint.
RUN apk add --no-cache \
      pipewire \
      pipewire-tools \
      wireplumber \
    || echo "Warning: PipeWire packages could not be installed; audio will use PulseAudio/ALSA" >&2

COPY --from=builder /out/tricky-ssh-server /usr/local/bin/tricky-ssh-server
COPY --from=builder /out/tricky-ssh /usr/local/bin/tricky-ssh

RUN mkdir -p /etc/fish/conf.d \
  && printf '%s\n' \
       'alias reboot="tricky-ssh --reboot"' \
       'alias shutdown="tricky-ssh --shutdown"' \
       'alias r-shell="tricky-ssh --r-shell"' \
       > /etc/fish/conf.d/tricky_aliases.fish

COPY docker/entrypoint.sh /usr/local/bin/tricky-entrypoint
RUN chmod +x /usr/local/bin/tricky-entrypoint \
  && mkdir -p /var/run/sshd /tmp/runtime-root /workspace \
  && chmod 700 /tmp/runtime-root

EXPOSE 22 8000

ENTRYPOINT ["/usr/local/bin/tricky-entrypoint"]

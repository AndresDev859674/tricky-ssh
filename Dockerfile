FROM alpine:latest

ENV PYTHONUNBUFFERED=1 \
    TRICKY_MODE=public \
    TRICKY_SSH_SERVER=localhost:22 \
    TRICKY_PORT=8000 \
    TRICKY_WORKSPACE=/workspace \
    SSH_PASSWORD=tricky \
    TRICKY_SSH_OPTS=StrictHostKeyChecking=accept-new

WORKDIR /app

# Core runtime and development tools.
RUN apk add --no-cache \
      ca-certificates \
      python3 \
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

COPY main.py server.py /app/
COPY src /app/src

RUN gcc -O2 /app/src/cli/tricky-ssh.c -o /usr/local/bin/tricky-ssh -lm \
 && chmod +x /usr/local/bin/tricky-ssh \
 && mkdir -p /etc/fish/conf.d \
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

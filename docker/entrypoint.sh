#!/bin/sh
set -eu

MODE="${TRICKY_MODE:-public}"
SSH_SERVER="${TRICKY_SSH_SERVER:-localhost:22}"
PASSWORD="${SSH_PASSWORD:-tricky}"

case "$MODE" in
    private|network|public|cloudflared) ;;
    *)
        printf 'error: TRICKY_MODE must be "private", "network", "public", or "cloudflared" (got %s)\n' "$MODE" >&2
        exit 2
        ;;
esac

if [ "$PASSWORD" = "tricky" ]; then
    printf 'warning: using default SSH password "tricky"; set SSH_PASSWORD to override\n' >&2
fi

mkdir -p /var/run/sshd /tmp/runtime-root "${TRICKY_WORKSPACE:-/workspace}"
chmod 700 /tmp/runtime-root
printf 'root:%s\n' "$PASSWORD" | chpasswd

# Allow root password login from the web terminal.
if [ -f /etc/ssh/sshd_config ]; then
    sed -i \
        -e 's/^[[:space:]]*#*[[:space:]]*PermitRootLogin.*/PermitRootLogin yes/' \
        -e 's/^[[:space:]]*#*[[:space:]]*PasswordAuthentication.*/PasswordAuthentication yes/' \
        /etc/ssh/sshd_config
    printf '\nPermitRootLogin yes\nPasswordAuthentication yes\nUsePAM no\n' >> /etc/ssh/sshd_config
fi

# Generate host keys only once (the container filesystem is ephemeral otherwise).
ssh-keygen -A >/dev/null 2>&1 || true
/usr/sbin/sshd

# Optional virtual audio sink for the /api/audio endpoint.
export XDG_RUNTIME_DIR=/tmp/runtime-root
if command -v pulseaudio >/dev/null 2>&1; then
    pulseaudio --start --exit-idle-time=-1 --realtime=false >/dev/null 2>&1 || true
    if command -v pactl >/dev/null 2>&1; then
        pactl load-module module-null-sink sink_name=VirtualSink >/dev/null 2>&1 || true
        pactl set-default-sink VirtualSink >/dev/null 2>&1 || true
    fi
fi

# Explicit arguments win over the environment defaults.
if [ "$#" -eq 0 ]; then
    set -- "--$MODE" --ssh-server "$SSH_SERVER"
fi

printf 'Starting: tricky-ssh-server %s\n' "$*"
exec /usr/local/bin/tricky-ssh-server "$@"

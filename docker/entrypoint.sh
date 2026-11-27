#!/bin/sh
set -eu

MODE="${TRICKY_MODE:-public}"
SSH_SERVER="${TRICKY_SSH_SERVER:-localhost:22}"
PASSWORD="${SSH_PASSWORD:-tricky}"

lower() {
    printf '%s' "$1" | tr '[:upper:]' '[:lower:]'
}

parse_bool() {
    case "$(lower "$1")" in
        1|true|yes|on) printf '1' ;;
        0|false|no|off) printf '0' ;;
        *)
            printf 'error: %s must be a boolean (yes/no, true/false, 1/0 or on/off)\n' "$2" >&2
            exit 2
            ;;
    esac
}

case "$MODE" in
    private|network|public|cloudflared) ;;
    *)
        printf 'error: TRICKY_MODE must be "private", "network", "public", or "cloudflared" (got %s)\n' "$MODE" >&2
        exit 2
        ;;
esac

SECURE=1
if [ -n "${TRICKY_SECURE:-}" ]; then
    SECURE=$(parse_bool "$TRICKY_SECURE" TRICKY_SECURE)
fi

if [ "$SECURE" = "1" ]; then
    PASS_AUTH=yes
    NO_ROOT=1
else
    PASS_AUTH=yes
    NO_ROOT=0
fi
if [ -n "${TRICKY_PASS_AUTH:-}" ]; then
    PASS_AUTH="$(lower "$TRICKY_PASS_AUTH")"
    case "$PASS_AUTH" in
        yes|no) ;;
        *) printf 'error: TRICKY_PASS_AUTH must be yes or no\n' >&2; exit 2 ;;
    esac
fi
if [ -n "${TRICKY_NO_ROOT:-}" ]; then
    NO_ROOT=$(parse_bool "$TRICKY_NO_ROOT" TRICKY_NO_ROOT)
fi
BLOCK_MINING="$SECURE"
if [ -n "${TRICKY_BLOCK_MINING:-}" ]; then
    BLOCK_MINING=$(parse_bool "$TRICKY_BLOCK_MINING" TRICKY_BLOCK_MINING)
fi

# The COMPLETE image ships zsh + Starship; use the same shell for non-root users.
LOGIN_SHELL=/bin/sh
if [ "${COMPLETE:-0}" = "1" ] && [ -x /bin/zsh ]; then
    LOGIN_SHELL=/bin/zsh
fi

if [ "$PASSWORD" = "tricky" ]; then
    printf 'warning: using default SSH password "tricky"; set SSH_PASSWORD to override\n' >&2
fi
if [ "$PASS_AUTH" = "no" ]; then
    printf 'password authentication is disabled; SSH clients must use a key or agent\n' >&2
fi

mkdir -p /var/run/sshd /tmp/runtime-root "${TRICKY_WORKSPACE:-/workspace}" /var/log
chmod 700 /tmp/runtime-root
printf 'root:%s\n' "$PASSWORD" | chpasswd

SSH_USER="${TRICKY_SSH_USER:-}"
if [ "$NO_ROOT" = "1" ]; then
    if [ -z "$SSH_USER" ] || [ "$(lower "$SSH_USER")" = "root" ]; then
        SSH_USER="${TRICKY_SSH_NONROOT_USER:-tricky}"
    fi
    if [ "$(lower "$SSH_USER")" = "root" ]; then
        printf 'error: root SSH access is disabled; choose a non-root TRICKY_SSH_USER or set TRICKY_SECURE=0\n' >&2
        exit 2
    fi
    if ! id "$SSH_USER" >/dev/null 2>&1; then
        adduser -D -s "$LOGIN_SHELL" "$SSH_USER" >/dev/null 2>&1 || {
            printf 'error: could not create SSH user %s\n' "$SSH_USER" >&2
            exit 1
        }
    fi
    if [ "$LOGIN_SHELL" = /bin/zsh ]; then
        sed -i "s@^\\($SSH_USER:[^:]*:[^:]*:[^:]*:[^:]*:[^:]*\\).*@\\1:$LOGIN_SHELL@" /etc/passwd
    fi

    HOME_DIR="$(getent passwd "$SSH_USER" | cut -d: -f6)"
    [ -n "$HOME_DIR" ] || HOME_DIR="/home/$SSH_USER"
    KEY_PATH="${TRICKY_SSH_KEY:-/workspace/tricky-ssh_ed25519}"
    # Starship writes its preset here; without the directory zsh prints an error.
    mkdir -p "$HOME_DIR/.ssh" "$HOME_DIR/.config"
    if [ -n "${TRICKY_SSH_PUBLIC_KEY:-}" ]; then
        printf '%s\n' "$TRICKY_SSH_PUBLIC_KEY" > "$HOME_DIR/.ssh/authorized_keys"
    elif [ -f "$KEY_PATH.pub" ]; then
        cat "$KEY_PATH.pub" > "$HOME_DIR/.ssh/authorized_keys"
    elif [ -f "$KEY_PATH" ]; then
        printf 'error: %s has no matching .pub file; set TRICKY_SSH_PUBLIC_KEY\n' "$KEY_PATH" >&2
        exit 1
    else
        ssh-keygen -q -t ed25519 -N '' -f "$KEY_PATH"
        cat "$KEY_PATH.pub" > "$HOME_DIR/.ssh/authorized_keys"
    fi
    chmod 600 "$KEY_PATH"
    # adduser -D leaves the account locked. Give it the configured password so
    # key auth works and sudo can prompt for a password that actually works.
    printf '%s:%s\n' "$SSH_USER" "$PASSWORD" | chpasswd
    adduser "$SSH_USER" wheel >/dev/null 2>&1 || true
    printf '%%wheel ALL=(ALL:ALL) ALL\n' > /etc/sudoers.d/tricky-ssh
    chmod 0440 /etc/sudoers.d/tricky-ssh
    chown -R "$SSH_USER" "$HOME_DIR/.ssh" "$HOME_DIR/.config"
    chmod 700 "$HOME_DIR/.ssh"
    chmod 600 "$HOME_DIR/.ssh/authorized_keys"
    printf 'SSH user: %s (key: %s, shell: %s)\n' "$SSH_USER" "$KEY_PATH" "$LOGIN_SHELL"
else
    SSH_USER="${SSH_USER:-root}"
fi
export TRICKY_SSH_USER="$SSH_USER"
if [ "$NO_ROOT" = "1" ]; then
    export TRICKY_SSH_KEY="${TRICKY_SSH_KEY:-/workspace/tricky-ssh_ed25519}"
fi

ROOT_LOGIN=yes
[ "$NO_ROOT" = "1" ] && ROOT_LOGIN=no
if [ -f /etc/ssh/sshd_config ]; then
    sed -i \
        -e "s/^[[:space:]]*#*[[:space:]]*PermitRootLogin.*/PermitRootLogin $ROOT_LOGIN/" \
        -e "s/^[[:space:]]*#*[[:space:]]*PasswordAuthentication.*/PasswordAuthentication $PASS_AUTH/" \
        -e "s/^[[:space:]]*#*[[:space:]]*KbdInteractiveAuthentication.*/KbdInteractiveAuthentication $PASS_AUTH/" \
        -e 's/^[[:space:]]*#*[[:space:]]*PrintMotd.*/PrintMotd yes/' \
        /etc/ssh/sshd_config
    printf '\nPermitRootLogin %s\nPasswordAuthentication %s\nKbdInteractiveAuthentication %s\nPrintMotd yes\n' \
        "$ROOT_LOGIN" "$PASS_AUTH" "$PASS_AUTH" >> /etc/ssh/sshd_config
    if [ "$BLOCK_MINING" = "1" ]; then
        # sshd enforces what the OpenSSH client cannot express portably.
        printf '\nAllowTcpForwarding no\nPermitTunnel no\nAllowAgentForwarding no\nX11Forwarding no\n' \
            >> /etc/ssh/sshd_config
    fi
fi

# sshd writes to syslog; fail2ban reads /var/log/messages in this image.
mkdir -p /var/log
: > /var/log/messages 2>/dev/null || true
if command -v syslogd >/dev/null 2>&1; then
    syslogd 2>/dev/null || true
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
    if [ -n "${TRICKY_PROXY:-}" ]; then
        set -- "$@" --proxy "$TRICKY_PROXY"
    fi
fi

printf 'Starting: tricky-ssh-server %s\n' "$*"
exec /usr/local/bin/tricky-ssh-server "$@"

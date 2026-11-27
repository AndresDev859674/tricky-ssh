import codecs
import fcntl
import os
import shutil
import pty
import select
import struct
import subprocess
import sys
import termios
import threading
import time


def _log(msg):
    ts = time.strftime("%Y-%m-%d %H:%M:%S", time.gmtime())
    print(f"[{ts}Z] [pty] {msg}", file=sys.stderr, flush=True)

# Environment setup for fish shell, ncurses, PulseAudio, GitHub Actions & Forgejo
env = os.environ.copy()
env["TERM"] = "xterm-256color"
env["COLORTERM"] = "truecolor"
# Force a UTF-8 locale so shells and prompts can emit powerline/Nerd Font glyphs.
locale = os.environ.get("LC_ALL") or os.environ.get("LANG") or ""
if "UTF" not in locale.upper().replace("-", ""):
    env["LANG"] = "C.UTF-8"
    env["LC_ALL"] = "C.UTF-8"
else:
    env["LANG"] = locale
    env["LC_ALL"] = locale
env["PYTHONIOENCODING"] = "utf-8"
env["LESSCHARSET"] = "utf-8"
env["XDG_RUNTIME_DIR"] = "/tmp/runtime-root"
env["PULSE_SERVER"] = "unix:/tmp/runtime-root/pulse/native"
env["fish_greeting"] = ""  # Silence initial fish greeting execution for zero-delay init
env["ESCDELAY"] = "25"     # Prevent ncurses TUI hanging on escape/arrow key sequences

# Workspace directory used as the starting directory for sessions
WORKSPACE_DIR = (
    os.environ.get("TRICKY_WORKSPACE")
    or os.environ.get("GITHUB_WORKSPACE")
    or os.environ.get("FORGEJO_WORKSPACE")
    or os.getcwd()
)

# Ensure runner environment variables are preserved for child processes
if os.environ.get("GITHUB_ACTIONS"):
    env["GITHUB_ACTIONS"] = "true"

# OpenSSH target configured by main.py. When set, sessions run `ssh` instead of a local shell.
SSH_TARGET = None


def configure_ssh(host, port=None, user=None, key=None, options=None):
    """Set the OpenSSH server that every new terminal session connects to."""
    global SSH_TARGET
    SSH_TARGET = {
        "host": host,
        "port": port or 22,
        "user": user,
        "key": key,
        "options": list(options or []),
    }
    destination = f"{user}@{host}" if user else host
    _log(f"ssh target configured: {destination}:{SSH_TARGET['port']}")

# Session storage: sid -> PTYSession
sessions = {}
sessions_lock = threading.Lock()


class PTYSession:
    def __init__(self, sid):
        self.sid = sid
        self.master_fd = None
        self.process = None
        self.lock = threading.Lock()
        self.last_active = time.time()
        self.decoder = codecs.getincrementaldecoder("utf-8")("replace")
        self.alive = False

    def is_running(self):
        with self.lock:
            proc = self.process
            return proc is not None and proc.poll() is None and self.master_fd is not None

    def touch(self):
        self.last_active = time.time()


def set_pty_size(master_fd, cols, rows):
    """Update PTY window dimensions for specific session."""
    try:
        cols = max(10, min(500, int(cols)))
        rows = max(5, min(200, int(rows)))
        s = struct.pack("HHHH", rows, cols, 0, 0)
        fcntl.ioctl(master_fd, termios.TIOCSWINSZ, s)
    except Exception:
        pass


def _close_fd(fd):
    if fd is None:
        return
    try:
        os.close(fd)
    except Exception:
        pass


def _resolve_shell():
    """Pick the best available interactive shell."""
    candidates = (
        ["fish", "--init-command", "set -g fish_greeting ''"],
        ["bash", "--noprofile", "--norc"],
        ["sh"],
    )
    for cmd in candidates:
        if shutil.which(cmd[0]):
            return cmd
    for cmd in candidates:
        for p in (f"/usr/bin/{cmd[0]}", f"/bin/{cmd[0]}"):
            if os.path.exists(p):
                return cmd
    return ["sh"]


def _resolve_ssh_command():
    """Build the ssh command for the configured OpenSSH server, if any."""
    if SSH_TARGET is None:
        return None
    if shutil.which("ssh") is None:
        raise RuntimeError("OpenSSH client 'ssh' not found; install openssh-client")

    cmd = ["ssh", "-tt", "-o", "ServerAliveInterval=30"]
    if SSH_TARGET["port"]:
        cmd += ["-p", str(SSH_TARGET["port"])]
    if SSH_TARGET["key"]:
        cmd += ["-i", SSH_TARGET["key"]]
    for option in SSH_TARGET["options"]:
        cmd += ["-o", option]
    user = SSH_TARGET["user"]
    destination = f"{user}@{SSH_TARGET['host']}" if user else SSH_TARGET["host"]
    cmd.append(destination)
    return cmd


def spawn_session_shell(sid, cols=120, rows=35):
    """Spawn a new isolated shell instance for a session."""
    master_fd, slave_fd = pty.openpty()

    # Set immediate default PTY window geometry before launch
    set_pty_size(master_fd, cols, rows)

    def set_controlling_tty():
        try:
            os.setsid()
        except Exception:
            pass
        try:
            fcntl.ioctl(slave_fd, termios.TIOCSCTTY, 0)
        except Exception:
            pass

    session_cmd = _resolve_ssh_command() or _resolve_shell()
    _log(f"spawn sid={sid} cmd={session_cmd} cwd={WORKSPACE_DIR} cols={cols} rows={rows}")
    try:
        proc = subprocess.Popen(
            session_cmd,
            stdin=slave_fd,
            stdout=slave_fd,
            stderr=slave_fd,
            cwd=WORKSPACE_DIR if os.path.exists(WORKSPACE_DIR) else None,
            preexec_fn=set_controlling_tty,
            env=env,
            close_fds=True,
            text=False,
        )
    except Exception as e:
        _log(f"spawn FAILED sid={sid} cmd={session_cmd} err={e}")
        _close_fd(master_fd)
        _close_fd(slave_fd)
        raise

    os.close(slave_fd)

    try:
        flags = fcntl.fcntl(master_fd, fcntl.F_GETFL)
        fcntl.fcntl(master_fd, fcntl.F_SETFL, flags | os.O_NONBLOCK)
    except Exception as e:
        _log(f"fcntl O_NONBLOCK failed sid={sid} err={e}")

    sess = PTYSession(sid)
    sess.master_fd = master_fd
    sess.process = proc
    sess.alive = True
    sess.last_active = time.time()
    _log(f"spawned sid={sid} pid={proc.pid} fd={master_fd}")

    with sessions_lock:
        old = sessions.get(sid)
        sessions[sid] = sess

    if old is not None and old is not sess:
        _terminate_session(old)

    return sess


def get_or_create_session(sid):
    """Retrieve existing session or spawn a new one if missing/dead."""
    with sessions_lock:
        sess = sessions.get(sid)
        if sess and sess.is_running():
            sess.touch()
            return sess

    return spawn_session_shell(sid)


def _terminate_session(sess):
    """Terminate session process and close PTY descriptor. Caller manages registry."""
    with sess.lock:
        proc = sess.process
        fd = sess.master_fd
        sess.process = None
        sess.master_fd = None
        sess.alive = False
        sess.decoder = codecs.getincrementaldecoder("utf-8")("replace")

    if proc is not None:
        try:
            proc.terminate()
            proc.wait(timeout=1.0)
        except Exception:
            try:
                proc.kill()
                proc.wait(timeout=1.0)
            except Exception:
                pass
    _close_fd(fd)


def destroy_session(sid):
    """Safely terminate session process and close PTY descriptor."""
    with sessions_lock:
        sess = sessions.pop(sid, None)
    if sess:
        _terminate_session(sess)


def restart_session(sid, cols=120, rows=35):
    """Restart a session cleanly and return the new session."""
    destroy_session(sid)
    return spawn_session_shell(sid, cols=cols, rows=rows)


def read_session_output(sess, timeout=0.05):
    """Read available PTY output, decoding UTF-8 safely across chunk boundaries."""
    with sess.lock:
        fd = sess.master_fd
        proc = sess.process

    if fd is None or proc is None:
        return None

    try:
        r, _, _ = select.select([fd], [], [], timeout)
    except Exception as e:
        _log(f"select err sid={sess.sid} err={e}")
        return "" if proc.poll() is None else None

    if not r:
        if proc.poll() is None:
            return ""
        # Process exited; fall through to drain any remaining buffered output.

    chunks = []
    while True:
        with sess.lock:
            fd = sess.master_fd
        if fd is None:
            break
        try:
            data = os.read(fd, 16384)
        except BlockingIOError:
            break
        except OSError as e:
            _log(f"read OSError sid={sess.sid} err={e}")
            data = b""
        if not data:
            # EOF/EIO - no more data available from master fd
            break
        chunks.append(data)
        try:
            r2, _, _ = select.select([fd], [], [], 0)
            if not r2:
                break
        except Exception:
            break

    if not chunks:
        if proc.poll() is not None:
            rc = proc.returncode
            with sess.lock:
                try:
                    tail = sess.decoder.decode(b"", final=True)
                except Exception:
                    tail = ""
                sess.decoder = codecs.getincrementaldecoder("utf-8")("replace")
            _log(f"eof sid={sess.sid} rc={rc} tail={len(tail)}")
            return tail if tail else None
        return ""

    data = b"".join(chunks)
    with sess.lock:
        try:
            text = sess.decoder.decode(data)
        except Exception:
            sess.decoder = codecs.getincrementaldecoder("utf-8")("replace")
            text = data.decode("utf-8", errors="replace")
    return text


def write_session_input(sess, data):
    with sess.lock:
        fd = sess.master_fd
        proc = sess.process
    if fd is None or proc is None or proc.poll() is not None:
        return False
    try:
        if isinstance(data, str):
            data = data.encode("utf-8")
        view = memoryview(data)
        while view:
            try:
                n = os.write(fd, view)
                view = view[n:]
            except BlockingIOError:
                select.select([], [fd], [], 0.05)
        return True
    except Exception:
        return False


def cleanup_stale_sessions():
    """Background garbage collector for inactive or dead PTY sessions."""
    while True:
        time.sleep(30)
        now = time.time()
        to_delete = []
        with sessions_lock:
            for sid, sess in sessions.items():
                if now - sess.last_active > 600 or not sess.is_running():
                    to_delete.append(sid)
        for sid in to_delete:
            destroy_session(sid)


threading.Thread(target=cleanup_stale_sessions, daemon=True).start()

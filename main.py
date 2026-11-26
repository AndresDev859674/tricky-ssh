import argparse
import getpass
import http.server
import json
import os
import shlex
import shutil
import socket
import socketserver
import subprocess
import sys
import time
import traceback
import urllib.error
import urllib.parse
import urllib.request

from src.gui import HTML_PAGE
from src.pty import (
    WORKSPACE_DIR,
    configure_ssh,
    destroy_session,
    get_or_create_session,
    read_session_output,
    restart_session,
    set_pty_size,
    write_session_input,
    sessions,
    sessions_lock,
)

PORT = int(os.environ.get("TRICKY_PORT", os.environ.get("PORT", "8000")))
HOST = os.environ.get("TRICKY_HOST", "0.0.0.0")
DEBUG = os.environ.get("TRICKY_DEBUG", "1") != "0"


def log(msg, *args):
    ts = time.strftime("%Y-%m-%d %H:%M:%S", time.gmtime())
    line = f"[{ts}Z] {msg}"
    if args:
        line += " " + " ".join(str(a) for a in args)
    print(line, file=sys.stderr, flush=True)


def format_bytes(size):
    """Format file sizes into human-readable representation."""
    if size >= 1073741824:
        return f"{size / 1073741824:.2f} GB"
    if size >= 1048576:
        return f"{size / 1048576:.2f} MB"
    if size >= 1024:
        return f"{size / 1024:.2f} KB"
    return f"{size} B"


def get_system_stats():
    """Collect real-time CPU, Memory, and Disk usage metrics."""
    mem_total, mem_avail, mem_free = 0, 0, 0
    try:
        with open("/proc/meminfo", "r", encoding="utf-8") as f:
            for line in f:
                parts = line.split()
                if line.startswith("MemTotal:"):
                    mem_total = int(parts[1]) // 1024
                elif line.startswith("MemAvailable:"):
                    mem_avail = int(parts[1]) // 1024
                elif line.startswith("MemFree:"):
                    mem_free = int(parts[1]) // 1024
    except Exception:
        pass
    mem_used = max(0, mem_total - mem_avail)

    try:
        st = os.statvfs("/")
        disk_total = round((st.f_blocks * st.f_frsize) / (1024**3), 1)
        disk_free = round((st.f_bavail * st.f_frsize) / (1024**3), 1)
        disk_used = round(max(0.0, disk_total - disk_free), 1)
    except Exception:
        disk_total, disk_used, disk_free = 0.0, 0.0, 0.0

    cpu_sockets = 1
    try:
        physical_ids = set()
        with open("/proc/cpuinfo", "r", encoding="utf-8") as f:
            for line in f:
                if line.startswith("physical id"):
                    parts = line.split(":", 1)
                    if len(parts) > 1:
                        physical_ids.add(parts[1].strip())
        if physical_ids:
            cpu_sockets = len(physical_ids)
    except Exception:
        pass

    try:
        loads = os.getloadavg()
        cpu_count = os.cpu_count() or 1
        cpu_pct = min(100.0, round((loads[0] / cpu_count) * 100, 1))
    except Exception:
        cpu_pct = 0.0
        loads = (0.0, 0.0, 0.0)
        cpu_count = 1

    return {
        "cpu": cpu_pct,
        "cpu_count": cpu_count,
        "cpu_sockets": cpu_sockets,
        "load_avg": [round(l, 2) for l in loads],
        "mem_used": mem_used,
        "mem_avail": mem_avail,
        "mem_free": mem_free,
        "mem_total": mem_total,
        "disk_used": disk_used,
        "disk_free": disk_free,
        "disk_total": disk_total,
    }


def get_disk_details():
    """Retrieve mounted filesystem partition metrics."""
    mounts = []
    targets = ["/", "/tmp", "/workspace", "/home", WORKSPACE_DIR]
    seen_paths = set()

    for path in targets:
        if path and os.path.exists(path):
            try:
                st = os.statvfs(path)
                real_path = os.path.realpath(path)
                if real_path not in seen_paths:
                    seen_paths.add(real_path)
                    total = round((st.f_blocks * st.f_frsize) / (1024**3), 2)
                    free = round((st.f_bavail * st.f_frsize) / (1024**3), 2)
                    used = round(max(0.0, total - free), 2)
                    pct = min(100.0, round((used / (total or 1)) * 100, 1))
                    mounts.append(
                        {
                            "mount": path,
                            "total": f"{total} GB",
                            "used": f"{used} GB",
                            "free": f"{free} GB",
                            "pct": f"{pct}%",
                        }
                    )
            except Exception:
                pass
    return mounts


class TerminalHandler(http.server.SimpleHTTPRequestHandler):
    timeout = 300

    def log_message(self, format, *args):
        log(f"HTTP {self.address_string()} {format % args}")

    def log_error(self, format, *args):
        log(f"HTTP-ERR {self.address_string()} {format % args}")

    def get_sid(self):
        parsed = urllib.parse.urlparse(self.path)
        qs = urllib.parse.parse_qs(parsed.query)
        return qs.get("sid", ["default_session"])[0]

    def _send_json(self, payload, status=200):
        data = json.dumps(payload).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)
        self.wfile.flush()

    def handle_proxy(self):
        """Reverse proxy requests to local services running on specified ports."""
        port = None
        try:
            parts = self.path.split("/", 3)
            if len(parts) < 3 or not parts[2].isdigit():
                self.send_error(400, "Invalid proxy path format. Use /proxy/<port>/")
                return

            port = int(parts[2])
            subpath = "/" + parts[3] if len(parts) > 3 else "/"
            target_url = f"http://127.0.0.1:{port}{subpath}"

            headers = {k: v for k, v in self.headers.items() if k.lower() not in ["host", "connection"]}
            body = None
            if self.command in ["POST", "PUT", "PATCH"]:
                length = int(self.headers.get("Content-Length", 0))
                if length > 0:
                    body = self.rfile.read(length)

            req = urllib.request.Request(target_url, data=body, headers=headers, method=self.command)
            with urllib.request.urlopen(req, timeout=10) as resp:
                self.send_response(resp.status)
                for k, v in resp.getheaders():
                    if k.lower() not in ["transfer-encoding", "content-length", "connection"]:
                        self.send_header(k, v)
                resp_body = resp.read()
                self.send_header("Content-Length", str(len(resp_body)))
                self.end_headers()
                self.wfile.write(resp_body)
                self.wfile.flush()
        except Exception:
            self.send_response(502)
            self.send_header("Content-Type", "text/plain")
            self.end_headers()
            msg = f"Proxy Error: Could not connect to local service on port {port}." if port is not None else "Proxy Error."
            self.wfile.write(msg.encode("utf-8"))

    def do_GET(self):
        sid = self.get_sid()

        if self.path.startswith("/proxy/"):
            self.handle_proxy()
        elif self.path == "/":
            data = HTML_PAGE.encode("utf-8")
            self.send_response(200)
            self.send_header("Content-Type", "text/html; charset=utf-8")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        elif self.path.startswith("/api/disk_details"):
            self._send_json(get_disk_details())
        elif self.path.startswith("/api/files/download_dir"):
            qs = urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query)
            raw_path = qs.get("path", [""])[0]
            target_dir = os.path.abspath(urllib.parse.unquote(raw_path))

            if os.path.exists(target_dir) and os.path.isdir(target_dir):
                clean_target = target_dir.rstrip("/")
                dirname = os.path.basename(clean_target) or "root"

                self.send_response(200)
                self.send_header("Content-Type", "application/x-tar")
                self.send_header("Content-Disposition", f'attachment; filename="{dirname}.tar"')
                self.end_headers()

                parent_dir = os.path.dirname(clean_target) if clean_target else "/"
                base_dir = os.path.basename(clean_target) if clean_target else "."

                tar_cmd = [
                    "tar",
                    "--ignore-failed-read",
                    "--warning=no-file-changed",
                    "-cf",
                    "-",
                    "--exclude=proc",
                    "--exclude=sys",
                    "--exclude=dev",
                    "--exclude=run",
                    "--exclude=tmp",
                    "--exclude=mnt",
                    "--exclude=media",
                    "--exclude=lost+found",
                    "-C",
                    parent_dir,
                    base_dir,
                ]

                proc = None
                try:
                    proc = subprocess.Popen(tar_cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
                    while True:
                        chunk = proc.stdout.read(65536)
                        if not chunk:
                            break
                        self.wfile.write(chunk)
                    self.wfile.flush()
                except Exception:
                    pass
                finally:
                    if proc is not None and proc.poll() is None:
                        proc.terminate()
            else:
                self.send_error(404)
        elif self.path.startswith("/api/files/download"):
            qs = urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query)
            raw_path = qs.get("path", [""])[0]
            file_path = os.path.abspath(urllib.parse.unquote(raw_path))

            if os.path.exists(file_path) and os.path.isfile(file_path):
                filename = os.path.basename(file_path)
                file_size = os.path.getsize(file_path)
                self.send_response(200)
                self.send_header("Content-Type", "application/octet-stream")
                self.send_header("Content-Disposition", f'attachment; filename="{filename}"')
                self.send_header("Content-Length", str(file_size))
                self.end_headers()
                try:
                    with open(file_path, "rb") as f:
                        while True:
                            chunk = f.read(65536)
                            if not chunk:
                                break
                            self.wfile.write(chunk)
                    self.wfile.flush()
                except Exception:
                    pass
            else:
                self.send_error(404)
        elif self.path.startswith("/api/files"):
            qs = urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query)
            raw_target = qs.get("path", [WORKSPACE_DIR])[0]
            target_dir = os.path.abspath(urllib.parse.unquote(raw_target))

            if not os.path.exists(target_dir) or not os.path.isdir(target_dir):
                target_dir = WORKSPACE_DIR if os.path.exists(WORKSPACE_DIR) else os.getcwd()

            files_list = []
            parent_dir = os.path.dirname(target_dir) if target_dir != "/" else None

            try:
                for entry in os.scandir(target_dir):
                    try:
                        files_list.append(
                            {
                                "name": entry.name,
                                "path": entry.path,
                                "is_dir": entry.is_dir(),
                                "size": format_bytes(entry.stat().st_size) if not entry.is_dir() else "-",
                            }
                        )
                    except Exception:
                        continue
                files_list.sort(key=lambda x: (not x["is_dir"], x["name"].lower()))
                self._send_json({"current_path": target_dir, "parent_path": parent_dir, "files": files_list})
            except Exception:
                self.send_response(500)
                self.end_headers()
        elif self.path.startswith("/api/procs"):
            try:
                out = subprocess.check_output(["ps", "-eo", "pid,user,%cpu,%mem,comm", "--sort=-%mem"]).decode(
                    "utf-8", errors="ignore"
                )
                lines = out.strip().split("\n")
                procs = []
                for line in lines[1:15]:
                    parts = line.split(None, 4)
                    if len(parts) == 5:
                        procs.append({"pid": parts[0], "user": parts[1], "cpu": parts[2], "mem": parts[3], "cmd": parts[4]})
                self._send_json(procs)
            except Exception:
                self.send_response(500)
                self.end_headers()
        elif self.path.startswith("/api/stats"):
            self._send_json(get_system_stats())
        elif self.path.startswith("/api/ping"):
            data = b"pong"
            self.send_response(200)
            self.send_header("Content-Type", "text/plain")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            self.wfile.flush()
        elif self.path.startswith("/api/debug"):
            with sessions_lock:
                sess_info = []
                for k, s in sessions.items():
                    with s.lock:
                        sess_info.append({
                            "sid": k,
                            "running": s.process is not None and s.process.poll() is None,
                            "pid": s.process.pid if s.process else None,
                            "fd": s.master_fd,
                            "last_active": s.last_active,
                        })
            self._send_json({
                "ok": True,
                "sessions": sess_info,
                "cwd": os.getcwd(),
                "workspace": WORKSPACE_DIR,
                "shell_path": shutil.which("fish") or shutil.which("bash") or shutil.which("sh"),
            })
        elif self.path.startswith("/api/download"):
            self.send_response(200)
            self.send_header("Content-Type", "application/x-tar")
            self.send_header("Content-Disposition", 'attachment; filename="tricky-workspace.tar"')
            self.end_headers()

            tar_cmd = [
                "tar",
                "--ignore-failed-read",
                "--warning=no-file-changed",
                "-cf",
                "-",
                "--exclude=proc",
                "--exclude=sys",
                "--exclude=dev",
                "--exclude=run",
                "--exclude=tmp",
                "--exclude=mnt",
                "--exclude=media",
                "--exclude=lost+found",
                "-C",
                os.path.dirname(WORKSPACE_DIR) or "/",
                os.path.basename(WORKSPACE_DIR) or ".",
            ]

            proc = None
            try:
                proc = subprocess.Popen(tar_cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
                while True:
                    chunk = proc.stdout.read(65536)
                    if not chunk:
                        break
                    self.wfile.write(chunk)
                self.wfile.flush()
            except Exception:
                pass
            finally:
                if proc is not None and proc.poll() is None:
                    proc.terminate()
        elif self.path.startswith("/api/read"):
            log(f"/api/read sid={sid} from={self.address_string()}")
            sess = get_or_create_session(sid)
            # Polling fallback for tunnels/proxies that buffer SSE.
            text = read_session_output(sess, timeout=0.4)
            exited = (text is None) and (not sess.is_running())
            if text is None:
                text = ""
            log(f"/api/read sid={sid} bytes={len(text.encode('utf-8', 'ignore'))} exited={exited} running={sess.is_running()}")
            self._send_json({"output": text, "exited": exited})
        elif self.path.startswith("/api/stream"):
            log(f"/api/stream CONNECT sid={sid} from={self.address_string()}")
            sess = get_or_create_session(sid)
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "keep-alive")
            self.send_header("X-Accel-Buffering", "no")
            self.end_headers()
            # Initial SSE comment to confirm stream is alive through proxies/tunnels
            self.wfile.write(b": connected\n\n")
            self.wfile.flush()

            try:
                last_keepalive = time.time()
                sent_bytes = 0
                while True:
                    text = read_session_output(sess, timeout=0.05)
                    if text is None:
                        if not sess.is_running():
                            payload = json.dumps({"output": "\r\n[process exited]\r\n"})
                            self.wfile.write(f"data: {payload}\n\n".encode("utf-8"))
                            self.wfile.flush()
                        log(f"/api/stream END sid={sid} sent={sent_bytes} running={sess.is_running()}")
                        break
                    if text:
                        payload = json.dumps({"output": text})
                        data = f"data: {payload}\n\n".encode("utf-8")
                        self.wfile.write(data)
                        self.wfile.flush()
                        sent_bytes += len(data)
                    else:
                        now = time.time()
                        if now - last_keepalive >= 10:
                            self.wfile.write(b": keepalive\n\n")
                            self.wfile.flush()
                            last_keepalive = now
            except (BrokenPipeError, ConnectionResetError, OSError) as e:
                log(f"/api/stream DISCONNECT sid={sid} err={e}")
        elif self.path.startswith("/api/audio"):
            self.send_response(200)
            self.send_header("Content-Type", "audio/mpeg")
            self.send_header("Cache-Control", "no-cache, no-store, must-revalidate")
            self.send_header("Pragma", "no-cache")
            self.send_header("Expires", "0")
            self.send_header("Connection", "keep-alive")
            self.end_headers()
            self.wfile.flush()

            ffmpeg_cmd = [
                "ffmpeg",
                "-hide_banner",
                "-loglevel",
                "error",
                "-thread_queue_size",
                "1024",
                "-f",
                "pulse",
                "-i",
                "default",
                "-acodec",
                "libmp3lame",
                "-b:a",
                "128k",
                "-ar",
                "44100",
                "-ac",
                "2",
                "-af",
                "volume=2.5",
                "-f",
                "mp3",
                "-",
            ]
            proc = None
            try:
                proc = subprocess.Popen(ffmpeg_cmd, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
                while True:
                    data = proc.stdout.read(8192)
                    if not data:
                        break
                    self.wfile.write(data)
                    self.wfile.flush()
            except (BrokenPipeError, ConnectionResetError, OSError):
                pass
            finally:
                if proc is not None and proc.poll() is None:
                    proc.terminate()
        else:
            self.send_error(404)

    def do_POST(self):
        sid = self.get_sid()

        if self.path.startswith("/proxy/"):
            self.handle_proxy()
        elif self.path.startswith("/api/files/delete"):
            length = int(self.headers.get("Content-Length", 0))
            body = self.rfile.read(length).decode("utf-8", errors="ignore")
            try:
                data = json.loads(body)
                raw_path = data.get("path", "")
                target_path = os.path.abspath(urllib.parse.unquote(raw_path))
                if os.path.exists(target_path):
                    if os.path.isfile(target_path):
                        os.remove(target_path)
                    elif os.path.isdir(target_path):
                        shutil.rmtree(target_path)
                self.send_response(200)
                self.end_headers()
            except Exception:
                self.send_response(400)
                self.end_headers()
        elif self.path.startswith("/api/kill"):
            length = int(self.headers.get("Content-Length", 0))
            body = self.rfile.read(length).decode("utf-8", errors="ignore")
            try:
                data = json.loads(body)
                pid = int(data.get("pid", 0))
                if pid > 1:
                    os.kill(pid, 15)
                self.send_response(200)
                self.end_headers()
            except Exception:
                self.send_response(400)
                self.end_headers()
        elif self.path.startswith("/api/upload"):
            length = int(self.headers.get("Content-Length", 0))
            raw_filename = self.headers.get("X-File-Name", "uploaded_file")
            filename = urllib.parse.unquote(raw_filename)

            qs = urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query)
            raw_target_dir = qs.get("target_dir", [WORKSPACE_DIR])[0]
            target_dir = os.path.abspath(urllib.parse.unquote(raw_target_dir))
            if not os.path.exists(target_dir) or not os.path.isdir(target_dir):
                target_dir = WORKSPACE_DIR if os.path.exists(WORKSPACE_DIR) else os.getcwd()

            filepath = os.path.join(target_dir, os.path.basename(filename))

            try:
                chunk_size = 65536
                remaining = length
                with open(filepath, "wb") as f:
                    while remaining > 0:
                        read_bytes = min(remaining, chunk_size)
                        chunk = self.rfile.read(read_bytes)
                        if not chunk:
                            break
                        f.write(chunk)
                        remaining -= len(chunk)

                self._send_json({"status": "ok"})
            except Exception:
                self.send_response(500)
                self.end_headers()
        elif self.path.startswith("/api/input"):
            length = int(self.headers.get("Content-Length", 0))
            body = self.rfile.read(length).decode("utf-8", errors="ignore")
            try:
                data = json.loads(body)
                user_input = data.get("input", "")
                sess = get_or_create_session(sid)
                ok = True
                if user_input:
                    ok = write_session_input(sess, user_input)
                log(f"/api/input sid={sid} bytes={len(user_input.encode('utf-8','ignore'))} ok={ok} running={sess.is_running()}")
                self.send_response(200)
                self.end_headers()
            except Exception as e:
                log(f"/api/input ERROR sid={sid} err={e}")
                self.send_response(400)
                self.end_headers()
        elif self.path.startswith("/api/resize"):
            length = int(self.headers.get("Content-Length", 0))
            body = self.rfile.read(length).decode("utf-8", errors="ignore")
            try:
                data = json.loads(body)
                cols = int(data.get("cols", 80))
                rows = int(data.get("rows", 24))
                sess = get_or_create_session(sid)
                with sess.lock:
                    fd = sess.master_fd
                if fd is not None:
                    set_pty_size(fd, cols, rows)
                log(f"/api/resize sid={sid} cols={cols} rows={rows}")
                self.send_response(200)
                self.end_headers()
            except Exception as e:
                log(f"/api/resize ERROR sid={sid} err={e}")
                self.send_response(400)
                self.end_headers()
        elif self.path.startswith("/api/restart"):
            length = int(self.headers.get("Content-Length", 0))
            body = self.rfile.read(length).decode("utf-8", errors="ignore") if length > 0 else "{}"
            try:
                data = json.loads(body) if body else {}
                cols = int(data.get("cols", 120))
                rows = int(data.get("rows", 35))
                log(f"/api/restart sid={sid} cols={cols} rows={rows}")
                restart_session(sid, cols=cols, rows=rows)
                self.send_response(200)
                self.send_header("Content-Type", "application/json")
                self.end_headers()
                self.wfile.write(b'{"status":"ok"}')
            except Exception as e:
                log(f"/api/restart ERROR sid={sid} err={e}\n{traceback.format_exc()}")
                self.send_response(500)
                self.end_headers()
        else:
            self.send_error(404)


class ThreadedHTTPServer(socketserver.ThreadingMixIn, socketserver.TCPServer):
    daemon_threads = True
    allow_reuse_address = True


def get_local_ip():
    """Best-effort detection of the LAN/home IPv4 address of this machine."""
    candidates = []
    try:
        # No packets are sent; this only asks the kernel which interface would be used.
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as s:
            s.connect(("192.0.2.1", 80))
            candidates.append(s.getsockname()[0])
    except Exception:
        pass
    try:
        for info in socket.getaddrinfo(socket.gethostname(), None, socket.AF_INET):
            candidates.append(info[4][0])
    except Exception:
        pass

    for ip in candidates:
        if ip and not ip.startswith(("127.", "169.254.")) and ip != "0.0.0.0":
            return ip
    return None


def get_public_ip():
    for url in ("https://api.ipify.org", "https://ifconfig.me/ip", "https://icanhazip.com"):
        try:
            req = urllib.request.Request(url, headers={"User-Agent": "tricky-ssh"})
            with urllib.request.urlopen(req, timeout=5) as resp:
                ip = resp.read().decode("utf-8", errors="ignore").strip()
                if ip:
                    return ip
        except Exception:
            continue
    return None


def _default_ssh_user():
    """Best-effort lookup of the local user name for --ssh-user."""
    try:
        return getpass.getuser()
    except Exception:
        return "root"


def _parse_port(value):
    try:
        port = int(value)
    except (TypeError, ValueError):
        raise argparse.ArgumentTypeError(f"invalid SSH port: {value!r}") from None
    if not 1 <= port <= 65535:
        raise argparse.ArgumentTypeError(f"SSH port out of range: {port}")
    return port


def parse_ssh_server(value):
    """Parse [USER@]HOST[:PORT] into a (host, port, user) triple."""
    raw = value.strip()
    if not raw:
        raise argparse.ArgumentTypeError("SSH server must not be empty")

    user = None
    if "@" in raw:
        user, raw = raw.rsplit("@", 1)
        if not user or not raw:
            raise argparse.ArgumentTypeError(f"invalid SSH server {value!r}; expected [USER@]HOST[:PORT]")

    if raw.startswith("["):
        end = raw.find("]")
        if end < 0:
            raise argparse.ArgumentTypeError(f"invalid SSH server {value!r}; expected [IPv6]:PORT")
        host = raw[1:end]
        rest = raw[end + 1:]
        if not rest:
            if not host:
                raise argparse.ArgumentTypeError("SSH server host must not be empty")
            return host, None, user
        if not rest.startswith(":"):
            raise argparse.ArgumentTypeError(f"invalid SSH server {value!r}; expected [IPv6]:PORT")
        return host, _parse_port(rest[1:]), user

    if raw.count(":") > 1:
        # Bare IPv6 address without a port.
        return raw, None, user
    host, sep, port_text = raw.rpartition(":")
    if sep and port_text.isdigit():
        if not host:
            raise argparse.ArgumentTypeError(f"invalid SSH server {value!r}; missing host")
        return host, _parse_port(port_text), user
    return raw, None, user


def parse_args(argv=None):
    parser = argparse.ArgumentParser(
        prog="tricky-ssh",
        description="Browser-based terminal interface for an OpenSSH server.",
        epilog="A mode (--private, --network, or --public) and --ssh-server are both required.",
    )
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--private", action="store_true", help="listen on 127.0.0.1 only")
    mode.add_argument(
        "--network",
        action="store_true",
        help="listen on this machine's LAN/home IP address (reachable from your own network only)",
    )
    mode.add_argument("--public", action="store_true", help="listen on all interfaces (0.0.0.0)")
    parser.add_argument(
        "--ssh-server",
        required=True,
        type=parse_ssh_server,
        metavar="HOST[:PORT]",
        help="SSH server for the web terminal, e.g. localhost:22, user@host, [::1]:2222",
    )
    parser.add_argument(
        "--ssh-user",
        default=None,
        metavar="USER",
        help="SSH user (default: user in --ssh-server, TRICKY_SSH_USER, or current user)",
    )
    parser.add_argument(
        "--ssh-key",
        default=os.environ.get("TRICKY_SSH_KEY"),
        metavar="PATH",
        help="private key passed to ssh -i",
    )
    parser.add_argument(
        "--ssh-opt",
        action="append",
        default=shlex.split(os.environ.get("TRICKY_SSH_OPTS", "")),
        metavar="OPTION",
        help="extra ssh -o option, repeatable (also TRICKY_SSH_OPTS)",
    )
    parser.add_argument(
        "--port",
        type=int,
        default=PORT,
        metavar="PORT",
        help="web server port (default: %(default)s, or TRICKY_PORT/PORT)",
    )
    args = parser.parse_args(argv)
    if not 1 <= args.port <= 65535:
        parser.error(f"--port must be between 1 and 65535 (got {args.port})")
    return args


def main(argv=None):
    args = parse_args(argv)

    if shutil.which("ssh") is None:
        print("error: OpenSSH client 'ssh' not found; install openssh-client", file=sys.stderr)
        return 1
    if args.ssh_key and not os.path.isfile(args.ssh_key):
        print(f"error: SSH key not found: {args.ssh_key}", file=sys.stderr)
        return 1

    if args.private:
        host = "127.0.0.1"
        mode_label = "private (loopback only)"
    elif args.network:
        host = os.environ.get("TRICKY_NETWORK_HOST") or get_local_ip()
        if not host:
            print(
                "error: could not detect a local network address for --network; "
                "set TRICKY_NETWORK_HOST or use --private/--public",
                file=sys.stderr,
            )
            return 1
        mode_label = f"network (LAN address {host})"
    else:
        host = "0.0.0.0"
        mode_label = "public (all interfaces)"

    ssh_host, ssh_port, server_user = args.ssh_server
    ssh_user = args.ssh_user or server_user or os.environ.get("TRICKY_SSH_USER") or _default_ssh_user()
    configure_ssh(
        host=ssh_host,
        port=ssh_port,
        user=ssh_user,
        key=os.path.abspath(args.ssh_key) if args.ssh_key else None,
        options=args.ssh_opt,
    )

    destination = f"{ssh_user}@{ssh_host}" if ssh_user else ssh_host
    if ssh_port:
        destination += f":{ssh_port}"

    with ThreadedHTTPServer((host, args.port), TerminalHandler) as httpd:
        print(f"tricky-ssh listening on http://{host}:{args.port}", flush=True)
        print(f"mode: {mode_label}", flush=True)
        print(f"SSH target: {destination}", flush=True)
        if args.network:
            print("Reachable from devices on the same network.", flush=True)
        elif args.public:
            public_ip = get_public_ip()
            if public_ip:
                print(f"Detected public IP: {public_ip}", flush=True)
        print("Press Ctrl+C to stop.", flush=True)
        try:
            httpd.serve_forever()
        except KeyboardInterrupt:
            pass
    return 0


if __name__ == "__main__":
    sys.exit(main())

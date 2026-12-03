"""Exercise the packaged binary on a disposable GitHub-hosted runner."""
import argparse
import ctypes
import hashlib
import http.server
import json
import os
from pathlib import Path
import secrets
import shutil
import signal
import socket
import socketserver
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

HOST = "api.demo.localhost"


class Backend(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"hello from Python")


def loopback_backend(port):
    # HTTPServer does a reverse DNS lookup between bind and listen. This fixture
    # only serves a numeric loopback address and doesn't use the server name.
    return socketserver.ThreadingTCPServer(("127.0.0.1", port), Backend)


def check(cli, state, port, backend_port, system_trust):
    discovery = json.loads((state / "control.json").read_text())
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def request(method, path, key, body=None, expected=200):
        headers = {"Authorization": "Bearer " + discovery["token"],
                   "Registration-Key": key, "Content-Type": "application/json"}
        data = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(discovery["endpoint"] + path, data, headers, method=method)
        try:
            response = opener.open(req, timeout=5)
        except urllib.error.HTTPError as error:
            response = error
        with response:
            assert response.status == expected, (method, path, response.status, response.read())
            return json.loads(response.read() or b"null")

    key = secrets.token_hex(32)
    spec = {"hostname": HOST, "port": backend_port, "ttlSeconds": 15}
    route = request("POST", "/v1/routes", key, spec, 201)
    path = "/v1/routes/" + route["id"]
    renewed = request("POST", path + "/renew", key)
    assert renewed["revision"] > route["revision"]
    trust = json.loads(subprocess.check_output([*cli, "trust", "status"]))
    assert trust["systemTrusted"] == system_trust, trust
    # Verify hostname and leaf chain independently of the runner's DNS resolver.
    context = ssl.create_default_context(cafile=trust["pem"])
    with socket.create_connection(("127.0.0.1", port), timeout=5) as raw:
        with context.wrap_socket(raw, server_hostname=HOST) as tls:
            tls.sendall(f"GET / HTTP/1.0\r\nHost: {HOST}\r\n\r\n".encode())
            with tls.makefile("rb") as stream:
                assert stream.read().endswith(b"hello from Python")
    # An abandoned lease must expire even while the backend still accepts traffic.
    time.sleep(spec["ttlSeconds"] + 1)
    request("GET", path, key, expected=404)
    successor = secrets.token_hex(32)
    active = request("POST", "/v1/routes", successor, spec, 201)
    request("DELETE", path, key, expected=404)
    assert request("GET", "/v1/hosts/" + HOST, successor)["id"] == active["id"]
    request("DELETE", "/v1/routes/" + active["id"], successor, expected=204)


def windows_ctrl_c(pid):
    # This short-lived sender joins only the private console of the CLI under test.
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    kernel.FreeConsole()
    if not kernel.AttachConsole(pid):
        raise ctypes.WinError(ctypes.get_last_error())
    if not kernel.SetConsoleCtrlHandler(None, True):
        raise ctypes.WinError(ctypes.get_last_error())
    if not kernel.GenerateConsoleCtrlEvent(0, 0):
        raise ctypes.WinError(ctypes.get_last_error())


def check_interrupt(cli, backend_port):
    flags = subprocess.CREATE_NEW_CONSOLE if os.name == "nt" else 0
    for command in (["register", "external", str(backend_port)],
                    ["run", "managed", "--", sys.executable, __file__, "--serve-managed"]):
        with subprocess.Popen([*cli, *command], creationflags=flags) as process:
            try:
                for _ in range(100):
                    rows = json.loads(subprocess.check_output([*cli, "routes", "--json"]))
                    route = next((r for r in rows if r["hostname"] == command[1] + ".localhost"), None)
                    if route and not route.get("pending"):
                        break
                    if process.poll() is not None:
                        raise RuntimeError(f"{command[0]} exited before becoming ready")
                    time.sleep(0.1)
                else:
                    raise TimeoutError(f"{command[1]}.localhost never became ready; last route: {route!r}")
                if os.name == "nt":
                    subprocess.run([sys.executable, __file__, "--ctrl-c", str(process.pid)], check=True)
                else:
                    process.send_signal(signal.SIGINT)
                process.wait(timeout=10)
                if command[0] == "run":
                    with socket.socket() as probe:
                        probe.settimeout(2)
                        assert probe.connect_ex(("127.0.0.1", route["upstream"]["port"])) != 0
                assert json.loads(subprocess.check_output([*cli, "routes", "--json"])) == []
            finally:
                if process.poll() is None:
                    process.kill()
    with urllib.request.urlopen(f"http://127.0.0.1:{backend_port}", timeout=5) as response:
        assert response.read() == b"hello from Python"


def unpack_binary(dist, destination):
    target, arch = subprocess.check_output(["go", "env", "GOOS", "GOARCH"], text=True).split()
    extension = "zip" if target == "windows" else "tar.gz"
    archive, = dist.glob(f"gportless_*_{target}_{arch}.{extension}")
    checksums = {}
    for line in (dist / "checksums.txt").read_text().splitlines():
        digest, name = line.split()
        checksums[name] = digest
    with archive.open("rb") as source:
        if hashlib.file_digest(source, "sha256").hexdigest() != checksums[archive.name]:
            raise ValueError(f"Checksum mismatch for {archive.name}")
    shutil.unpack_archive(archive, destination)
    return destination / ("gportless.exe" if target == "windows" else "gportless")


def main(system_trust):
    with tempfile.TemporaryDirectory() as work:
        state = Path(work)
        binary = unpack_binary(Path("dist"), state / "package")
        config = state / "config.toml"
        config.touch()
        cli = [str(binary), "--state-dir", work, "--config", str(config)]
        # Generate a fresh CA for this run.
        os.environ["LOCALAPPDATA" if os.name == "nt" else "XDG_DATA_HOME"] = work
        with loopback_backend(0) as backend:
            backend_port = backend.server_address[1]
            threading.Thread(target=backend.serve_forever, daemon=True).start()
            with socket.socket() as probe:
                probe.bind(("127.0.0.1", 0))
                port = probe.getsockname()[1]
            try:
                if system_trust:
                    for _ in range(2):
                        subprocess.run([*cli, "trust"], check=True, timeout=60)
                subprocess.run([*cli, "proxy", "start", "--https-port", str(port)], check=True)
                try:
                    doctor = subprocess.run([*cli, "doctor", "localhost"], capture_output=True, text=True, timeout=15)
                    print(doctor.stdout, end="", flush=True)
                    print(doctor.stderr, end="", file=sys.stderr, flush=True)
                    if system_trust:
                        doctor.check_returncode()
                    elif doctor.returncode == 0 or "system TLS verification failed" not in doctor.stderr:
                        raise AssertionError(f"Unexpected doctor result: {doctor.stdout} {doctor.stderr}")
                    check(cli, state, port, backend_port, system_trust)
                    check_interrupt(cli, backend_port)
                finally:
                    subprocess.run([*cli, "proxy", "stop", "--force"], check=True)
            finally:
                backend.shutdown()
                if system_trust:
                    subprocess.run([*cli, "trust", "remove"], check=True, timeout=60)
                status = json.loads(subprocess.check_output([*cli, "trust", "status"]))
                assert not status["systemTrusted"], status


if __name__ == "__main__":
    if sys.argv[1:2] == ["--ctrl-c"]:
        windows_ctrl_c(int(sys.argv[2]))
    elif sys.argv[1:] == ["--serve-managed"]:
        with loopback_backend(int(os.environ["PORT"])) as backend:
            print(f"Managed backend listening on {backend.server_address}", flush=True)
            backend.serve_forever()
    else:
        parser = argparse.ArgumentParser(description=__doc__)
        parser.add_argument("--system-trust", action="store_true", help="Install and remove the test CA in the system trust store")
        main(parser.parse_args().system_trust)

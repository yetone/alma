# Invoked with wsl.exe -d <distribution> --exec python3 -c ... <port>.
# The packaged launcher owns Linux updates. Only bootstrap a missing install.
import fcntl
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import select
import subprocess
import sys
import tempfile
import time
import urllib.request

os.umask(0o077)
root = Path.home() / ".local/share/alma-wsl"
root.mkdir(parents=True, exist_ok=True)
os.chdir(root)
lock = open("host.lock", "a")
try:
    fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
except BlockingIOError:
    sys.exit("Another Alma window is already running this WSL host")

launcher = root / "server/bin/alma-server"
if not launcher.is_file():
    arch = {"x86_64": "x64", "aarch64": "arm64"}[platform.machine()]
    with urllib.request.urlopen("https://api.github.com/repos/yetone/alma-releases/releases/latest", timeout=30) as r:
        release = json.load(r)
    version = release["tag_name"].removeprefix("v")
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        sys.exit("Invalid Alma release")
    name = f"alma-server-{version}-linux-{arch}"
    asset = next(a for a in release["assets"] if a["name"] == name + ".tar.gz")
    with tempfile.TemporaryDirectory(dir=root) as tmp:
        archive = Path(tmp) / "server.tar.gz"
        digest = hashlib.sha256()
        with urllib.request.urlopen(asset["browser_download_url"], timeout=90) as r, archive.open("wb") as f:
            while chunk := r.read(1024 * 1024):
                digest.update(chunk)
                f.write(chunk)
        if "sha256:" + digest.hexdigest() != asset["digest"]:
            sys.exit("Alma Linux package checksum mismatch")
        subprocess.run(["tar", "-xzf", archive, "-C", tmp], check=True)
        (Path(tmp) / name).rename(root / "server")

port = int(sys.argv[1])
data = root / "data"
os.environ["PATH"] = str(Path.home() / ".local/bin") + ":" + os.environ["PATH"]
os.environ["ALMA_TOOL_APPROVAL"] = "ask"
with open("server.log", "ab") as log:
    child = subprocess.Popen([launcher, "serve", "--daemon", "--port", str(port), "--data-dir", data],
                             stdin=subprocess.DEVNULL, stdout=log, stderr=log)
try:
    # Confirm that the Windows side connects to this guest's server.
    for _ in range(120):
        if child.poll() is not None:
            sys.exit("Alma exited during startup. See ~/.local/share/alma-wsl/server.log")
        try:
            with urllib.request.urlopen(f"http://127.0.0.1:{port}/api/health", timeout=1) as r:
                health = json.load(r)
            if health.get("dataDir") == str(data) and health.get("deviceId"):
                print(health["deviceId"], flush=True)
                break
        except OSError:
            pass
        time.sleep(0.25)
    else:
        sys.exit("WSL Alma did not start. See ~/.local/share/alma-wsl/server.log")
    # The desktop holds stdin open. Even a desktop crash releases the guest.
    while child.poll() is None and not select.select([sys.stdin], [], [], 2)[0]:
        pass
finally:
    if child.poll() is None:
        child.terminate()
        child.wait(timeout=15)

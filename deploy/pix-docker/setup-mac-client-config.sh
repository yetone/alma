#!/usr/bin/env bash
set -euo pipefail

python3 - <<'PY'
import json, os, re, socket, stat

server_toml = os.path.expanduser(os.environ.get("ALMA_SERVER_EASYTIER_TOML", "~/.config/alma-docker/easytier.toml"))
auth_file = os.path.expanduser(os.environ.get("ALMA_SERVER_AUTH_FILE", "~/.config/alma-docker/auth"))
out_path = os.path.expanduser(os.environ.get("ALMA_EASYTIER_CLIENT_CONFIG", "~/.config/alma-easytier/client.json"))
target_addr = os.environ.get("ALMA_EASYTIER_TARGET_ADDR", "10.126.0.10:23020")

with open(server_toml, "r", encoding="utf-8") as f:
    raw = f.read()

net_name_m = re.search(r'network_name\s*=\s*"([^"]+)"', raw)
net_secret_m = re.search(r'network_secret\s*=\s*"([^"]+)"', raw)
raw_peers = re.findall(r'uri\s*=\s*"([^"]+)"', raw)
mapped_m = re.search(r'(?ms)^mapped_listeners\s*=\s*\[(.*?)\]', raw)
mapped_tcp = re.findall(r'"(tcp://[^"]+)"', mapped_m.group(1)) if mapped_m else []
peers = []
for peer in mapped_tcp + raw_peers:
    if peer not in peers:
        peers.append(peer)
if not net_name_m or not net_secret_m or not peers:
    raise SystemExit("Failed to extract network_name, network_secret, or peer URIs from " + server_toml)

auth = {}
with open(auth_file, "r", encoding="utf-8") as f:
    for line in f:
        line = line.strip()
        if "=" in line:
            k, v = line.split("=", 1)
            auth[k.strip()] = v.strip().strip('"').strip("'")
if "username" not in auth or "password" not in auth:
    raise SystemExit("Missing username/password in " + auth_file)

raw_host = socket.gethostname().split(".")[0]
safe_host = re.sub(r'[^a-zA-Z0-9-]+', '-', raw_host).strip('-').lower()[:48] or "mac"

cfg = {
    "enabled": True,
    "hostname": os.environ.get("ALMA_EASYTIER_HOSTNAME", f"{safe_host}-pix"),
    "networkName": net_name_m.group(1),
    "networkSecret": net_secret_m.group(1),
    "peers": peers,
    "targetAddr": target_addr,
    "authUsername": auth["username"],
    "authPassword": auth["password"],
    "listeners": [],
}

out_dir = os.path.dirname(out_path)
os.makedirs(out_dir, mode=0o700, exist_ok=True)
tmp_path = out_path + ".tmp"
with open(tmp_path, "w", encoding="utf-8") as f:
    json.dump(cfg, f, indent=2)
    f.write("\n")
os.chmod(tmp_path, 0o600)
os.replace(tmp_path, out_path)

print(json.dumps({
    "written": out_path,
    "mode": oct(stat.S_IMODE(os.stat(out_path).st_mode)),
    "hostname": cfg["hostname"],
    "networkName": cfg["networkName"],
    "networkSecret": "<REDACTED>",
    "peers": cfg["peers"],
    "targetAddr": cfg["targetAddr"],
    "authUsername": cfg["authUsername"],
    "authPassword": "<REDACTED>",
    "listeners": cfg["listeners"],
}, indent=2))
PY

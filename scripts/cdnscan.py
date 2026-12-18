#!/usr/bin/env python3
"""cdnscan: find which CDN IPs work for a VLESS key from your own network.

It puts every IP in the place of the key's address (SNI, Host, path and the
rest stay as they are), connects through Xray and checks that the internet
opens. Run it where your users are, with the VPN turned off.

    python3 cdnscan.py "vless://..." 148.251.42.0/24 78.46.69.199 ...
    python3 cdnscan.py "vless://..." -f ips.txt

IPs may be single addresses, CIDR ranges (148.251.42.0/24) or a file with one
per line. Xray is downloaded next to the script on the first run (that run
needs internet access to GitHub, e.g. with the VPN on).

Works on Linux, Windows, macOS and Android (Termux). Needs Python 3.8+ and
curl.
"""

import argparse
import concurrent.futures
import ipaddress
import json
import os
import platform
import shutil
import socket
import subprocess
import sys
import tempfile
import time
import urllib.parse
import urllib.request
import zipfile

HERE = os.path.dirname(os.path.abspath(__file__))
XRAY_DIR = os.path.join(HERE, "xray-bin")
TEST_URL = "https://www.gstatic.com/generate_204"


def xray_asset():
    sysname = platform.system().lower()
    machine = platform.machine().lower()
    arm64 = machine in ("aarch64", "arm64")
    if "ANDROID_ROOT" in os.environ or "com.termux" in HERE:
        return "Xray-android-arm64-v8a.zip" if arm64 else "Xray-android-amd64.zip"
    if sysname == "windows":
        return "Xray-windows-arm64-v8a.zip" if arm64 else "Xray-windows-64.zip"
    if sysname == "darwin":
        return "Xray-macos-arm64-v8a.zip" if arm64 else "Xray-macos-64.zip"
    if arm64:
        return "Xray-linux-arm64-v8a.zip"
    if machine.startswith("arm"):
        return "Xray-linux-arm32-v7a.zip"
    return "Xray-linux-64.zip"


def find_xray(given):
    if given:
        return os.path.abspath(given)
    name = "xray.exe" if platform.system() == "Windows" else "xray"
    local = os.path.join(XRAY_DIR, name)
    if os.path.exists(local):
        return local
    on_path = shutil.which("xray")
    if on_path:
        return on_path
    url = "https://github.com/XTLS/Xray-core/releases/latest/download/" + xray_asset()
    print("Скачиваю Xray:", url)
    os.makedirs(XRAY_DIR, exist_ok=True)
    archive = os.path.join(XRAY_DIR, "xray.zip")
    try:
        urllib.request.urlretrieve(url, archive)
    except Exception as e:
        sys.exit(f"Не удалось скачать Xray ({e}). Включите VPN и запустите ещё раз, "
                 "после скачивания VPN выключите.")
    with zipfile.ZipFile(archive) as z:
        z.extractall(XRAY_DIR)
    os.remove(archive)
    os.chmod(local, 0o755)
    return local


def parse_key(key):
    u = urllib.parse.urlsplit(key.strip())
    if u.scheme != "vless":
        sys.exit("Нужен ключ vless://")
    q = {k: v[0] for k, v in urllib.parse.parse_qs(u.query, keep_blank_values=True).items()}
    return {
        "uuid": urllib.parse.unquote(u.username or ""),
        "port": u.port or 443,
        "q": q,
    }


def stream_settings(q, legacy_fragment):
    net = q.get("type", "tcp")
    sec = q.get("security", "none")
    host = q.get("host", "")
    path = q.get("path", "/")
    st = {"network": net, "security": sec}
    if net == "ws":
        ws = {"path": path}
        if host:
            ws["host"] = host
        st["wsSettings"] = ws
    elif net == "xhttp":
        x = {"path": path, "mode": q.get("mode", "auto")}
        if host:
            x["host"] = host
        if q.get("extra"):
            try:
                x["extra"] = json.loads(q["extra"])
            except ValueError:
                pass
        st["xhttpSettings"] = x
    elif net == "httpupgrade":
        st["httpupgradeSettings"] = {"path": path, "host": host}
    elif net == "grpc":
        st["grpcSettings"] = {"serviceName": q.get("serviceName", "")}
    elif net == "tcp" and q.get("headerType") == "http":
        st["tcpSettings"] = {"header": {"type": "http", "request": {
            "path": [path], "headers": {"Host": [h for h in host.split(",") if h]}}}}
    alpn = [a.strip() for a in q.get("alpn", "").split(",") if a.strip()]
    if sec == "tls":
        tls = {"serverName": q.get("sni", host), "fingerprint": q.get("fp", "chrome")}
        if alpn:
            tls["alpn"] = alpn
        if q.get("allowInsecure") in ("1", "true") or q.get("insecure") in ("1", "true"):
            tls["allowInsecure"] = True
        st["tlsSettings"] = tls
    elif sec == "reality":
        st["realitySettings"] = {
            "serverName": q.get("sni", ""), "fingerprint": q.get("fp", "chrome"),
            "publicKey": q.get("pbk", ""), "shortId": q.get("sid", ""), "spiderX": q.get("spx", ""),
        }
    if not legacy_fragment and q.get("fm"):
        try:
            st["finalmask"] = json.loads(q["fm"])
        except ValueError:
            pass
    elif legacy_fragment and fragment_of(q):
        st["sockopt"] = {"dialerProxy": "fragment"}
    return st


def fragment_of(q):
    """fragment=length,interval,packets (the share-link order)."""
    parts = [p.strip() for p in q.get("fragment", "").split(",")]
    if len(parts) >= 3 and parts[2] and parts[2] != "null":
        return {"packets": parts[2], "length": parts[0], "interval": parts[1]}
    if q.get("fm"):
        try:
            for m in json.loads(q["fm"]).get("tcp", []):
                if m.get("type") == "fragment":
                    s = m.get("settings", {})
                    return {"packets": s.get("packets", "tlshello"), "length": s.get("length", "3-3"),
                            "interval": s.get("delay", "0-1")}
        except (ValueError, AttributeError):
            pass
    return None


def build_config(key, ips, base_port, legacy_fragment):
    q = key["q"]
    inbounds, outbounds, rules = [], [], []
    for i, ip in enumerate(ips):
        user = {"id": key["uuid"], "encryption": q.get("encryption", "none") or "none"}
        if q.get("flow"):
            user["flow"] = q["flow"]
        inbounds.append({"tag": f"in{i}", "listen": "127.0.0.1", "port": base_port + i,
                         "protocol": "socks", "settings": {"udp": False}})
        outbounds.append({"tag": f"out{i}", "protocol": "vless",
                          "settings": {"vnext": [{"address": ip, "port": key["port"], "users": [user]}]},
                          "streamSettings": stream_settings(q, legacy_fragment)})
        rules.append({"type": "field", "inboundTag": [f"in{i}"], "outboundTag": f"out{i}"})
    frag = fragment_of(q)
    if legacy_fragment and frag:
        outbounds.append({"tag": "fragment", "protocol": "freedom", "settings": {"fragment": frag}})
    return {"log": {"loglevel": "none"}, "inbounds": inbounds, "outbounds": outbounds,
            "routing": {"rules": rules}}


def expand(targets, files, per_range):
    out = []
    for f in files or []:
        with open(f, encoding="utf-8") as fh:
            targets += [l.strip() for l in fh if l.strip() and not l.startswith("#")]
    for t in targets:
        for tok in t.replace(",", " ").split():
            try:
                net = ipaddress.ip_network(tok, strict=False)
            except ValueError:
                print("Пропускаю непонятное:", tok)
                continue
            hosts = list(net.hosts()) or [net.network_address]
            if per_range and len(hosts) > per_range:
                step = len(hosts) / per_range
                hosts = [hosts[int(k * step)] for k in range(per_range)]
            out += [str(h) for h in hosts]
    seen, uniq = set(), []
    for ip in out:
        if ip not in seen:
            seen.add(ip)
            uniq.append(ip)
    return uniq


def free_port_block(n):
    for base in range(20000, 60000, 500):
        ok = True
        for p in (base, base + n - 1):
            with socket.socket() as s:
                try:
                    s.bind(("127.0.0.1", p))
                except OSError:
                    ok = False
                    break
        if ok:
            return base
    sys.exit("Нет свободных портов")


def check(port, url, timeout):
    curl = shutil.which("curl.exe") or shutil.which("curl") or "curl"
    try:
        r = subprocess.run([curl, "-s", "-o", os.devnull, "-w", "%{http_code} %{time_total}",
                            "-m", str(timeout), "--noproxy", "", "--socks5-hostname", f"127.0.0.1:{port}", url],
                           capture_output=True, text=True, timeout=timeout + 5)
        code, t = r.stdout.split()
        if code not in ("000", ""):
            return int(code), float(t)
    except Exception:
        pass
    return None


def run_batch(xray, key, ips, args, legacy):
    base = free_port_block(len(ips))
    cfg = build_config(key, ips, base, legacy)
    fd, path = tempfile.mkstemp(suffix=".json")
    with os.fdopen(fd, "w") as f:
        json.dump(cfg, f)
    proc = subprocess.Popen([xray, "run", "-c", path], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    time.sleep(1.5)
    if proc.poll() is not None:
        out = proc.stdout.read()
        os.remove(path)
        return None, out
    results = {}
    try:
        with concurrent.futures.ThreadPoolExecutor(args.workers) as ex:
            futs = {ex.submit(check, base + i, args.url, args.timeout): ip for i, ip in enumerate(ips)}
            for fut in concurrent.futures.as_completed(futs):
                ip = futs[fut]
                res = fut.result()
                results[ip] = res
                mark = f"OK  {res[0]}  {res[1] * 1000:.0f} ms" if res else "--"
                print(f"  {ip:<16} {mark}", flush=True)
    finally:
        proc.terminate()
        try:
            proc.wait(5)
        except subprocess.TimeoutExpired:
            proc.kill()
        os.remove(path)
    return results, ""


def main():
    ap = argparse.ArgumentParser(description="Проверка IP CDN для vless-ключа")
    ap.add_argument("key", help='ключ vless://... (в кавычках)')
    ap.add_argument("ips", nargs="*", help="IP или подсети, например 148.251.42.0/24")
    ap.add_argument("-f", "--file", action="append", help="файл со списком IP/подсетей")
    ap.add_argument("-n", "--per-range", type=int, default=0,
                    help="проверять не больше N адресов из каждой подсети (по умолчанию все)")
    ap.add_argument("-w", "--workers", type=int, default=16, help="одновременных проверок (16)")
    ap.add_argument("-t", "--timeout", type=int, default=10, help="секунд на проверку (10)")
    ap.add_argument("-u", "--url", default=TEST_URL, help="что открывать через ключ")
    ap.add_argument("--xray", help="путь к xray, если он уже есть")
    args = ap.parse_args()

    key = parse_key(args.key)
    ips = expand(list(args.ips), args.file, args.per_range)
    if not ips:
        sys.exit("Не указано ни одного IP")
    xray = find_xray(args.xray)
    print(f"Проверяю {len(ips)} IP, ключ: {key['q'].get('type', 'tcp')} / {key['q'].get('security', 'none')}, "
          f"SNI {key['q'].get('sni', '-')}, Host {key['q'].get('host', '-')}\n")

    good = {}
    legacy = False
    batch = 64
    for start in range(0, len(ips), batch):
        chunk = ips[start:start + batch]
        res, err = run_batch(xray, key, chunk, args, legacy)
        if res is None and not legacy:
            # an older Xray without finalmask: use the fragment outbound instead
            legacy = True
            res, err = run_batch(xray, key, chunk, args, legacy)
        if res is None:
            sys.exit("Xray не запустился:\n" + err)
        good.update({ip: r for ip, r in res.items() if r})

    print()
    if not good:
        print("Ни один IP не заработал.")
        return
    ranked = sorted(good.items(), key=lambda kv: kv[1][1])
    print(f"Рабочие IP ({len(ranked)}), от быстрого к медленному:")
    for ip, (code, t) in ranked:
        print(f"  {ip:<16} {t * 1000:.0f} ms")
    out = os.path.join(HERE, "working_ips.txt")
    with open(out, "w") as f:
        f.write("\n".join(ip for ip, _ in ranked) + "\n")
    print("\nСписок сохранён:", out)


if __name__ == "__main__":
    main()

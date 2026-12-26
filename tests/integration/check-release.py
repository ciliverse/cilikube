"""Exercise a native release executable, SPA and simulated fleet on loopback."""
import argparse
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
from tempfile import TemporaryDirectory
import time
from urllib.request import build_opener, ProxyHandler, Request

ROOT = Path(__file__).resolve().parents[2]


def check(bundle, revision, arch, desktop):
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        address = "127.0.0.1:" + str(listener.getsockname()[1])
    http = build_opener(ProxyHandler({}))

    def get(path, token="", body=None):
        request = Request("http://" + address + path)
        if body is not None:
            request.add_header("Content-Type", "application/json")
            request.data = json.dumps(body).encode()
        if token:
            request.add_header("Authorization", "Bearer " + token)
        with http.open(request, timeout=8) as response:
            return response.read()

    def api(path, *args):
        return json.loads(get("/api/v1/" + path, *args))["data"]

    with TemporaryDirectory() as tmp:
        work = Path(tmp)
        bundle = shutil.copytree(bundle, work / "extracted")
        # Never use the runner's config, database, provider credentials or kubeconfig.
        env = {k: os.environ[k] for k in ("PATH", "SYSTEMROOT", "TEMP", "TMP") if k in os.environ}
        env.update(HOME=tmp, USERPROFILE=tmp, KUBECONFIG=str(work / "unused"),
                   JWT_SECRET=secrets.token_hex(32), ENCRYPTION_KEY=secrets.token_hex(16),
                   CILIKUBE_ADDR=address, CILIKUBE_SHOWCASE="1")
        if desktop:
            (bundle / "data").mkdir(exist_ok=True)
            env.update(CILIKUBE_DESKTOP="1", CILIKUBE_WEB_ROOT=str(bundle / "web"),
                       CILIKUBE_CASBIN_MODEL=str(bundle / "pkg/auth/model.conf"))
        config = (ROOT / "deployments/linux/config.yaml") if desktop else bundle / "configs/config.yaml"
        exe = bundle / "bin" / ("cilikube.exe" if os.name == "nt" else "cilikube")
        process = subprocess.Popen([str(exe), "--config", str(config)], cwd=bundle, env=env,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        try:
            for _ in range(300):
                if process.poll() is not None:
                    raise RuntimeError("Release executable exited before readiness")
                try:
                    get("/ready")
                    break
                except OSError:
                    time.sleep(0.2)
            else:
                raise RuntimeError("Release readiness timeout")
            meta = api("system/version")
            assert meta["version"] == (ROOT / "VERSION").read_text().strip()
            assert meta["git_commit"] == revision and meta["arch"] == arch
            assert meta["build_time"] != "unknown" and meta == json.loads(get("/version"))["data"]
            assert b'id="root"' in get("/overview")
            info = api("showcase/info")
            assert info["showcase"] is True
            account = next(a for a in info["accounts"] if a["username"] == "admin")
            token = api("auth/login", "", {k: account[k] for k in ("username", "password")})["token"]
            clusters = api("clusters", token)
            if isinstance(clusters, dict):
                clusters = clusters.get("items") or clusters["clusters"]
            assert {item["id"] for item in clusters} == {"showcase-demo", "showcase-prod", "showcase-staging"}
            for item in clusters:
                report = api("monitoring/capabilities?clusterId=" + item["id"], token)
                states = {c["key"]: c["state"] for c in report["checks"]}
                assert len(states) == 6 and states["metrics"] == "demo" and states["prometheus"] == "demo"
            get("/live")
            print("Verified", meta["version"], meta["platform"], arch, "SQLite, SPA and all three Showcase clusters")
        finally:
            if process.poll() is None:
                process.terminate()
                try:
                    process.wait(timeout=12)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("bundle", type=Path, help="Disposable extracted package or staged desktop resources")
    parser.add_argument("revision")
    parser.add_argument("arch")
    parser.add_argument("--desktop", action="store_true")
    args = parser.parse_args()
    check(args.bundle.resolve(), args.revision, args.arch, args.desktop)

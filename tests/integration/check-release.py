"""Exercise a native release executable, SPA and simulated fleet on loopback."""
import argparse
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import subprocess
from tempfile import TemporaryDirectory
from threading import Thread
import time
from urllib.error import HTTPError
from urllib.request import build_opener, ProxyHandler, Request

ROOT = Path(__file__).resolve().parents[2]


def check_ai(api, get, token):
    """Exercise the packaged assistant against a loopback-only Chat Completions server."""
    key = secrets.token_hex(24)
    requests = []

    class Provider(BaseHTTPRequestHandler):
        def do_POST(self):
            if self.path != "/v1/chat/completions" or self.headers.get("Authorization") != "Bearer " + key:
                self.send_error(400)
                return
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            requests.append(body)
            if len(requests) == 1:
                msg = {"role": "assistant", "content": None, "tool_calls": [{
                    "type": "function", "id": "overview",
                    "function": {"name": "get_cluster_overview", "arguments": "{}"},
                }]}
            else:
                msg = {"role": "assistant", "content": "Checked the simulated cluster."}
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.end_headers()
            self.wfile.write(json.dumps({"choices": [{"message": msg}]}).encode())

    with HTTPServer(("127.0.0.1", 0), Provider) as provider:
        base = f"http://127.0.0.1:{provider.server_port}/v1"
        thread = Thread(target=provider.serve_forever, daemon=True)
        thread.start()
        try:
            def update(**changes):
                saved = api("settings/ai", token, changes, "PUT")
                assert "api_key" not in saved and key not in json.dumps(saved)
                return saved

            original = api("ai/status", token)
            assert original["provider"] == "mock"
            try:
                update(enabled=not original["enabled"], provider="invalid")
            except HTTPError as error:
                assert error.code == 400
            else:
                raise AssertionError("Invalid provider accepted")
            assert api("ai/status", token) == original

            # Old consoles sent the previous provider's model when switching.
            saved = update(enabled=True, provider="openai", model="mock", base_url=base, api_key=key)
            assert saved["ready"] and saved["api_key_set"]
            assert saved["model"] == saved["default_openai_model"] == "gpt-6-luna"
            assert update(model="gpt-4o-mini")["model"] == "gpt-4o-mini"
            assert update(api_key="")["model"] == "gpt-4o-mini"
            assert update(model="  ")["model"] == api("ai/status", token)["model"] == "gpt-6-luna"
            assert update(provider="mock")["model"] == "mock"
            assert update(provider="openai")["model"] == "gpt-6-luna"
            response = get("/api/v1/ai/chat?clusterId=showcase-demo", token,
                           {"messages": [{"role": "user", "content": "Check the cluster"}]})
        finally:
            provider.shutdown()
            thread.join()
    assert len(requests) == 2 and b"event: error" not in response
    assert b"Checked the simulated cluster." in response and b"event: done" in response
    for body in requests:
        assert body["model"] == "gpt-6-luna" and "temperature" not in body
        assert body["tools"] and body["reasoning_effort"] == "none"
    assert requests[1]["messages"][-1]["tool_call_id"] == "overview"
    print("Verified AI model fallback and tool round trip on loopback")


def check(bundle, revision, arch, desktop):
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        address = "127.0.0.1:" + str(listener.getsockname()[1])
    http = build_opener(ProxyHandler({}))

    def get(path, token="", body=None, method=None):
        request = Request("http://" + address + path, method=method)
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
        # PUT /settings/ai persists changes. Always use a disposable config, including on desktop.
        source = (ROOT / "deployments/linux/config.yaml") if desktop else bundle / "configs/config.yaml"
        config = shutil.copyfile(source, work / "test.yaml")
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
            check_ai(api, get, token)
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

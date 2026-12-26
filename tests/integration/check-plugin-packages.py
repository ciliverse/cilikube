"""Exercise a built Linux desktop sidecar and a local backend image in isolation."""
import argparse
import hashlib
import json
import os
import re
from pathlib import Path
import secrets
import socket
import subprocess
from tempfile import TemporaryDirectory
import time
import urllib.request

REPO = Path(__file__).resolve().parents[2]
IDS = ["hello", "runbook"]


def verify(request):
    first = "12345678"
    changed = "Lab1!" + secrets.token_hex(20)
    login = lambda password: request("auth/login", body={"username": "admin", "password": password})["token"]
    request("auth/change-password", login(first), {"old_password": first, "new_password": changed})
    token = login(changed)
    catalog = request("admin/plugins", token)
    assert catalog["persistent"] and [p["id"] for p in catalog["items"]] == IDS
    packages = {}
    for entry in catalog["items"]:
        assert entry["active"] and not entry["legacy"] and not entry["problem"]
        plugin = entry["id"]
        base = REPO / "plugins" / plugin
        manifest = (base / "plugin.json").read_bytes()
        html = (base / entry["entry"]).read_bytes()
        digest = hashlib.sha256(manifest + b"\0" + html).hexdigest()
        assert entry["digest"] == digest
        assert request("plugins/" + plugin + "/entry?digest=" + digest, token)["html"].encode() == html
        packages[plugin] = digest
    return packages


def desktop(resources, root, env):
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    url = f"http://127.0.0.1:{port}"
    config = root / "config.yaml"
    config.write_text(json.dumps({
        "server": {"host": "127.0.0.1", "port": str(port), "mode": "release"},
        "kubernetes": {"kubeconfig": str(root / "unused")},
        "database": {"enabled": True, "type": "sqlite", "database": str(root / "desktop.db")},
        "storage": {"type": "database"}, "jwt": {"expire_duration": "1h", "issuer": "cilikube"}
    }))
    env = dict(env, CILIKUBE_DESKTOP="1", CILIKUBE_ADDR=f"127.0.0.1:{port}",
               CILIKUBE_WEB_ROOT=str(resources / "web"), CILIKUBE_CASBIN_MODEL=str(resources / "pkg/auth/model.conf"))
    proc = subprocess.Popen([resources / "bin/cilikube", "-config", config], env=env, cwd=resources,
                            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    http = urllib.request.build_opener(urllib.request.ProxyHandler({}))

    def request(path, token="", body=None):
        headers = {"Content-Type": "application/json"}
        if token:
            headers["Authorization"] = "Bearer " + token
        payload = json.dumps(body).encode() if body is not None else None
        req = urllib.request.Request(url + "/api/v1/" + path, payload, headers)
        with http.open(req, timeout=7) as response:
            return json.load(response).get("data")

    try:
        for _ in range(150):
            if proc.poll() is not None:
                raise RuntimeError("desktop sidecar stopped")
            try:
                with http.open(url + "/ready", timeout=1):
                    break
            except OSError:
                time.sleep(0.1)
        else:
            raise RuntimeError("desktop readiness timeout")
        with http.open(url + "/plugins/hello", timeout=5) as response:
            assert b'id="root"' in response.read()
        return verify(request)
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(8)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


def container(image, env, web_image=None):
    cid = subprocess.check_output([
        "docker", "run", "--pull=never", "--network", "none", "--rm", "-d",
        "-e", "JWT_SECRET", "-e", "ENCRYPTION_KEY", image,
    ], env={**os.environ, "JWT_SECRET": env["JWT_SECRET"], "ENCRYPTION_KEY": env["ENCRYPTION_KEY"]}).decode().strip()

    frontend = None
    port = "8080"

    def execute(*cmd, data=None):
        return subprocess.check_output(["docker", "exec", "-i", cid, *cmd], input=data,
                                       timeout=10, stderr=subprocess.DEVNULL)

    def request(path, token="", body=None):
        # Supply the disposable session and password only over the private stdin stream.
        script = '''port="$1"
read -r token
read -r body
set -- --header="Content-Type: application/json"
if [ -n "$token" ]; then set -- "$@" --header="Authorization: Bearer $token"; fi
if [ -n "$body" ]; then set -- "$@" --post-data="$body"; fi
exec wget -qO- "$@" "http://127.0.0.1:$port/api/v1/$0"'''
        raw = token + "\n" + (json.dumps(body) if body is not None else "") + "\n"
        return json.loads(execute("sh", "-c", script, path, port, data=raw.encode())).get("data")

    try:
        execute("sh", "-c", 'test "$(id -u)" != 0 && test ! -w /app/plugins')
        for _ in range(120):
            try:
                execute("wget", "-qO-", "http://127.0.0.1:8080/ready")
                break
            except subprocess.CalledProcessError:
                time.sleep(0.15)
        else:
            raise RuntimeError("isolated container readiness timeout")
        if web_image:
            # Share only the backend's isolated network namespace. Neither
            # container has an external interface or a published host port.
            frontend = subprocess.check_output([
                "docker", "run", "--pull=never", "--network", "container:" + cid, "--rm", "-d",
                "-e", "CILIKUBE_BACKEND=127.0.0.1:8080", web_image,
            ]).decode().strip()
            base = "http://127.0.0.1"
            for _ in range(100):
                try:
                    if execute("wget", "-qO-", base + "/health").strip() == b"ok":
                        break
                except subprocess.CalledProcessError:
                    pass
                time.sleep(0.1)
            else:
                raise RuntimeError("isolated frontend readiness timeout")
            direct = request("system/version")
            port = "80"
            assert request("system/version") == direct
            for route in ("/projects", "/volume-recovery", "/provision/rollouts", "/plugins/hello"):
                html = execute("wget", "-qO-", base + route)
                assert b'id="root"' in html
            asset = re.search(rb'src="(/assets/[-a-zA-Z0-9_.]+\.js)"', html)
            assert asset and execute("wget", "-qO-", base + asset[1].decode())
        return verify(request)
    finally:
        if frontend:
            subprocess.run(["docker", "stop", "-t", "5", frontend], check=False, stdout=subprocess.DEVNULL)
        subprocess.run(["docker", "stop", "-t", "5", cid], check=True, stdout=subprocess.DEVNULL)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("resources", type=Path, help="linux-unpacked/resources from the desktop build")
    parser.add_argument("image", help="local backend image tag")
    parser.add_argument("--web-image", help="also check the packaged Nginx frontend and API proxy")
    args = parser.parse_args()
    with TemporaryDirectory() as directory:
        settings = dict(PATH=os.environ["PATH"], HOME=directory, KUBECONFIG=directory + "/unused",
                        JWT_SECRET=secrets.token_hex(32), ENCRYPTION_KEY=secrets.token_hex(16))
        sidecar = desktop(args.resources.resolve(), Path(directory), settings)
        runtime = container(args.image, settings)
        if runtime != sidecar:
            raise RuntimeError("desktop and container plugin packages differ")
        print("Verified desktop and container", ", ".join(IDS))
        if args.web_image:
            proxied = container(args.image, settings, args.web_image)
            if proxied != runtime:
                raise RuntimeError("proxied plugin packages differ")
            print("Verified isolated frontend, SPA routing, assets, sign-in and plugin responses through Nginx")

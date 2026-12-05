#!/usr/bin/env python3
"""Build the SDK example and verify all REST examples against an actual server."""

import base64
import hashlib
import json
import os
from pathlib import Path
import secrets
import select
import subprocess
import sys
import tempfile
import urllib.request


ROOT = Path(__file__).resolve().parents[1]


def run(args, env=None):
    return subprocess.run(args, cwd=ROOT, env=env, check=True, timeout=90,
                          text=True, stdout=subprocess.PIPE).stdout.strip()


def request(base, token, method, path, body=None):
    data = None if body is None else json.dumps(body).encode()
    headers = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
    req = urllib.request.Request(base + path, data, headers, method=method)
    with urllib.request.urlopen(req, timeout=10) as response:
        return response.status, response.read()


def smoke(sdk):
    with tempfile.TemporaryDirectory(prefix="fastdb-examples-") as work:
        work = Path(work)
        native_build = work / "c-build"
        run(["cmake", "-S", str(ROOT / "examples/c"), "-B", str(native_build),
             "-DCMAKE_PREFIX_PATH=" + sdk])
        run(["cmake", "--build", str(native_build)])
        for linkage in ("static", "shared"):
            result = run([str(native_build / ("fastdb-example-" + linkage))])
            if result != "hello":
                raise RuntimeError("C SDK example returned unexpected data")
            print("PASS C SDK " + linkage, flush=True)
        data = work / "data"
        data.mkdir(mode=0o700)
        secret = secrets.token_bytes(32)
        token = base64.urlsafe_b64encode(secret).rstrip(b"=").decode()
        server = subprocess.Popen(
            ["fastdb-server", "-data-root", str(data), "-listen", "127.0.0.1:0"],
            env={**os.environ, "FASTDB_BOOTSTRAP_ADMIN_KEY_SHA256": hashlib.sha256(secret).hexdigest()},
            stderr=subprocess.PIPE, text=True)
        try:
            if not select.select([server.stderr], [], [], 10)[0]:
                raise RuntimeError("server did not report its address")
            base = "http://" + json.loads(server.stderr.readline())["address"]
            db = "/api/v1/databases/examples"
            status, _ = request(base, token, "POST", "/api/v1/databases",
                                {"name": "examples", "mode": "memory_persistent"})
            if status != 201:
                raise RuntimeError("server did not create the example database")
            status, body = request(base, token, "POST", "/api/v1/auth/keys", {"name": "examples"})
            if status != 201:
                raise RuntimeError("server did not create the example key")
            key = json.loads(body)
            request(base, token, "PUT", db + "/permissions", {"grants": {key["id"]: "write"}})
            env = {**os.environ, "FASTDB_URL": base, "FASTDB_DATABASE": "examples", "FASTDB_TOKEN": key["key"]}
            programs = {
                "Go": ["go", "run", "./examples/go"],
                "Python": [sys.executable, "examples/python/raw_kv.py"],
                "Java": ["java", "examples/java/RawKV.java"],
                "JavaScript": ["node", "examples/js/raw-kv.mjs"],
            }
            for name, program in programs.items():
                output = run(program, env)
                if output != "Verified binary round trip":
                    raise RuntimeError(name + " client did not verify its binary round trip")
                print("PASS REST " + name, flush=True)
            _, body = request(base, token, "POST", db + "/kv/scan", {})
            rows = json.loads(body)["records"]
            if len(rows) != 4 or any(row["value"] != "AP8K" for row in rows):
                raise RuntimeError("example writes are missing or do not match the expected binary data")
        finally:
            server.terminate()
            try:
                if server.wait(timeout=15):
                    raise RuntimeError("example server did not shut down cleanly")
            except subprocess.TimeoutExpired:
                server.kill()
                server.wait()
                raise
            finally:
                server.stderr.close()


if __name__ == "__main__":
    smoke(sys.argv[1])

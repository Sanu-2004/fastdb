"""Run a deterministic mixed workload and restore a physical backup into a fresh registry."""

import argparse
import base64
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
import hashlib
from http.client import HTTPSConnection
import json
import math
import os
from pathlib import Path
import random
import secrets
import shutil
import ssl
import subprocess
import tempfile
import time


URL = "/api/v1/databases"
COLLECTION = "/collections/orders"
LANES, KEYS, DOCS = 4, 512, 64
SEED = 74107
SCHEMA = {"expected_version": "0", "mode": "strict", "schema": {
    "type": "object", "required": ["units", "status", "customer"],
    "properties": {"units": {"type": "integer", "minimum": 0},
                   "status": {"enum": ["open", "closed"]},
                   "customer": {"type": "object", "required": ["region"]}},
}}
QUERY = {"index": "by-status", "filter": {"/status": {"$eq": "open"}},
         "sort": [{"field": "/status", "direction": "asc"}],
         "limit": 8}


def encode(value):
    return base64.urlsafe_b64encode(value).rstrip(b"=").decode()


def encoded_key(lane, slot):
    return encode(f"tenant-{lane}\0item-{slot:04}".encode())


def value_for(lane, slot, step):
    size = (32768 if slot % 20 == 0 else 4096 if slot % 5 == 0 else 256)
    return hashlib.shake_256(f"{SEED}/{lane}/{slot}/{step}".encode()).digest(size)


def document_path(database, name):
    return database + COLLECTION + "/documents/" + encode(name.encode())


def stats(client, database):
    return client.json("GET", database + "/stats")


class RequestError(RuntimeError):
    def __init__(self, method, path, expected, status, body):
        super().__init__(f"{method} {path}: expected {expected}, got {status}: {body[:200]!r}")
        self.status = status
        self.body = body


class Client:
    def __init__(self, port, context, token):
        self.connection = HTTPSConnection("127.0.0.1", port, context=context, timeout=20)
        self.token = token

    def __enter__(self):
        return self

    def __exit__(self, *_error):
        self.connection.close()

    def request(self, method, path, expected=200, payload=None, match=None):
        headers = {"Authorization": "Bearer " + self.token}
        if payload is not None:
            if isinstance(payload, bytes):
                headers["Content-Type"] = "application/octet-stream"
            else:
                headers["Content-Type"] = "application/json"
                payload = json.dumps(payload, separators=(",", ":")).encode()
        if match is not None:
            headers["If-Match"] = match
        self.connection.request(method, path, payload, headers)
        response = self.connection.getresponse()
        data = response.read()
        if response.status != expected:
            raise RequestError(method, path, expected, response.status, data)
        return data, response.headers

    def json(self, method, path, expected=200, payload=None, match=None):
        data, _ = self.request(method, path, expected, payload, match)
        return json.loads(data)


@contextmanager
def serve(binary, root, certificate, key, secret):
    trust = ssl.create_default_context(cafile=str(certificate))
    token = encode(secret)
    with tempfile.TemporaryFile() as log:
        args = [binary, "-data-root", root, "-listen", "127.0.0.1:0",
                "-bootstrap-admin-key-sha256", hashlib.sha256(secret).hexdigest(),
                "-tls-cert-file", certificate, "-tls-key-file", key]
        with subprocess.Popen(args, stdout=log, stderr=log) as server:
            try:
                deadline = time.monotonic() + 10
                while time.monotonic() < deadline and server.poll() is None:
                    # pread leaves the subprocess's shared append offset alone.
                    initial = os.pread(log.fileno(), 8192, 0)
                    if b"\n" in initial:
                        address = json.loads(initial.splitlines()[0])["address"]
                        port = int(address.rsplit(":", 1)[1])
                        with Client(port, trust, token) as admin:
                            admin.request("GET", "/ready")
                            yield server.pid, admin, port, trust
                        break
                    time.sleep(0.02)
                else:
                    raise RuntimeError("server startup failed")
            finally:
                if server.poll() is None:
                    server.terminate()
                try:
                    if server.wait(timeout=20) != 0:
                        raise RuntimeError("server shutdown failed")
                except subprocess.TimeoutExpired:
                    server.kill()
                    server.wait()
                    raise


def seed(client, database):
    raw, documents = {}, {}
    for lane in range(LANES):
        for start in range(0, KEYS, 32):
            operations = []
            for slot in range(start, start + 32):
                key, data = encoded_key(lane, slot), value_for(lane, slot, 0)
                raw[key] = data
                operations.append({"op": "put", "key": key, "value": encode(data)})
            client.request("POST", database + "/kv/batch", payload={"operations": operations})
        for j in range(DOCS):
            name = f"order-{lane}-{j:03}"
            document = {"_id": name, "units": j, "status": "open" if j % 2 else "closed",
                        "customer": {"region": lane, "priority": j % 10}}
            saved = client.json("POST", database + COLLECTION + "/documents", 201, document)
            assert saved["document"] == document
            documents[name] = saved
    return raw, documents


def indexed_query(client, database):
    # Only retry the documented admission response on the fixed read-only query.
    for retries in range(7):
        try:
            result = client.json("POST", database + COLLECTION + "/query", payload=QUERY)
        except RequestError as error:
            if (retries >= 6 or error.status != 413 or
                    json.loads(error.body)["error"]["code"] != "limit_exceeded"):
                raise
            time.sleep(0.002 * 2 ** retries)
        else:
            assert len(result["documents"]) == 8
            assert result["stats"]["index"] == "by-status"
            assert all(entry["document"]["status"] == "open" for entry in result["documents"])
            return retries


def worker(lane, steps, port, trust, token, database, raw, documents):
    rng = random.Random(SEED + lane)
    elapsed, counts = [], Counter()
    query_retries = 0
    with Client(port, trust, token) as client:
        for step in range(1, steps + 1):
            choice = rng.randrange(100)
            slot = rng.randrange(64 if rng.randrange(5) else KEYS)
            key = encoded_key(lane, slot)
            name = f"order-{lane}-{rng.randrange(DOCS):03}"
            doc_path = document_path(database, name)
            kv_path = database + "/kv/" + key
            start = time.perf_counter_ns()
            if choice < 55:
                actual, _ = client.request("GET", kv_path)
                assert actual == raw[key]
                label = "raw_get"
            elif choice < 70:
                value = value_for(lane, slot, step)
                client.request("PUT", kv_path, 204, value)
                raw[key] = value
                label = "raw_put"
            elif choice < 80:
                assert client.json("GET", doc_path) == documents[name]
                label = "document_get"
            elif choice < 90:
                current, headers = client.request("GET", doc_path)
                assert json.loads(current) == documents[name]
                update = {"update": {"$inc": {"/units": 1}}}
                changed = client.json("PATCH", doc_path, payload=update, match=headers["ETag"])
                document = documents[name]["document"].copy()
                document["units"] += 1
                assert changed["document"] == document
                assert int(changed["revision"]) > int(documents[name]["revision"])
                documents[name] = changed
                label = "guarded_patch"
            elif choice < 95:
                adjacent = (slot + 1) % KEYS
                pairs = [(key, value_for(lane, slot, step)),
                         (encoded_key(lane, adjacent), value_for(lane, adjacent, step))]
                client.request("POST", database + "/kv/batch", payload={"operations": [
                    {"op": "put", "key": k, "value": encode(v)} for k, v in pairs
                ]})
                raw.update(pairs)
                label = "raw_two_key_batch"
            else:
                query_retries += indexed_query(client, database)
                label = "indexed_query"
            elapsed.append(time.perf_counter_ns() - start)
            counts[label] += 1
    return elapsed, counts, query_retries


def copied_backup(source, destination):
    shutil.copytree(source, destination)
    index = json.loads((source / "BACKUP.json").read_text())
    for entry in index["files"]:
        path = destination / entry["name"]
        assert path.stat().st_size == entry["size"]
        with path.open("rb") as contents:
            assert hashlib.file_digest(contents, "sha256").hexdigest() == entry["sha256"]
    return index


def check_restored(client, database, raw, documents, revision, expiry):
    assert stats(client, database)["revision"] == revision
    digest = hashlib.sha256()
    for key, value in sorted(raw.items()):
        actual, _ = client.request("GET", database + "/kv/" + key)
        assert actual == value, key
        digest.update(json.dumps([key, encode(value)], separators=(",", ":")).encode() + b"\n")
    for name, document in sorted(documents.items()):
        actual = client.json("GET", document_path(database, name))
        assert actual == document, name
        digest.update(json.dumps(actual["document"], sort_keys=True).encode() + b"\n")
    client.request("GET", database + "/kv/" + encode(b"deleted"), 404)
    client.request("GET", database + "/kv/" + encode(b"after-backup"), 404)
    value, headers = client.request("GET", database + "/kv/" + encode(b"ttl"))
    assert value == b"live" and headers["FastDB-Expires-At-Ms"] == expiry
    client.request("POST", database + COLLECTION + "/documents", 422, {"_id": "invalid"})
    plan = client.json("POST", database + COLLECTION + "/query/explain", payload=QUERY)
    assert plan["index"] == "by-status"
    return digest.hexdigest()


def drill(binary, work, certificate, key, secret, mode, steps):
    source, vault, damaged, recovered = (work / name for name in ("source", "vault", "damaged", "recovered"))
    for root in (source, damaged, recovered):
        root.mkdir(mode=0o700, parents=True)
    db, restore_db = URL + "/orders", URL + "/restored"
    publish = "/flush" if mode == "lsm" else "/checkpoints"
    with serve(binary, source, certificate, key, secret) as (pid, admin, port, trust):
        registration = admin.json("POST", URL, 201, {"name": "orders", "mode": mode,
                                   "settings": {"durability": "sync"}})
        admin.request("POST", db + "/collections", 201, {"name": "orders"})
        admin.request("PUT", db + COLLECTION + "/schema", payload=SCHEMA)
        raw, docs = seed(admin, db)
        admin.request("POST", db + COLLECTION + "/indexes", 201, {
            "name": "by-status", "fields": [{"field": "/status", "direction": "asc"}],
        })
        assert admin.json("POST", db + COLLECTION + "/query/explain", payload=QUERY)["index"] == "by-status"
        service = admin.json("POST", "/api/v1/auth/keys", 201, {"name": "orders-worker"})
        admin.request("PUT", db + "/permissions", payload={"grants": {service["id"]: "write"}})
        admin.request("POST", db + publish, 204)

        started = time.perf_counter()
        with ThreadPoolExecutor(max_workers=LANES) as pool:
            # A lane owns an entire tenant's keys and documents for the local oracle.
            runs = list(pool.map(
                lambda lane: worker(lane, steps, port, trust, service["key"], db, raw, docs),
                range(LANES),
            ))
        elapsed = time.perf_counter() - started
        latencies = sorted(item for values, _, _ in runs for item in values)
        counts = sum((items for _, items, _ in runs), Counter())
        query_retries = sum(retries for _, _, retries in runs)
        engine_bytes = int(stats(admin, db)["memory_bytes"])
        rss_kib = int(next(line.split()[1] for line in Path(f"/proc/{pid}/status").read_text().splitlines()
                           if line.startswith("VmHWM:")))
        fd_count = len(list(Path(f"/proc/{pid}/fd").iterdir()))
        disk_bytes = sum(path.stat().st_size for path in source.rglob("*") if path.is_file())

        deleted, ttl, empty = (encode(key) for key in (b"deleted", b"ttl", b"empty"))
        admin.request("PUT", db + "/kv/" + deleted, 204, b"old")
        admin.request("POST", db + publish, 204)
        admin.request("DELETE", db + "/kv/" + deleted, 204)
        admin.request("PUT", db + "/kv/" + empty, 204, b"")
        raw[empty] = b""
        admin.request("POST", db + "/kv/batch", payload={"operations": [
            {"op": "put", "key": ttl, "value": encode(b"live"), "ttl_ms": "86400000"},
        ]})
        _, headers = admin.request("GET", db + "/kv/" + ttl)
        expiry = headers["FastDB-Expires-At-Ms"]
        assert int(expiry) > 0
        revision = stats(admin, db)["revision"]
        started = time.perf_counter()
        backup = admin.json("POST", db + "/backups", 201)
        backup_ms = (time.perf_counter() - started) * 1000
        assert backup["revision"] == revision
        admin.request("PUT", db + "/kv/" + encode(b"after-backup"), 204, b"source only")

    backup_dir = "backup-" + backup["id"]
    index = copied_backup(source / backup_dir, vault)
    assert index["backup"]["source_id"] == registration["id"]
    copied_backup(vault, damaged / backup_dir)
    with (damaged / backup_dir / "MANIFEST").open("r+b") as manifest:
        original = manifest.read(1)
        assert original
        manifest.seek(0)
        manifest.write(bytes([original[0] ^ 1]))
    restore = "/api/v1/backups/" + backup["id"] + "/restore"
    with serve(binary, damaged, certificate, key, secret) as (_, admin, _, _):
        failure = admin.json("POST", restore, 500, {"name": "restored"})
        assert failure["error"]["code"] == "corruption"
        admin.request("GET", restore_db, 404)

    started = time.perf_counter()
    copied_backup(vault, recovered / backup_dir)
    with serve(binary, recovered, certificate, key, secret) as (_, admin, port, trust):
        admin.request("GET", db, 404)
        restored = admin.json("POST", restore, 201, {"name": "restored"})
        assert restored["id"] != registration["id"] and restored["mode"] == mode
        assert admin.request("GET", restore_db + "/kv/" + encode(b"empty"))[0] == b""
        first_verified_ms = (time.perf_counter() - started) * 1000
        with Client(port, trust, service["key"]) as former_writer:
            former_writer.request("GET", restore_db, 401)
        started = time.perf_counter()
        digest = check_restored(admin, restore_db, raw, docs, revision, expiry)
        validate_ms = (time.perf_counter() - started) * 1000
        admin.request("PUT", restore_db + "/kv/" + encode(b"continued"), 204, b"after restore")

    with serve(binary, recovered, certificate, key, secret) as (_, admin, _, _):
        admin.request("POST", restore_db + "/open", 204)
        assert admin.request("GET", restore_db + "/kv/" + encode(b"continued"))[0] == b"after restore"
        assert int(stats(admin, restore_db)["revision"]) > int(revision)

    return {
        "mode": mode, "durability": "sync", "seed": SEED, "workers": LANES,
        "operations": len(latencies), "operation_counts": dict(counts),
        "requests": len(latencies) + counts["guarded_patch"] + query_retries,
        "query_admission_retries": query_retries,
        "elapsed_s": elapsed, "ops_per_second": len(latencies) / elapsed,
        "operation_latency_ms": {f"p{p}": latencies[math.ceil(p * len(latencies) / 100) - 1] / 1e6
                                 for p in (50, 95, 99, 100)},
        "engine_bytes_after_load": engine_bytes, "server_peak_rss_kib": rss_kib,
        "server_fds_after_load": fd_count, "source_logical_file_bytes_after_load": disk_bytes,
        "capture_revision": int(revision), "backup_bytes": int(backup["bytes"]),
        "backup_ms": backup_ms, "copy_boot_restore_first_verified_read_ms": first_verified_ms,
        "exhaustive_validation_ms": validate_ms, "raw_values_verified": len(raw) + 1,
        "documents_verified": len(docs), "logical_sample_sha256": digest,
        "corrupt_backup_rejected": True, "continued_write_reopened": True,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--server", type=Path, default=Path("/usr/local/bin/fastdb-server"))
    parser.add_argument("--steps", type=int, default=2500)
    args = parser.parse_args()
    if not 1 <= args.steps <= 100000:
        parser.error("--steps must be from 1 through 100000")
    with tempfile.TemporaryDirectory(prefix="fastdb-readiness-") as directory:
        work = Path(directory)
        certificate, key = work / "tls.pem", work / "tls.key"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                        "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
                        "-out", certificate, "-keyout", key], check=True, timeout=15,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        for mode in ("lsm", "memory_persistent"):
            result = drill(args.server, work / mode, certificate, key, secrets.token_bytes(32),
                           mode, args.steps)
            print(json.dumps(result, sort_keys=True), flush=True)


if __name__ == "__main__":
    main()

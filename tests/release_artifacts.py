"""Verify extracted release candidates using only the published bundle files."""

import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import socket
import subprocess
import sys
import tarfile
import tempfile
import time
from urllib.error import URLError
from urllib.request import urlopen


def command(*args, env=None):
    return subprocess.check_output(args, env=env, text=True, timeout=45).strip()


def assert_archive_contents(archive, root, destination):
    with tarfile.open(archive) as tar:
        items = tar.getmembers()
        paths = set()
        for item in items:
            relative = Path(item.name)
            parts = relative.parts
            assert parts and parts[0] == root and ".." not in parts, item.name
            assert item.isfile() or item.isdir() or item.issym(), item.name
            assert relative not in paths, item.name
            paths.add(relative)
            if item.issym():
                assert item.linkname not in ("", ".", "..")
                assert "/" not in item.linkname and "\\" not in item.linkname
        for item in items:
            target = destination / item.name
            if item.isdir():
                target.mkdir(parents=True, exist_ok=True)
            elif item.isfile():
                target.parent.mkdir(parents=True, exist_ok=True)
                with tar.extractfile(item) as content, target.open("xb") as output:
                    shutil.copyfileobj(content, output)
                target.chmod(item.mode & 0o777)
        for item in items:
            if item.issym():
                (destination / item.name).symlink_to(item.linkname)
    return destination / root


def smoke_server(bundle, temporary):
    data = temporary / "data"
    data.mkdir(mode=0o700)
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    authority = f"127.0.0.1:{port}"
    env = {**os.environ, "LD_LIBRARY_PATH": str(bundle / "lib")}
    with tempfile.TemporaryFile() as log, subprocess.Popen(
        [bundle / "bin/fastdb-server", "-dev-local", "-listen", authority,
         "-data-root", data, "-studio-dir", bundle / "share/fastdb/studio"],
        env=env, stdout=log, stderr=log,
    ) as server:
        try:
            for _ in range(100):
                try:
                    with urlopen(f"http://{authority}/ready", timeout=1) as response:
                        assert response.status == 200
                    break
                except URLError:
                    if server.poll() is not None:
                        break
                    time.sleep(0.05)
            else:
                raise AssertionError("server readiness timed out")
            assert server.poll() is None
            with urlopen(f"http://{authority}/api/v1/openapi.json", timeout=2) as response:
                assert json.load(response)["openapi"] == "3.1.0"
            with urlopen(f"http://{authority}/studio/", timeout=2) as response:
                studio = response.read()
                assert b"FastDB Studio" in studio
                script = re.search(rb'src="(/studio/assets/[^"]+\.js)"', studio).group(1)
            with urlopen(f"http://{authority}{script.decode()}", timeout=2) as response:
                assert len(response.read()) > 1000
        except Exception:
            log.seek(0)
            print(log.read().decode(), file=sys.stderr)
            if server.poll() is None:
                server.terminate()
                server.wait(timeout=10)
            raise
        server.terminate()
        assert server.wait(timeout=10) == 0


def main(source, output, revision):
    checksums = dict(line.split("  ", 1)[::-1] for line in
                     (output / "SHA256SUMS").read_text().splitlines())
    version = re.search(r"project\(FastDB VERSION (\d+\.\d+\.\d+)", (source / "CMakeLists.txt").read_text())[1]
    names = [f"fastdb-{version}-{kind}-linux-{os.uname().machine}" for kind in ("sdk", "server")]
    assert set(checksums) == {name + ".tar.gz" for name in names}
    with tempfile.TemporaryDirectory(prefix="fastdb-release-") as temp:
        temporary = Path(temp)
        bundles = []
        for name in names:
            archive = output / (name + ".tar.gz")
            assert hashlib.sha256(archive.read_bytes()).hexdigest() == checksums[archive.name]
            bundle = assert_archive_contents(archive, name, temporary)
            metadata = (bundle / "BUILD-INFO").read_text()
            assert f"version={version}\n" in metadata and f"source_revision={revision}\n" in metadata
            assert "codecs=none\n" in metadata
            assert (bundle / "share/doc/fastdb/THIRD_PARTY.md").is_file()
            bundles.append(bundle)
        sdk, server = bundles
        clean_env = os.environ.copy()
        clean_env.pop("LD_LIBRARY_PATH", None)
        assert command(sdk / "bin/fastdb-cli", "--version", env=clean_env) == version
        for tool in ("fastdb-bench", "fastdb-legacy-export"):
            assert os.access(sdk / "bin" / tool, os.X_OK)
        build = temporary / "client"
        command("cmake", "-S", sdk / "share/fastdb/examples/c", "-B", build,
                f"-DCMAKE_PREFIX_PATH={sdk}")
        command("cmake", "--build", build, "--parallel", "2")
        for linkage in ("static", "shared"):
            command(build / f"fastdb-example-{linkage}", env=clean_env)
        assert str(sdk / "lib/libfastdb.so.1") in command(
            "ldd", build / "fastdb-example-shared", env=clean_env)
        assert (server / "share/fastdb/openapi.json").is_file()
        notices = server / "share/doc/fastdb/notices"
        for name in ("jsonschema", "yaml", "x-text", "go", "react", "react-dom", "scheduler"):
            assert (notices / name / "LICENSE").stat().st_size > 100
        assert (notices / "yaml/NOTICE").is_file()
        assert (notices / "x-text/PATENTS").is_file()
        smoke_server(server, temporary)
    print("PASS version, SHA-256, moved SDK clients, notices, running server and Studio assets")


if __name__ == "__main__":
    main(Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3])

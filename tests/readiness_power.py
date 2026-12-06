"""Abruptly stop disposable Linux guests and verify durable FastDB recovery."""

import argparse
import gzip
import json
import os
from pathlib import Path
import re
import select
import shutil
import subprocess
import tempfile
import time


INIT = """#!/bin/busybox sh
set -eu
/bin/busybox --install -s /bin
mount -t devtmpfs devtmpfs /dev
mount -t proc proc /proc
mount -t sysfs sysfs /sys
for module in MODULE_ORDER; do insmod "/modules/$module"; done
for attempt in 1 2 3 4 5; do
    test ! -b /dev/vda || break
    sleep 1
done
mount -t ext4 /dev/vda /data
mode= phase= acknowledged= durability=
for option in $(cat /proc/cmdline); do
    case "$option" in
        mode=*) mode=${option#mode=} ;;
        phase=*) phase=${option#phase=} ;;
        ack=*) acknowledged=${option#ack=} ;;
        durability=*) durability=${option#durability=} ;;
    esac
done
if test "$phase" = write; then mkdir /data/db; fi
/bin/readiness-guest "$mode" "$phase" /data/db "$acknowledged" "$durability"
umount /data
echo REOPEN_VERIFIED
poweroff -f
"""


def initramfs(work, kernel, sdk):
    root = work / "initramfs"
    for directory in ("bin", "modules", "dev", "proc", "sys", "data"):
        (root / directory).mkdir(parents=True, exist_ok=True)
    shutil.copy2(shutil.which("busybox"), root / "bin/busybox")
    compile_command = [
        "cc", "-std=c17", "-D_POSIX_C_SOURCE=200809L", "-static", "-O2",
        "-Wall", "-Wextra", "-Werror", "-I" + str(sdk / "include"),
        Path(__file__).with_name("readiness_power_guest.c"),
        sdk / "lib/libfastdb.a", "-pthread", "-o", root / "bin/readiness-guest",
    ]
    subprocess.run(compile_command, check=True, timeout=45)
    version = kernel.name.removeprefix("vmlinuz-")
    modules = {}
    for name in ("virtio_pci", "virtio_blk", "ext4"):
        dependencies = subprocess.check_output(
            ["modprobe", "--set-version", version, "--show-depends", name],
            text=True, timeout=15,
        )
        for line in dependencies.splitlines():
            if line.startswith("insmod "):
                module = Path(line.split()[1])
                if module.name not in modules:
                    shutil.copyfile(module, root / "modules" / module.name)
                    modules[module.name] = None
    init = root / "init"
    init.write_text(INIT.replace("MODULE_ORDER", " ".join(modules)))
    init.chmod(0o755)
    files = b"\0".join(os.fsencode(p.relative_to(root)) for p in sorted(root.rglob("*"))) + b"\0"
    archive = subprocess.check_output(
        ["cpio", "--null", "-o", "--format=newc", "--quiet"], cwd=root, input=files, timeout=30,
    )
    image = work / "initramfs.gz"
    image.write_bytes(gzip.compress(archive, mtime=0))
    return image


def boot(kernel, ram, disk, mode, durability, phase, ack, marker):
    boot_options = f"mode={mode} durability={durability} phase={phase} ack={ack}"
    command = [
        "qemu-system-x86_64", "-accel", "tcg", "-cpu", "max", "-m", "256", "-smp", "2",
        "-display", "none", "-serial", "stdio", "-monitor", "none", "-nic", "none",
        "-no-reboot", "-kernel", kernel, "-initrd", ram,
        "-append", "console=ttyS0 quiet panic=-1 rdinit=/init " + boot_options,
        "-drive", f"file={disk},if=virtio,format=raw,cache=directsync",
    ]
    with subprocess.Popen(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT) as guest:
        deadline = time.monotonic() + 75
        transcript = bytearray()
        try:
            while time.monotonic() < deadline:
                readable, _, _ = select.select([guest.stdout], [], [], max(0, deadline - time.monotonic()))
                if not readable:
                    break
                chunk = os.read(guest.stdout.fileno(), 8192)
                if not chunk:
                    break
                transcript.extend(chunk.replace(b"\r", b""))
                match = re.search(marker, transcript, re.MULTILINE)
                if match:
                    if phase == "verify":
                        if guest.wait(timeout=15) != 0:
                            raise RuntimeError("verification guest did not shut down")
                    else:
                        guest.kill()
                        if guest.wait(timeout=10) != -9:
                            raise RuntimeError("guest exited before the abrupt cut")
                    return tuple(int(value) for value in match.groups())
                if b"Kernel panic" in transcript:
                    break
            raise RuntimeError(f"{mode}/{durability}/{phase} never reached its verification marker")
        except Exception:
            print(transcript.decode(errors="replace"), flush=True)
            raise
        finally:
            if guest.poll() is None:
                guest.kill()
                guest.wait(timeout=10)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--sdk", type=Path, default=Path("/stage/usr/local"))
    parser.add_argument("--kernel", type=Path, required=True)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="fastdb-guest-") as directory:
        work = Path(directory)
        ram = initramfs(work, args.kernel, args.sdk)
        print(subprocess.check_output(["qemu-system-x86_64", "--version"], text=True).splitlines()[0],
              flush=True)
        cases = [(mode, durability) for mode in ("lsm", "memory_persistent")
                 for durability in ("sync", "group_commit")]
        for mode, durability in cases:
            disk = work / f"{mode}-{durability}.img"
            with disk.open("xb") as file:
                file.truncate(128 << 20)
            subprocess.run(["mkfs.ext4", "-q", "-F", str(disk)], check=True, timeout=15)
            witness, = boot(args.kernel, ram, disk, mode, durability, "write", 0, rb"^ACK (48)\n")
            recovered, continued = boot(args.kernel, ram, disk, mode, durability, "continue", witness,
                                        rb"^RECOVERED (\d+)\nCONTINUED (\d+)\n")
            final, = boot(args.kernel, ram, disk, mode, durability, "verify", continued,
                          rb"^RECOVERED (\d+)\nREOPEN_VERIFIED\n")
            print(json.dumps({"mode": mode, "durability": durability,
                              "kernel": args.kernel.name, "guest_cuts": 2,
                              "first_witness_pairs": witness, "first_recovered_pairs": recovered,
                              "continued_pair": continued, "final_recovered_pairs": final}), flush=True)


if __name__ == "__main__":
    main()

#!/bin/sh
set -eu

bench=$1
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT HUP INT TERM
export TMPDIR="$root"
touch "$root/preserve"

reject() {
    if "$bench" "$@" >"$root/out" 2>"$root/err"; then
        echo "accepted invalid benchmark arguments: $*" >&2
        exit 1
    fi
    test ! -s "$root/out"
    test -s "$root/err"
}

field() {
    sed -n "s/.*\"$1\":[ ]*\([0-9][0-9]*\)[,}].*/\1/p" "$2"
}

"$bench" --help | grep -q -- '--workload'
reject --unknown
reject --threads 0
reject --threads 65
reject --operations 0
reject --operations -1
reject --key-bytes 7
reject --read-percent 101
reject --mode memory --durability sync
reject --workload negative --read-percent 0

for run in first second; do
    "$bench" --mode lsm --workload mixed --operations 40 --records 12 --threads 2 \
        --warmup 6 --read-percent 25 --key-bytes 12 --value-bytes 16 --seed 7 \
        --format json --durability sync --block-bytes 128 --bloom-bits 10 \
        --cache-bytes 4096 --compaction size_tiered > "$root/$run"
    test "$(field operations "$root/$run")" -eq 40
    test "$(field threads "$root/$run")" -eq 2
    reads=$(field reads "$root/$run")
    writes=$(field writes "$root/$run")
    test "$reads" -gt 0 && test "$writes" -gt 0 && test "$((reads + writes))" -eq 40
    test "$(field misses "$root/$run")" -eq 0
    test "$(field sstable_bytes "$root/$run")" -gt 0
    test "$(field wal_frame_bytes "$root/$run")" -eq "$((writes * (32 + 28 + 12 + 16)))"
    test "$(field p50_ns "$root/$run")" -le "$(field p95_ns "$root/$run")"
    test "$(field p95_ns "$root/$run")" -le "$(field p99_ns "$root/$run")"
    test "$(field p99_ns "$root/$run")" -le "$(field max_ns "$root/$run")"
    read_max=$(field read_max_ns "$root/$run")
    write_max=$(field write_max_ns "$root/$run")
    test "$read_max" -gt 0
    test "$write_max" -gt 0
    if test "$read_max" -gt "$write_max"; then
        test "$read_max" -eq "$(field max_ns "$root/$run")"
    else
        test "$write_max" -eq "$(field max_ns "$root/$run")"
    fi
done
test "$(field workload_checksum "$root/first")" = "$(field workload_checksum "$root/second")"
test "$(field reads "$root/first")" -eq "$(field reads "$root/second")"

"$bench" --mode lsm --workload negative --operations 32 --records 16 --threads 3 \
    --format json > "$root/negative"
test "$(field reads "$root/negative")" -eq 32
test "$(field misses "$root/negative")" -eq 32
test "$(field writes "$root/negative")" -eq 0
test "$(field read_max_ns "$root/negative")" -eq "$(field max_ns "$root/negative")"
test "$(field write_max_ns "$root/negative")" -eq 0
test "$(field table_probes "$root/negative")" -gt 0
test "$(field bloom_negatives "$root/negative")" -gt 0

"$bench" --mode memory_persistent --workload sequential --operations 8 --records 4 \
    --read-percent 0 --durability group_commit --format json > "$root/persistent"
test "$(field writes "$root/persistent")" -eq 8
test "$(field read_max_ns "$root/persistent")" -eq 0
test "$(field write_max_ns "$root/persistent")" -eq "$(field max_ns "$root/persistent")"
test "$(field checkpoint_bytes "$root/persistent")" -gt 0
test "$(field recovery_ns "$root/persistent")" -gt 0

sh "$(dirname "$0")/../benchmarks/durability.sh" "$bench" 1 12 8 4 > "$root/durability"
test "$(wc -l < "$root/durability")" -eq 4
for mode in memory_persistent lsm; do
    grep "\"mode\":\"$mode\"" "$root/durability" > "$root/paired"
    test "$(wc -l < "$root/paired")" -eq 2
    for policy in sync group_commit; do
        grep "\"durability\":\"$policy\"" "$root/paired" > "$root/$policy"
        test "$(wc -l < "$root/$policy")" -eq 1
        test "$(field repeat "$root/$policy")" -eq 1
        test "$(field writes "$root/$policy")" -eq 12
        test "$(field reads "$root/$policy")" -eq 0
        test "$(field threads "$root/$policy")" -eq 2
        test "$(field seed "$root/$policy")" -eq 73021
        test "$(field wal_syncs "$root/$policy")" -gt 0
        test "$(field recovery_ns "$root/$policy")" -gt 0
    done
    test "$(field workload_checksum "$root/sync")" = "$(field workload_checksum "$root/group_commit")"
    test "$(field logical_write_bytes "$root/sync")" = "$(field logical_write_bytes "$root/group_commit")"
    test "$(field wal_frame_bytes "$root/sync")" = "$(field wal_frame_bytes "$root/group_commit")"
done

"$bench" --workload hot-key --operations 40 --records 12 --format csv > "$root/csv"
test "$(wc -l < "$root/csv")" -eq 2
grep -q '^mode,workload,durability,' "$root/csv"
"$bench" --workload random --operations 8 --records 4 --format text | grep -q 'ops/s'
"$bench" --operations 1000000 --duration-ms 2 --format json > "$root/timed"
test "$(field operations "$root/timed")" -le 1000000
test -f "$root/preserve"
test -z "$(find "$root" -mindepth 1 -type d -print)"

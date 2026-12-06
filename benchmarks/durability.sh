#!/bin/sh
set -eu

usage() {
    echo 'Usage: sh durability.sh FASTDB_BENCH [repeats [operations [records [warmup]]]]' >&2
    exit 2
}

[ "$#" -ge 1 ] && [ "$#" -le 5 ] || usage
bench=$1
repeats=${2:-3}
operations=${3:-2000}
records=${4:-256}
warmup=${5:-100}
case "$repeats" in
    [1-9]|10) ;;
    *) usage ;;
esac

run() {
    mode=$1
    durability=$2
    shift 2
    result=$("$bench" --mode "$mode" --durability "$durability" --workload sequential \
        --records "$records" --operations "$operations" --warmup "$warmup" --read-percent 0 \
        --threads 2 --seed 73021 --key-bytes 8 --value-bytes 64 --format json "$@")
    printf '{"repeat":%d,"result":%s}\n' "$repeat" "$result"
}

repeat=1
while [ "$repeat" -le "$repeats" ]; do
    if [ "$((repeat % 2))" -eq 1 ]; then
        first=sync
        second=group_commit
    else
        first=group_commit
        second=sync
    fi
    for policy in "$first" "$second"; do
        run memory_persistent "$policy"
    done
    for policy in "$first" "$second"; do
        run lsm "$policy" --block-bytes 4096 --bloom-bits 10 --cache-bytes 4194304 --compaction leveled
    done
    repeat=$((repeat + 1))
done

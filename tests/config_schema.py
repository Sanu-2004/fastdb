import json
import subprocess
import sys
from pathlib import Path

from jsonschema import Draft202012Validator


def defaults_at(schema, path=()):
    for name, subschema in schema.get("properties", {}).items():
        key = (*path, name)
        if "default" in subschema:
            yield ".".join(key), subschema["default"]
        yield from defaults_at(subschema, key)


def main():
    schema = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
    Draft202012Validator.check_schema(schema)
    validator = Draft202012Validator(schema)
    valid = [
        {"mode": "memory"},
        {"mode": "memory", "eviction": {"policy": "lru", "max_live_bytes": 1024}},
        {"mode": "memory_persistent", "storage": {"checkpoint_wal_segments": 3}},
        {"mode": "lsm", "storage": {"durability": "interval"}, "wal_interval_ms": 17,
         "lsm": {"compaction_strategy": "size_tiered", "block_cache_bytes": 4096}},
        {"mode": "lsm", "storage": {"durability": "group_commit", "compression": "zstd"},
         "group_commit": {"max_pending_requests": 3}},
    ]
    invalid = [
        {}, {"mode": "unknown"}, {"mode": "memory", "path": "/tmp/db"},
        {"mode": "memory", "storage": {}}, {"mode": "memory_persistent", "lsm": {}},
        {"mode": "lsm", "eviction": {}},
        {"mode": "memory", "eviction": {"policy": "lru"}},
        {"mode": "memory", "eviction": {"max_live_bytes": 1}},
        {"mode": "lsm", "storage": {"checkpoint_wal_segments": 1}},
        {"mode": "lsm", "storage": {"max_open_files": 9}},
        {"mode": "lsm", "group_commit": {}},
        {"mode": "lsm", "storage": {"durability": "sync"}, "wal_interval_ms": 17},
        {"mode": "lsm", "storage": {"compression": "zstd", "partitioned_sstables": False}},
        {"mode": "lsm", "limits": {"max_key_bytes": 0}},
        {"mode": "lsm", "lsm": {"compaction": {"max_merge_inputs": 1}}},
    ]
    for value in valid:
        validator.validate(value)
    for value in invalid:
        assert not validator.is_valid(value), value
    source = subprocess.check_output([sys.argv[2], "--schema-defaults"], text=True)
    actual = {}
    for line in source.splitlines():
        field, value = line.split("=", 1)
        actual[field] = json.loads(value)
    declared = dict(defaults_at(schema))
    assert actual == declared, (actual, declared)
    fields = schema["properties"]
    assert fields["mode"]["x-fastdb-change"] == "migration"
    for key in fields.keys() - {"mode"}:
        assert fields[key]["x-fastdb-change"] == "reopen", key


if __name__ == "__main__":
    main()

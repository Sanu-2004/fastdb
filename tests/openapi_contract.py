#!/usr/bin/env python3
"""Verify local OpenAPI references and examples without network access."""

import json
import re
import sys
from pathlib import Path

from jsonschema import Draft202012Validator


def validate(contract, official=None):
    if official is not None:
        Draft202012Validator(official).validate(contract)

    def resolve(node):
        pointer = node.get("$ref")
        if pointer is None:
            return node
        if not pointer.startswith("#/"):
            raise ValueError(f"reference is not local: {pointer}")
        value = contract
        for segment in pointer[2:].split("/"):
            value = value[segment.replace("~1", "/").replace("~0", "~")]
        return value

    def walk(node):
        if isinstance(node, dict):
            resolve(node)
            for value in node.values():
                walk(value)
        elif isinstance(node, list):
            for value in node:
                walk(value)

    walk(contract)
    ids = set()
    example_count = 0
    for path, item in contract["paths"].items():
        names = set(re.findall(r"\{([^}]+)\}", path))
        for method in ("get", "head", "post", "put", "patch", "delete"):
            if method not in item:
                continue
            operation = item[method]
            operation_id = operation["operationId"]
            if operation_id in ids:
                raise ValueError(f"duplicate operation ID: {operation_id}")
            ids.add(operation_id)
            parameters = [resolve(p) for p in item.get("parameters", []) + operation.get("parameters", [])]
            declared = {p["name"] for p in parameters if p["in"] == "path" and p["required"]}
            if names != declared:
                raise ValueError(f"path parameter mismatch for {method.upper()} {path}")
            request = resolve(operation.get("requestBody", {}))
            for media in request.get("content", {}).values():
                if "example" in media:
                    wrapped = {**media["schema"], "components": contract["components"]}
                    Draft202012Validator(wrapped).validate(media["example"])
                    example_count += 1
    print(f"PASS OpenAPI {len(contract['paths'])} paths, {len(ids)} operations, {example_count} request examples")


if __name__ == "__main__":
    spec = json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))
    oracle = json.loads(Path(sys.argv[2]).read_text(encoding="utf-8")) if len(sys.argv) == 3 else None
    validate(spec, oracle)

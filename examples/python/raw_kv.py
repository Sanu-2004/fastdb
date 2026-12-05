#!/usr/bin/env python3
"""Verify a binary FastDB REST round trip with Python's standard library."""

import base64
import os
import re
import secrets
import sys
import urllib.error
import urllib.parse
import urllib.request


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, request, fp, code, msg, headers, newurl):
        return None


def main():
    origin = urllib.parse.urlsplit(os.environ.get("FASTDB_URL", ""))
    loopback = origin.hostname in ("127.0.0.1", "::1", "localhost")
    if (not origin.hostname or origin.username is not None or origin.query or origin.fragment
            or origin.path not in ("", "/")
            or (origin.scheme != "https" and not (origin.scheme == "http" and loopback))):
        raise ValueError("FASTDB_URL must be an HTTPS origin or a loopback HTTP origin")
    database = os.environ.get("FASTDB_DATABASE", "")
    if not re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,62}", database):
        raise ValueError("set FASTDB_DATABASE to an open database name")
    key = base64.urlsafe_b64encode(("python-" + secrets.token_hex(12)).encode()).rstrip(b"=").decode()
    url = f"{origin.scheme}://{origin.netloc}/api/v1/databases/{database}/kv/{key}"
    token = os.environ.get("FASTDB_TOKEN")
    headers = {"Authorization": "Bearer " + token} if token else {}
    opener = urllib.request.build_opener(NoRedirect())
    value = bytes((0, 255, 10))
    put = urllib.request.Request(url, value, {**headers, "Content-Type": "application/octet-stream"}, method="PUT")
    with opener.open(put, timeout=10) as response:
        if response.status != 204:
            raise ValueError(f"PUT returned HTTP {response.status}")
    with opener.open(urllib.request.Request(url, headers=headers), timeout=10) as response:
        if response.status != 200 or response.read(len(value) + 1) != value:
            raise ValueError(f"GET returned HTTP {response.status} or unexpected bytes")
    print("Verified binary round trip")


if __name__ == "__main__":
    try:
        main()
    except urllib.error.HTTPError as error:
        sys.exit(f"FastDB returned HTTP {error.code}")
    except urllib.error.URLError:
        sys.exit("FastDB request failed")
    except ValueError as error:
        sys.exit(str(error))

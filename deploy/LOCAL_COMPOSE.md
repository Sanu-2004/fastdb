# FastDB 0.1.0 with Docker Compose

The local stack includes FastDB Studio and the REST API on the same HTTPS
port. It binds to `127.0.0.1:8443` and keeps databases in a named Docker
volume. Use Docker Desktop on Windows or Docker Engine with the Compose
plugin on Linux. The prebuilt image is for Linux x86-64.

## Start FastDB

Run this from the repository to build and start the stack.

```sh
docker compose -f compose.local.yaml up --build --wait
```

Run these commands from the extracted bundle to use the prebuilt image.

```sh
docker load -i fastdb-server-0.1.0-linux-x86_64.tar
docker compose -f compose.local.yaml up --no-build --wait
```

Use a different port by setting `FASTDB_HTTPS_PORT` before starting.
On PowerShell, for example, set `$env:FASTDB_HTTPS_PORT = '9443'`.

## Open Studio and query data

FastDB generates a private CA, a localhost TLS certificate and an
administrator key during startup. These PowerShell commands export the
CA and read the administrator key into `$key`.

```powershell
docker compose -f compose.local.yaml exec -T fastdb cat /run/fastdb/ca.pem |
    Set-Content -Encoding ascii fastdb-local-ca.pem
$key = docker compose -f compose.local.yaml run --rm --no-deps --entrypoint cat setup /var/lib/fastdb-local/credentials/current/admin.key
```

Import `fastdb-local-ca.pem` into your browser's trusted roots. On Windows
the following command adds it to the current user's root certificate store.

```powershell
certutil -user -addstore Root fastdb-local-ca.pem
```

In PowerShell, run `$key | Set-Clipboard` to copy the key. Open
[Studio](https://127.0.0.1:8443/studio/), paste it into **Bearer key**, and
choose **Connect**.
Create an LSM database, then use **Browse keys** to work with raw data.
For documents, the [interactive API explorer](https://127.0.0.1:8443/docs)
uses the same key and can create a collection. Open that collection in
Studio to enter documents and run queries. Follow the
[first-collection walkthrough](../docs/USER_GUIDE.md#2-start-studio-and-create-your-first-collection).

Curl can verify the local CA directly from the exported file. This example
lists the database registrations through the REST API.

```powershell
$base = 'https://127.0.0.1:8443'
curl.exe --fail --cacert fastdb-local-ca.pem -H "Authorization: Bearer $key" "$base/api/v1/databases"
```

On Linux, use shell redirection to export the CA from the same Compose
`exec -T` command, and command substitution to capture the key from
`docker compose run`. Keep the administrator key private. Studio can
create named keys with access to specific databases for normal API clients.

## Stop and reopen

```sh
docker compose -f compose.local.yaml down
docker compose -f compose.local.yaml up --no-build --wait
```

Use the same Compose project name to retain the database volume, CA and
administrator key. After startup, open your existing durable database in
Studio before querying it. For example, use **Open** on the dashboard or
`POST /api/v1/databases/{name}/open`. The setup step can renew the server
certificate using the same local CA. Only the setup container mounts the
administrator key and CA signing key. Keep the loopback listener for this
local stack. Use the repository's `compose.yaml` with operator-provided TLS
and credentials for a managed deployment.

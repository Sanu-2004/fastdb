# FastDB with Docker Compose

The Compose service packages the native engine, Go server and production
Studio bundle. It runs as UID/GID 10001 with a read-only root filesystem,
drops Linux capabilities, and mounts a named volume at `/data`. The server
requires both TLS and a bootstrap administrator digest. The host port
defaults to `127.0.0.1:8443`.

## Provision credentials and TLS

Keep the TLS and configuration directory outside the source checkout.
Set `FASTDB_SECRETS_DIR` to its absolute path. The service mounts it read-only
at `/run/fastdb` and needs these files:

| File | Contents |
|---|---|
| `fastdb.yaml` | A `bootstrap_admin_key_sha256` entry containing the lowercase digest provisioned as described in the [authentication guide](../server/httpapi/README.md#bootstrap-administrator-access). Keep the actual bearer key for clients. |
| `tls.pem` | Server certificate chain in PEM format. Include the IP SAN `127.0.0.1` for the readiness probe and host example. |
| `tls.key` | Matching PEM private key, readable by UID/GID 10001. |
| `ca.pem` | PEM trust anchor for the server certificate. Only the public certificate is needed in this directory. |

Use an existing trusted TLS chain or a dedicated development CA. A local
example using OpenSSL creates the CA key outside the mounted directory:

```sh
umask 077
work="$(mktemp -d)"
export FASTDB_SECRETS_DIR="$work/mount"
mkdir "$FASTDB_SECRETS_DIR"
openssl req -x509 -newkey rsa:2048 -nodes -days 7 -subj '/CN=FastDB local CA' \
  -addext 'basicConstraints=critical,CA:TRUE' -keyout "$work/ca.key" -out "$FASTDB_SECRETS_DIR/ca.pem"
openssl req -new -newkey rsa:2048 -nodes -subj '/CN=localhost' \
  -keyout "$FASTDB_SECRETS_DIR/tls.key" -out "$work/tls.csr"
printf '%s\n' 'subjectAltName=DNS:localhost,IP:127.0.0.1' 'extendedKeyUsage=serverAuth' > "$work/tls.ext"
openssl x509 -req -in "$work/tls.csr" -CA "$FASTDB_SECRETS_DIR/ca.pem" -CAkey "$work/ca.key" \
  -CAcreateserial -CAserial "$work/ca.srl" -days 7 -extfile "$work/tls.ext" -out "$FASTDB_SECRETS_DIR/tls.pem"
```

Create `fastdb.yaml` in the mounted directory, substituting your own digest:

```yaml
bootstrap_admin_key_sha256: "<64 lowercase hexadecimal characters>"
```

Grant the container account permission to traverse the mounted directory
and read the four files. For example, on a Linux host with the default
Docker UID mapping, grant group 10001 read access:

```sh
sudo chgrp 10001 "$FASTDB_SECRETS_DIR" "$FASTDB_SECRETS_DIR/"{fastdb.yaml,ca.pem,tls.pem,tls.key}
chmod 0750 "$FASTDB_SECRETS_DIR"
chmod 0640 "$FASTDB_SECRETS_DIR/"{fastdb.yaml,ca.pem,tls.pem,tls.key}
```

For Docker Desktop, use a shared directory and verify that the service
account can read the files without exposing the private key to other users.

## Start, stop and reopen

Run from the repository root:

```sh
docker compose config --quiet
docker compose up --build --wait
curl --fail --cacert "$FASTDB_SECRETS_DIR/ca.pem" https://127.0.0.1:8443/ready
```

Trust the configured CA in the client or browser, then connect to
`https://127.0.0.1:8443/studio/` using the bootstrap bearer key. Override
the host port with `FASTDB_HTTPS_PORT`. TLS terminates in FastDB.
The in-container probe validates the certificate against `ca.pem`
and checks the same IP identity as the host example.

Use `docker compose stop` or `docker compose down` to shut down the server
while preserving the named volume. Keep the same Compose project to
reattach the same volume. On startup durable registrations are available
but closed. Open them in Studio or with the database open route before
accessing their records. Memory-only registrations reopen empty.
Volume removal deletes stored data.
If you increase the server's shutdown timeout, allow more time in
`stop_grace_period` as well.

For an isolated automated test with ephemeral TLS and a disposable volume:

```sh
node tests/compose_smoke.mjs fastdb-compose-test:local --build
```

The test checks trusted HTTPS, certificate and Origin rejection,
authenticated access, both persistent storage modes across restart and
container recreation, and a clean SIGTERM exit. [Transport and credential handling](SECURITY.md)

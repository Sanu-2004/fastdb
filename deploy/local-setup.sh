#!/bin/sh
set -eu
umask 077

private_dir=/var/lib/fastdb-local/credentials
credentials=$private_dir/current
tls_dir=/run/fastdb
private_tmp=
tls_tmp=
cleanup() {
    if [ -n "$private_tmp" ]; then rm -rf -- "$private_tmp"; fi
    if [ -n "$tls_tmp" ]; then rm -rf -- "$tls_tmp"; fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

if [ ! -d "$credentials" ]; then
    private_tmp=$(mktemp -d "$private_dir/.setup.XXXXXXXX")
    openssl rand -out "$private_tmp/raw.key" 32
    base64 -w0 "$private_tmp/raw.key" | tr '+/' '-_' | tr -d '=' > "$private_tmp/admin.key"
    digest=$(sha256sum "$private_tmp/raw.key")
    printf 'bootstrap_admin_key_sha256: "%s"\n' "${digest%% *}" > "$private_tmp/fastdb.yaml"
    rm -- "$private_tmp/raw.key"
    openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$private_tmp/ca.key"
    openssl req -new -x509 -key "$private_tmp/ca.key" -days 3650 -subj '/CN=FastDB Local CA' \
        -addext 'basicConstraints=critical,CA:TRUE,pathlen:0' \
        -addext 'keyUsage=critical,keyCertSign,cRLSign' -out "$private_tmp/ca.pem"
    mv -T -- "$private_tmp" "$credentials"
    private_tmp=
    sync -f "$private_dir"
fi

test -s "$credentials/admin.key"
test -s "$credentials/fastdb.yaml"
test -s "$credentials/ca.key"
openssl x509 -in "$credentials/ca.pem" -noout -checkend 2592000 >/dev/null

tls_tmp=$(mktemp -d "$tls_dir/.setup.XXXXXXXX")
if ! openssl x509 -in "$tls_dir/server.pem" -noout -checkend 2592000 >/dev/null 2>&1 ||
   ! openssl verify -CAfile "$credentials/ca.pem" -purpose sslserver \
        -verify_ip 127.0.0.1 "$tls_dir/server.pem" >/dev/null 2>&1; then
    openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$tls_tmp/server.key"
    openssl req -new -key "$tls_tmp/server.key" -subj '/CN=localhost' -out "$tls_tmp/server.csr"
    printf '%s\n' 'basicConstraints=critical,CA:FALSE' 'keyUsage=critical,digitalSignature' \
        'extendedKeyUsage=serverAuth' 'subjectAltName=DNS:localhost,IP:127.0.0.1' > "$tls_tmp/tls.ext"
    openssl x509 -req -in "$tls_tmp/server.csr" -CA "$credentials/ca.pem" -CAkey "$credentials/ca.key" \
        -days 365 -extfile "$tls_tmp/tls.ext" -out "$tls_tmp/server.crt"
    cat "$tls_tmp/server.crt" "$tls_tmp/server.key" > "$tls_tmp/server.pem"
    mv -f -- "$tls_tmp/server.pem" "$tls_dir/server.pem"
fi
for file in ca.pem fastdb.yaml; do
    cp -- "$credentials/$file" "$tls_tmp/$file"
    mv -f -- "$tls_tmp/$file" "$tls_dir/$file"
done
sync -f "$tls_dir"

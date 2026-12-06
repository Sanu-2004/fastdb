#!/usr/bin/env bash
set -euo pipefail

if [[ $# != 4 || ! $3 =~ ^[a-f0-9]{40}$ || ! $4 =~ ^[0-9]+$ ]]; then
    echo "Usage: package-release.sh CHECKOUT OUTPUT SOURCE_REVISION SOURCE_EPOCH" >&2
    exit 2
fi
source_dir=$(cd -- "$1" && pwd)
output=$(cd -- "$2" && pwd)
revision=$3
epoch=$4
install_dir=/stage/usr/local
version=$("$install_dir/bin/fastdb-cli" --version)
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]
grep -Fx "project(FastDB VERSION $version LANGUAGES C)" "$source_dir/CMakeLists.txt" >/dev/null
grep -Fx 'FASTDB_ENABLE_LZ4:BOOL=OFF' /build/CMakeCache.txt >/dev/null
grep -Fx 'FASTDB_ENABLE_ZSTD:BOOL=OFF' /build/CMakeCache.txt >/dev/null
platform="$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m)"
sdk="fastdb-$version-sdk-$platform"
server="fastdb-$version-server-$platform"
for file in "$sdk.tar.gz" "$server.tar.gz" SHA256SUMS; do
    if [[ -e "$output/$file" || -L "$output/$file" ]]; then
        echo "Destination already exists: $output/$file" >&2
        exit 2
    fi
done
temporary=$(mktemp -d "$output/.fastdb-release.XXXXXXXX")
trap 'rm -rf -- "$temporary"' EXIT
export LC_ALL=C
umask 022

for bundle in "$sdk" "$server"; do
    root="$temporary/$bundle"
    mkdir -p "$root/share/doc/fastdb" "$root/share/fastdb"
    cp "$source_dir/README.md" "$root/share/doc/fastdb/"
    cp "$source_dir"/docs/*.md "$root/share/doc/fastdb/"
    if [[ -f "$source_dir/LICENSE" ]]; then
        cp "$source_dir/LICENSE" "$root/share/doc/fastdb/LICENSE"
    fi
    printf 'version=%s\nsource_revision=%s\nplatform=%s\ncodecs=none\n' \
        "$version" "$revision" "$platform" > "$root/BUILD-INFO"
done
cp -a "$install_dir/." "$temporary/$sdk/"
cp -r "$source_dir/examples" "$temporary/$sdk/share/fastdb/examples"
cp -r "$source_dir/docs/images" "$temporary/$server/share/doc/fastdb/"

root="$temporary/$server"
mkdir -p "$root/bin" "$root/lib"
cp -a /usr/local/bin/fastdb-server "$root/bin/"
cp -a "$install_dir"/lib/libfastdb.so* "$root/lib/"
cp -r /release/studio "$root/share/fastdb/"
cp "$source_dir/server/httpapi/openapi.json" "$root/share/fastdb/"
cp "$source_dir/go.mod" "$source_dir/go.sum" "$root/share/fastdb/"
cp "$source_dir/studio/package-lock.json" "$root/share/fastdb/"

notices="$root/share/doc/fastdb/notices"
cp -r /release/notices "$notices"
goroot=$(go env GOROOT)
mkdir -p "$notices"/{jsonschema,yaml,x-text,go}
jsonschema_dir=$(go list -m -f '{{.Dir}}' github.com/santhosh-tekuri/jsonschema/v6)
yaml_dir=$(go list -m -f '{{.Dir}}' go.yaml.in/yaml/v4)
x_text_dir=$(go list -m -f '{{.Dir}}' golang.org/x/text)
cp "$jsonschema_dir/LICENSE" "$notices/jsonschema/"
cp "$yaml_dir"/{LICENSE,NOTICE} "$notices/yaml/"
cp "$x_text_dir"/{LICENSE,PATENTS} "$notices/x-text/"
cp "$goroot"/{LICENSE,PATENTS} "$notices/go/"
(
    cd "$goroot/src"
    find vendor -type f \( -name LICENSE -o -name NOTICE -o -name PATENTS \) \
        -exec cp --parents {} "$notices/go/" \;
)
(
    cd "$temporary"
    for bundle in "$sdk" "$server"; do
        tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$epoch" -cf - "$bundle" |
            gzip -n > "$bundle.tar.gz"
    done
    sha256sum "$sdk.tar.gz" "$server.tar.gz" > SHA256SUMS
    mv -- "$sdk.tar.gz" "$server.tar.gz" SHA256SUMS "$output/"
)

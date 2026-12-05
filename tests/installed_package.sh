#!/bin/sh
set -eu

cmake=$1
build_dir=$2
configuration=$3
package_dir=$4
example_source=$5
compiler=$6

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
trap 'exit 1' HUP INT TERM

# DESTDIR keeps this test isolated even if another install directory is
# absolute. Consumers use the staged package from a separate project.
DESTDIR="$work/stage" "$cmake" --install "$build_dir" --config "$configuration" --prefix /fastdb-sdk
package="$work/stage/fastdb-sdk/$package_dir"
test -f "$package/FastDBConfig.cmake"
"$cmake" -S "$example_source" -B "$work/client" -G "Unix Makefiles" \
    "-DCMAKE_C_COMPILER=$compiler" "-DCMAKE_BUILD_TYPE=$configuration" "-DFastDB_DIR=$package"
"$cmake" --build "$work/client" --parallel 2

# Resolve the shared SDK through the installed package's generated runpath.
unset LD_LIBRARY_PATH LD_PRELOAD
for linkage in static shared; do
    result=$("$work/client/fastdb-example-$linkage")
    if [ "$result" != hello ]; then
        echo "Installed $linkage client returned unexpected output: $result" >&2
        exit 1
    fi
    printf 'Installed %s SDK client passed\n' "$linkage"
done

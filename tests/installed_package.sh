#!/bin/sh
set -eu

cmake=$1
build_dir=$2
configuration=$3
package_dir=$4
example_source=$5
compiler=$6
bin_dir=$7
test_dir=$(dirname "$0")

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
trap 'exit 1' HUP INT TERM

# DESTDIR keeps this test isolated even if another install directory is
# absolute. Move the relative package before configuring its consumers.
DESTDIR="$work/stage" "$cmake" --install "$build_dir" --config "$configuration" --prefix /fastdb-sdk
staged="$work/stage/fastdb-sdk"
prefix="$work/relocated SDK"
mv "$staged" "$prefix"
package="$prefix/$package_dir"
test -f "$package/FastDBConfig.cmake"
expect_tools=ON
case "$bin_dir" in
    /*) expect_tools=OFF ;;
esac
cat > "$work/check-tools.cmake" <<'CMAKE'
find_package(FastDB 0.1 CONFIG REQUIRED)
foreach(tool IN ITEMS fastdb-cli fastdb-legacy-export fastdb-bench)
    if(FASTDB_EXPECT_TOOL_TARGETS AND NOT TARGET FastDB::${tool})
        message(FATAL_ERROR "Missing installed tool target FastDB::${tool}")
    endif()
endforeach()
CMAKE
"$cmake" -S "$example_source" -B "$work/client" -G "Unix Makefiles" \
    "-DCMAKE_C_COMPILER=$compiler" "-DCMAKE_BUILD_TYPE=$configuration" "-DFastDB_DIR=$package" \
    "-DCMAKE_PROJECT_FastDBExample_INCLUDE=$work/check-tools.cmake" "-DFASTDB_EXPECT_TOOL_TARGETS=$expect_tools"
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

case "$bin_dir" in
    /fastdb-sdk/*) tools="$prefix/${bin_dir#/fastdb-sdk/}" ;;
    /fastdb-sdk) tools="$prefix" ;;
    /*) tools="$work/stage$bin_dir" ;;
    *) tools="$prefix/$bin_dir" ;;
esac
sh "$test_dir/cli.sh" "$tools/fastdb-cli"
sh "$test_dir/legacy_export.sh" "$tools/fastdb-legacy-export" "$tools/fastdb-cli"
printf 'Installed CLI and offline legacy migration passed\n'

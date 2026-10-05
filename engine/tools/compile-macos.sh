#!/bin/bash
set -euo pipefail
if [ "$#" -lt 1 ]; then
  echo "Usage: $0 /absolute/private/build-root [ninja-target ...]" >&2
  exit 2
fi
build_root="$(cd "$1" && pwd -P)"
shift
ninja_jobs="${APERTURE_NINJA_JOBS:-32}"
if ! [[ "$ninja_jobs" =~ ^[1-9][0-9]*$ ]]; then
  echo "APERTURE_NINJA_JOBS must be a positive integer" >&2
  exit 2
fi
build_output="${APERTURE_BUILD_OUTPUT:-out/Default}"
if ! [[ "$build_output" =~ ^out/[A-Za-z0-9_-]+$ ]]; then
  echo "APERTURE_BUILD_OUTPUT must be out/<name> without traversal or absolute paths" >&2
  exit 2
fi
export PATH="$build_root/tooling/venv/bin:$build_root/src/third_party/llvm-build/Release+Asserts/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
export TMPDIR="$build_root/cache/tmp"
export NINJA_STATUS='[%f/%t %es] '
# Blink generators otherwise each create a worker for every logical CPU.
export PYTHON_CPU_COUNT=4
python3 -c 'import multiprocessing; assert multiprocessing.cpu_count() == 4, "Python must support PYTHON_CPU_COUNT (3.13+)"'
mkdir -p "$TMPDIR"
ulimit -n 65536
cd "$build_root/src"
if [ "$#" -eq 0 ]; then set -- chrome; fi
exec caffeinate -i ninja -C "$build_output" -j "$ninja_jobs" "$@"

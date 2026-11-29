#!/bin/sh
# Records Prism's window while a demo script plays on the fixture, then checks each step's motion. In the background
# like shots.sh: open -g, --background (never active or key), ScreenCaptureKit filtered to the window by id, quit.
# Usage: [MOTION_RUNS=N] scripts/motion.sh FIXTURE SCRIPT OUTDIR [app arguments, such as -reduceMotion YES]
# With MOTION_RUNS above 1 it films the script N times into OUTDIR/run-K and a step fails only when it failed in every
# run, since a single late or repeated frame on a quiet Mac was film noise more often than a hitch (EMI-505).
set -eu
fixture=$1
script=$2
out=$3
shift 3
runs=${MOTION_RUNS:-1}
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
app="$root/build/Prism.app"
motion="$(cd "$root" && swift build -c release --show-bin-path)/prism-motion"

rm -rf "$out"
mkdir -p "$out"
pid=""
trap '[ -n "$pid" ] && kill "$pid" 2>/dev/null || true' EXIT
dirs=""
k=1
while [ "$k" -le "$runs" ]; do
	dir=$out
	[ "$runs" -gt 1 ] && dir="$out/run-$k" && mkdir -p "$dir"
	open -g -n "$app" --args --fixture "$fixture" --appearance light --background --demo-script "$script" --motion-dir "$dir" "$@"
	pid=""
	for _ in 1 2 3 4 5 6 7 8 9 10; do
		sleep 0.5
		pid=$(pgrep -n -f "$app/Contents/MacOS/Prism" || true)
		[ -n "$pid" ] && break
	done
	[ -n "$pid" ] || { echo "Prism did not start" >&2; exit 1; }
	"$motion" record "$pid" "$dir"
	kill "$pid" 2>/dev/null || true
	# The next run's pgrep must not find this one still quitting.
	while kill -0 "$pid" 2>/dev/null; do sleep 0.2; done
	pid=""
	dirs="$dirs $dir"
	k=$((k + 1))
done
# shellcheck disable=SC2086 # one word per run's folder
"$motion" check $dirs

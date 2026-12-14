#!/bin/sh
# Plays every motion scenario once against the display's frame budget and prints each step's main-thread work
# (docs/motion.md, "Frame budget"). Exits 1 when any scenario fails. Usage: scripts/perf.sh [OUTDIR]
set -u
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/.." && pwd)
mock=$(cd "$root/../mock" && pwd)
out=${1:-$root/build/perf}
failed=""
for pair in sample:serve-fixture.json dismiss:serve-fixture.json arrive:serve-fixture-long.json composer:serve-fixture.json; do
	name=${pair%%:*}
	fixture=$mock/${pair#*:}
	echo "== $name"
	log=$(mktemp)
	"$here/motion.sh" "$fixture" "$here/motion-$name.json" "$out/$name" >"$log" 2>&1 || failed="$failed $name"
	grep -v '^recorded ' "$log"
	rm -f "$log"
	echo
done
if [ -n "$failed" ]; then echo "over budget or failing:$failed"; exit 1; fi
echo "every scenario within budget"

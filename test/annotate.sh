#!/bin/sh
# Prints a report as GitHub annotations, so results are visible without a login.
# Usage: annotate.sh TITLE FILE
[ -s "$2" ] || { echo "::error title=$1::kein Bericht"; exit 0; }
split -C 3000 -d "$2" "$2.part."
for f in "$2".part.*; do
	printf '::notice title=%s %s::' "$1" "${f##*.}"
	sed 's/%/%25/g; s/\r//g' "$f" | awk '{printf "%s%%0A", $0} END {print ""}'
done

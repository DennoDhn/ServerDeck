#!/bin/sh
# Installs from the source tree on a throwaway FreeBSD machine, the way the
# README describes it: install.sh fetches Go and builds.
# Usage: SD_DISPOSABLE=yes source.sh REPORT
set -u
if [ "${SD_DISPOSABLE:-}" != yes ] || [ "$(uname -s)" != FreeBSD ]; then echo "only for disposable FreeBSD test machines" >&2; exit 2; fi
report=$1
cd "$(dirname "$0")/../.." || exit 2
log=$(mktemp) || exit 2
start=$(date +%s)
stamp() { while read -r l; do echo "$(($(date +%s) - start)) s: $l"; done; }
openssl rand -hex 16 >"$log.pw"
# -f: without it, timeout(1) on FreeBSD waits for the daemons and kills them.
# shellcheck disable=SC2009
{ SERVERDECK_ADMIN=tester timeout -f 240 sh install.sh -y <"$log.pw" 2>&1; echo "Ende mit Code $?"; ps -axwwo pid,etime,time,wchan,command | grep -E 'go |pkg|compile|install' | cut -c1-160; } | stamp >"$log"
grep -q 'Ende mit Code 0' "$log"
rc=$?
{
	echo "SYSTEM $(freebsd-version -u)"
	tail -n 60 "$log"
	echo "Go: $(go version)"
	echo "Dauer mit Paketinstallation: $(($(date +%s) - start)) s, Paket go: $(pkg query '%sh' go 2>/dev/null), Reste in /var/tmp: $(find /var/tmp -maxdepth 1 -name 'serverdeck-build*' | wc -l | tr -d ' ')"
	serverdeck health
} >"$report" 2>&1
if [ $rc = 0 ] && serverdeck health && pkg delete -y go >/dev/null && service serverdeck restart && sleep 3 && serverdeck health; then
	echo "ERGEBNIS 1 bestanden, 0 fehlgeschlagen" >>"$report"
else
	echo "ERGEBNIS 0 bestanden, 1 fehlgeschlagen" >>"$report"
fi

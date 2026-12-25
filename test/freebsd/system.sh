#!/bin/sh
# System test on a throwaway FreeBSD machine. It installs, updates, rolls back
# and removes ServerDeck for real, so it must never run on a machine in use.
# Usage: SD_DISPOSABLE=yes system.sh ARCHIVES REPORT
set -u
# shellcheck disable=SC2015
[ "${SD_DISPOSABLE:-}" = yes ] && [ "$(uname -s)" = FreeBSD ] || { echo "only for disposable FreeBSD test machines" >&2; exit 2; }
dist=$1
report=$2
repo=$(cd "$(dirname "$0")/../.." && pwd)
t=$(mktemp -d) || exit 2
: >"$report"
failed=0
note() { printf '%s\n' "$*" | tee -a "$report"; }
ok() { # name command...
	_n=$1; shift
	if "$@" >"$t/out" 2>&1; then note "PASS $_n"; else
		note "FAIL $_n"
		tail -n 25 "$t/out" | sed 's/^/     /' | tee -a "$report"
		failed=$((failed + 1))
	fi
}
no() { ! "$@"; }
same() { [ "$1" = "$2" ] || { echo "got:  $1"; echo "want: $2"; return 1; }; }
has() { printf '%s' "$1" | grep -q -- "$2" || { echo "missing $2 in: $1"; return 1; }; }

ip=$(ifconfig "$(route -n get default | awk '/interface:/ {print $2}')" inet | awk '/inet / {print $2; exit}')
url=https://$ip:8443
ca=/usr/local/etc/serverdeck/tls/ca.crt
conf=/usr/local/etc/serverdeck/serverdeck.json
pw=$(openssl rand -hex 16)
cur=/usr/local/libexec/serverdeck
req() { curl -sS -m 90 --cacert "$ca" -b "$t/jar" -c "$t/jar" "$@"; }
code() { req -o /dev/null -w '%{http_code}' "$@"; }
login() {
	: >"$t/jar"
	csrf=$(req -H 'Content-Type: application/json' -d "{\"user\":\"tester\",\"password\":\"$pw\",\"code\":\"\"}" "$url/api/login" | sed -n 's/.*"csrf":"\([^"]*\)".*/\1/p')
	[ -n "$csrf" ]
}
post() { p=$1; shift; req -H "X-CSRF-Token: $csrf" -H 'Content-Type: application/json' -X POST "$@" "$url$p"; }
unpack() { mkdir -p "$t/$1" && tar -xzf "$dist/serverdeck-$1-freebsd-amd64.tar.gz" -C "$t/$1" --strip-components 1; }
sumof() { sha256 -q "$dist/serverdeck-$1-freebsd-amd64.tar.gz"; }
fp() { cat /etc/ssh/sshd_config /boot/loader.conf /etc/pf.conf /etc/sysctl.conf 2>/dev/null | sha256 -q; }
pidof() { pgrep -f "^$cur/current/serverdeck .* $1\$"; }
restarted() { i=0; while [ $i -lt 30 ]; do "$cur/current/serverdeck" health && return 0; i=$((i + 1)); sleep 1; done; return 1; }

note "SYSTEM $(freebsd-version -ku | tr '\n' ' ')$(uname -p), $(sysctl -n hw.ncpu) CPU, $(($(sysctl -n hw.physmem) / 1048576)) MB, $(sysctl -n hw.model)"
before=$(fp)
rc_before=$(sha256 -q /etc/rc.conf)
unpack 0.1.0

ok "Pruefmodus veraendert nichts" sh -c "sh '$t/0.1.0/install.sh' -c && [ ! -e /usr/local/libexec/serverdeck ] && [ ! -e /usr/local/etc/serverdeck ]"
ok "Installation" sh -c "printf '%s\n' '$pw' | SERVERDECK_ADMIN=tester sh '$t/0.1.0/install.sh' -y"
cp "$t/out" "$t/install.log"
# -f: without it, timeout(1) on FreeBSD waits for the daemons and kills them.
# shellcheck disable=SC2016
ok "Dienste halten die aufrufende Sitzung nicht offen" timeout -f 30 sh -c 'x=$(service serverdeck_helper restart; service serverdeck restart); echo "$x"'
ok "Dienst antwortet nach dem Neustart" restarted
ok "Webdienst und Helper laufen" sh -c 'service serverdeck status && service serverdeck_helper status'
ok "Webdienst laeuft nicht als root" same "$(ps -o user= -p "$(pidof serve)" | tr -d ' ')" serverdeck
ok "Helper laeuft als root" same "$(ps -o user= -p "$(pidof helper)" | tr -d ' ')" root
ok "HTTPS mit eigener CA" same "$(code "$url/api/health")" 200
ok "Startreihenfolge im System" sh -c "rcorder /etc/rc.d/* /usr/local/etc/rc.d/* 2>/dev/null | grep -A50 serverdeck_helper | grep -q 'rc.d/serverdeck\$'"
ok "SSH, Bootloader, Firewall und sysctl unveraendert" same "$(fp)" "$before"
ok "Private Schluessel nur fuer root und Dienst lesbar" sh -c 'stat -f "%Su:%Sg %Lp" /usr/local/etc/serverdeck/tls/ca.key | grep -qx "root:wheel 600" && stat -f "%Su:%Sg %Lp" /usr/local/etc/serverdeck/tls/server.key | grep -qx "root:serverdeck 640"'
ok "Dienst kann seine Konfiguration nicht aendern" no su -m serverdeck -c "test -w $conf"
ok "Helper-Socket fuer andere Benutzer gesperrt" no su -m nobody -c 'test -x /var/run/serverdeck'
ok "Lauscht nur auf der LAN-Adresse" same "$(sockstat -46l | awk '/serverdec/ {print $6}' | sort -u)" "$ip:8443"

ok "Ohne Anmeldung kein Zugriff" same "$(code "$url/api/system/live")" 401
ok "Anmeldung" login
live=$(req "$url/api/system/live"); sleep 3; live=$(req "$url/api/system/live")
static=$(req "$url/api/system/static")
note "LIVE $(printf '%s' "$live" | cut -c1-1500)"
note "STATIC $(printf '%s' "$static" | cut -c1-1200)"
ok "Netzwerkzaehler laufen" has "$live" '"rx_bytes":[1-9]'
ok "Systemdaten vollstaendig" has "$static" '"os":"FreeBSD"'
ok "Schreiben ohne CSRF-Token abgelehnt" same "$(code -X POST -d '{}' "$url/api/files/mkdir")" 403
ok "Fremder Hostname abgelehnt" no sh -c "[ \"\$(curl -s -o /dev/null -w '%{http_code}' --cacert $ca -H 'Host: evil.example' $url/api/health)\" = 200 ]"
ok "Prozessliste" has "$(req "$url/api/services/processes")" '"name":"[^"]*sshd'
note "UPDATES $(req "$url/api/system/updates" | cut -c1-400)"

# Files
echo 'port = 13000' >"$t/server.conf"
ok "Hochladen" has "$(req -H "X-CSRF-Token: $csrf" -T "$t/server.conf" "$url/api/files/upload?root=projekte&path=server.conf")" '{'
ok "Herunterladen unveraendert" same "$(req "$url/api/files/download?root=projekte&path=server.conf")" 'port = 13000'
ln -s /etc /var/db/serverdeck/projects/raus
ok "Symbolischer Link fuehrt nicht hinaus" no same "$(code "$url/api/files/download?root=projekte&path=raus/passwd")" 200
ok "Pfad mit .. abgelehnt" no same "$(code "$url/api/files/download?root=projekte&path=../state/users.json")" 200
rm /var/db/serverdeck/projects/raus

# A service of our own, next to the protected sshd
cat >/usr/local/etc/rc.d/sdtest <<'S'
#!/bin/sh
# PROVIDE: sdtest
. /etc/rc.subr
name=sdtest
rcvar=sdtest_enable
pidfile=/var/run/sdtest.pid
procname=/bin/sleep
command=/usr/sbin/daemon
command_args="-f -p $pidfile /bin/sleep 86400"
load_rc_config $name
run_rc_command "$1"
S
chmod 555 /usr/local/etc/rc.d/sdtest
sed -i '' 's|{ "name": "sshd", "label": "SSH-Zugang" }|{ "name": "sshd", "label": "SSH-Zugang" }, { "name": "sdtest", "label": "Test", "actions": ["start", "stop", "restart"] }|' "$conf"
own=$(sha256 -q "$conf")
ok "Neustart mit geaenderter Konfiguration" sh -c 'service serverdeck_helper restart && service serverdeck restart'
ok "Dienst antwortet wieder" restarted
login
post /api/confirm -d "{\"password\":\"$pw\"}" >/dev/null
ok "Dienst starten" has "$(post /api/services/sdtest/start)" '"state":"running"'
ok "Prozess des Dienstes existiert" pgrep -F /var/run/sdtest.pid
ok "Dienst stoppen" has "$(post /api/services/sdtest/stop)" '"state":"stopped"'
ok "SSH bleibt geschuetzt" has "$(post /api/services/sshd/stop)" not_permitted
ok "Nicht freigegebener Dienst abgelehnt" has "$(post /api/services/cron/stop)" not_permitted
ok "Status von sshd erkannt" has "$(req "$url/api/services/list")" '"name":"sshd"[^}]*"state":"running"'
ok "Nur fuer root lesbares Protokoll ueber den Helper" same "$(code "$url/api/diagnostics/log/auth")" 200
ok "Diagnosebericht als ZIP" same "$(code "$url/api/diagnostics/report?format=zip")" 200

ok "Sicherung" has "$(post /api/backup/create -d '{"set":"serverdeck"}')" '"id"'
ok "Sicherungen auflisten" sh -c "$cur/current/serverdeck backup list | grep -q serverdeck"

# Failure handling
kill -9 "$(pidof serve)"
sleep 14
ok "Neustart nach Absturz" restarted
ok "Zertifikat neu ausstellen" sh -c "$cur/current/serverdeck cert issue && service serverdeck restart"
ok "Neues Zertifikat wird angenommen" restarted

# Tests of the source tree, built on the runner, run natively
for b in "$repo"/build/fbtests/*.test; do
	[ -e "$b" ] || continue
	n=$(basename "$b" .test)
	cp "$b" "/tmp/sdt-$n"; chmod 755 "/tmp/sdt-$n"
	ok "Go-Test $n (nobody)" sh -c "cd '$repo/internal/$n' && su -m nobody -c 'env HOME=/tmp TMPDIR=/tmp /tmp/sdt-$n -test.v -test.timeout 100s'"
	if [ "$n" = sysinfo ]; then note "$(grep -E 'live:|static:|memory:|outdated:' "$t/out" | cut -c1-1500)"; fi
	note "     $(grep -c '^ *--- PASS' "$t/out") bestanden, $(grep -c '^ *--- SKIP' "$t/out") uebersprungen"
	[ "$n" != helper ] || ok "Go-Test helper (root)" "/tmp/sdt-$n" -test.v
done

# Resources
login
sleep 20 # let the start-up work settle
blocks() { procstat -r "$1" | awk '/block/ && /writ|out/ {print $NF}'; }
sample() { # label seconds
	w=$(pidof serve); h=$(pidof helper)
	c1=$(ps -o time= -p "$w"); hc1=$(ps -o time= -p "$h"); b1=$(blocks "$w")
	sleep "$2"
	note "MESSUNG $1: $2 s, Web RSS $(ps -o rss= -p "$w" | tr -d ' ') KB, Helper RSS $(ps -o rss= -p "$h" | tr -d ' ') KB, Web CPU $c1 ->$(ps -o time= -p "$w"), Helper CPU $hc1 ->$(ps -o time= -p "$h"), geschriebene Bloecke $b1 -> $(blocks "$w")"
}
sample "Leerlauf ohne Browser" 60
window() { while [ -e "$t/run" ]; do req --compressed -w '%{size_download} %{size_header}\n' -o /dev/null "$url/api/system/live"; sleep 5; done >>"$t/bytes.$1"; }
touch "$t/run"
window 1 & sample "1 Fenster, Abfrage alle 5 s" 45
window 2 & window 3 & window 4 & sample "4 Fenster, Abfrage alle 5 s" 45
rm "${t:?}/run"; wait
note "MESSUNG Antwortgroesse Live-Daten: $(cat "$t"/bytes.* | awk '{b+=$1; h+=$2; n++} END {printf "%d Abfragen, %.0f Bytes Inhalt, %.0f Bytes Kopf je Abfrage", n, b/n, h/n}')"
for i in 1 2 3; do login; done; sleep 5
sample "nach 3 Anmeldungen" 10
dd if=/dev/zero of="$t/big" bs=1m count=200 2>/dev/null
req -H "X-CSRF-Token: $csrf" -T "$t/big" -o /dev/null -w '     Hochladen 200 MB: %{http_code}, %{speed_upload} B/s\n' "$url/api/files/upload?root=projekte&path=big" | tee -a "$report"
sample "nach Upload von 200 MB" 5
rm -f /var/db/serverdeck/projects/big
note "MESSUNG Programmgroesse $(du -sk $cur | cut -f1) KB, Daten $(du -sk /var/db/serverdeck | cut -f1) KB, Protokolle $(du -sk /var/log/serverdeck | cut -f1) KB, davon Ereignisse $(wc -l </var/log/serverdeck/events.jsonl | tr -d ' ') Zeilen"

# Repeat, update, roll back
ok "Installation wiederholen" sh "$t/0.1.0/install.sh" -y
ok "Konfiguration blieb erhalten" same "$(sha256 -q "$conf")" "$own"
ok "Konto blieb erhalten" login
up=$cur/scripts/update.sh
ok "Falsche Pruefsumme wird abgelehnt" no sh "$up" -y -f "$dist/serverdeck-0.1.1-freebsd-amd64.tar.gz" -s "$(printf '%064d' 0)"
ok "Alte Version weiter aktiv" same "$($cur/current/serverdeck version)" 0.1.0
ok "Update auf 0.1.1" sh "$up" -y -f "$dist/serverdeck-0.1.1-freebsd-amd64.tar.gz" -s "$(sumof 0.1.1)"
login
ok "Neue Version antwortet" has "$(req "$url/api/session")" '"version":"0.1.1"'
ok "Defekte Version wird erkannt" no sh "$up" -y -f "$dist/serverdeck-0.1.2-freebsd-amd64.tar.gz" -s "$(sumof 0.1.2)"
ok "Automatisch zurueck auf 0.1.1" same "$($cur/current/serverdeck version)" 0.1.1
ok "0.1.1 antwortet nach dem Fehlschlag" restarted
ok "Manuell zurueck auf 0.1.0" sh "$up" -y -r
ok "0.1.0 antwortet" restarted
ok "Konfiguration nach Updates unveraendert" same "$(sha256 -q "$conf")" "$own"

# Remove
service sdtest onestop >/dev/null 2>&1; rm -f /usr/local/etc/rc.d/sdtest
ok "Deinstallation" sh "$cur/scripts/uninstall.sh" -y
ok "Daten bleiben erhalten" sh -c "[ -e $conf ] && [ -e /var/db/serverdeck/projects/server.conf ] && [ ! -e /usr/local/sbin/serverdeck ]"
ok "Keine Prozesse uebrig" no pgrep -f libexec/serverdeck
ok "Neuinstallation uebernimmt Daten" sh "$t/0.1.0/install.sh" -y
ok "Altes Konto funktioniert" login
ok "Vollstaendig entfernen" sh "$cur/scripts/uninstall.sh" -y -P
ok "Nichts bleibt zurueck" sh -c '! ls -d /usr/local/etc/serverdeck /var/db/serverdeck /var/log/serverdeck /usr/local/libexec/serverdeck /usr/local/etc/rc.d/serverdeck* /var/run/serverdeck* 2>/dev/null | grep . && ! pw usershow serverdeck'
ok "rc.conf wie vorher" same "$(sha256 -q /etc/rc.conf)" "$rc_before"
ok "SSH, Bootloader, Firewall und sysctl unveraendert (Ende)" same "$(fp)" "$before"

if [ $failed -gt 0 ]; then
	note "--- Installation"; note "$(tail -n 30 "$t/install.log")"
	note "--- Meldungen"; note "$(grep -h serverdeck /var/log/messages /var/log/daemon.log 2>/dev/null | tail -n 15)"
fi
note "ERGEBNIS $(grep -c '^PASS' "$report") bestanden, $failed fehlgeschlagen"
[ $failed = 0 ]

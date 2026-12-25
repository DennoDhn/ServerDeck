#!/bin/sh
# Installs ServerDeck on FreeBSD. Safe to run again: an existing configuration,
# accounts, certificates and data are kept.
set -eu
umask 022

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=scripts/common.sh
. "$here/scripts/common.sh"

usage() {
	cat <<'U'
Aufruf: ./install.sh [Optionen]
  -a ADRESSE   LAN-Adresse, auf der ServerDeck lauscht (sonst Vorschlag)
  -p PORT      Port (Vorgabe 8443)
  -n NAME      zusaetzlicher Hostname fuer das Zertifikat, mehrfach moeglich
  -b DATEI     vorhandenes Binary verwenden statt zu bauen
  -H           ohne privilegierten Helper installieren
  -c           nur pruefen und den Plan anzeigen, nichts veraendern
  -y           ohne Rueckfragen
U
}

addr='' port=8443 names='' binary='' helper=1 check=0
while getopts a:p:n:b:Hcyh o; do
	case $o in
	a) addr=$OPTARG ;;
	p) port=$OPTARG ;;
	n) names="$names $OPTARG" ;;
	b) binary=$OPTARG ;;
	H) helper=0 ;;
	c) check=1 ;;
	y) ASSUME_YES=1 ;;
	h) usage; exit 0 ;;
	*) usage >&2; exit 2 ;;
	esac
done
[ $check = 1 ] || need_root

step "Voraussetzungen"
need_freebsd
say "System:         FreeBSD $SD_OSVER ($SD_ARCH)"
[ "${SD_OSVER%%.*}" = 14 ] || warn "Getestet ist FreeBSD 14."
ram=$(($(sysctl -n hw.physmem) / 1048576))
say "Arbeitsspeicher: $ram MB"
[ "$ram" -ge 900 ] || die "Mindestens 1 GB Arbeitsspeicher noetig."
version=$(cat "$here/VERSION")
valid_version "$version" || die "VERSION ist ungueltig."

# A release archive ships the binary, a git checkout has to be built.
[ -n "$binary" ] || { [ -f "$here/bin/serverdeck" ] && binary=$here/bin/serverdeck; } || true
gopkg=''
if [ -z "$binary" ]; then
	if ! command -v go >/dev/null 2>&1; then
		gopkg=go
	fi
	need=1500
else
	[ -f "$binary" ] || die "Binary $binary nicht gefunden."
	need=200
fi
for d in /usr/local /var; do
	f=$(free_mb $d)
	say "Frei unter $d: $f MB"
	[ "$f" -ge $need ] || die "Unter $d werden mindestens $need MB freier Platz benoetigt."
done

if [ -e "$SD_CONF" ]; then
	say "Konfiguration:  $SD_CONF ist vorhanden und bleibt unveraendert"
else
	if [ -z "$addr" ]; then
		ifc=$(route -n get -inet default 2>/dev/null | awk '/interface:/ {print $2}')
		[ -n "$ifc" ] && addr=$(ifconfig "$ifc" inet | awk '/inet / {print $2; exit}')
	fi
	[ -n "$addr" ] || die "Keine LAN-Adresse erkannt. Bitte mit -a angeben."
	printf '%s' "$addr" | grep -Eq '^[0-9]{1,3}(\.[0-9]{1,3}){3}$' || die "$addr ist keine IPv4-Adresse."
	printf '%s' "$port" | grep -Eq '^[0-9]{1,5}$' || die "Port $port ist ungueltig."
	ifconfig | grep -q "inet $addr " || die "Die Adresse $addr gehoert keiner Schnittstelle dieses Servers."
	for n in $names; do
		printf '%s' "$n" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$' || die "Hostname $n ist ungueltig."
	done
	say "Adresse:        https://$addr:$port"
	if sockstat -4l -p "$port" | awk 'NR>1' | grep -q .; then die "Port $port ist bereits belegt."; fi
fi

step "Geplante Aenderungen"
if [ -n "$binary" ]; then
	say "- Binary $binary als Version $version nach $SD_LIBEXEC installieren"
else
	[ -z "$gopkg" ] || say "- Paket \"$gopkg\" installieren (nur zum Bauen, danach entfernbar)"
	say "- Version $version aus $here bauen und nach $SD_LIBEXEC installieren"
fi
pw usershow "$SD_USER" >/dev/null 2>&1 || say "- Benutzer und Gruppe \"$SD_USER\" ohne Anmeldung anlegen"
[ -e "$SD_CONF" ] || say "- Konfiguration $SD_CONF anlegen"
[ -e "$SD_ETC/tls/server.crt" ] || say "- Lokale Zertifizierungsstelle und Serverzertifikat in $SD_ETC/tls anlegen"
say "- Verzeichnisse $SD_DATA und $SD_LOG anlegen, falls sie fehlen"
say "- Startskripte nach $SD_RCD kopieren"
if [ $helper = 1 ]; then
	say "- In /etc/rc.conf eintragen: serverdeck_enable, serverdeck_helper_enable"
	say "  (der Helper laeuft als root und fuehrt nur freigegebene Aktionen aus)"
else
	say "- In /etc/rc.conf eintragen: serverdeck_enable (Helper bleibt aus)"
fi
say "- ServerDeck starten"
say "Nicht veraendert werden SSH, Bootloader, Firewall und Netzwerk."
[ $check = 0 ] || exit 0
confirm "Fortfahren?" || die "Abgebrochen, es wurde nichts veraendert."

if [ -z "$binary" ]; then
	step "Bauen"
	[ -z "$gopkg" ] || pkg install -y "$gopkg"
	work=$(mktemp -d /var/tmp/serverdeck-build.XXXXXX)
	trap 'chmod -R u+w "${work:?}" 2>/dev/null; rm -rf "${work:?}"' EXIT
	(cd "$here" && env CGO_ENABLED=0 GOFLAGS=-mod=readonly GOPATH="$work/go" GOCACHE="$work/cache" GOTMPDIR="$work" \
		go build -trimpath -ldflags "-s -w -X github.com/DennoDhn/ServerDeck/internal/app.Version=$version" -o "$work/serverdeck" ./cmd/serverdeck)
	binary=$work/serverdeck
fi
built=$("$binary" version) || die "Das Binary laesst sich nicht ausfuehren."
[ "$built" = "$version" ] || die "Das Binary meldet Version $built, erwartet wird $version."

step "Benutzer und Verzeichnisse"
if ! pw usershow "$SD_USER" >/dev/null 2>&1; then
	pw groupshow "$SD_USER" >/dev/null 2>&1 || pw groupadd "$SD_USER"
	pw useradd "$SD_USER" -g "$SD_USER" -d /nonexistent -s /usr/sbin/nologin -c "ServerDeck"
fi
[ "$(id -u "$SD_USER")" != 0 ] || die "Der Benutzer $SD_USER darf nicht root sein."
install -d -o root -g wheel -m 755 "$SD_ETC"
install -d -o root -g wheel -m 755 "$SD_ETC/tls"
# The parent belongs to root, so the service cannot swap its own directories.
install -d -o root -g "$SD_USER" -m 750 "$SD_DATA"
for d in state versions backups; do install -d -o "$SD_USER" -g "$SD_USER" -m 700 "$SD_DATA/$d"; done
install -d -o "$SD_USER" -g "$SD_USER" -m 770 "$SD_DATA/projects"
install -d -o "$SD_USER" -g "$SD_USER" -m 750 "$SD_LOG"

step "Programm"
was=$(current_version)
install_version "$binary" "$version"
activate "$version"
ln -sfn "$SD_BIN" /usr/local/sbin/serverdeck
for s in serverdeck serverdeck_helper; do install -o root -g wheel -m 555 "$here/rc.d/$s" "$SD_RCD/$s"; done
install -d -o root -g wheel -m 755 "$SD_LIBEXEC/scripts"
install -o root -g wheel -m 444 "$here/scripts/common.sh" "$SD_LIBEXEC/scripts/common.sh"
for s in update uninstall; do install -o root -g wheel -m 555 "$here/scripts/$s.sh" "$SD_LIBEXEC/scripts/$s.sh"; done
say "Version $version installiert${was:+ (vorher $was)}"

step "Konfiguration"
if [ ! -e "$SD_CONF" ]; then
	hosts="\"$addr\""
	for n in $names; do hosts="$hosts, \"$n\""; done
	short=$(hostname -s)
	if printf '%s' "$short" | grep -Eq '^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$'; then hosts="$hosts, \"$short\""; fi
	tmp=$(mktemp "$SD_ETC/.serverdeck.json.XXXXXX")
	sed -e "s|@LISTEN@|$addr:$port|" -e "s|@HOSTS@|$hosts|" -e "s|@ADDR@|$addr|" "$here/examples/serverdeck.json.in" >"$tmp"
	chown "root:$SD_USER" "$tmp"
	chmod 640 "$tmp"
	mv "$tmp" "$SD_CONF"
fi
"$SD_BIN" -config "$SD_CONF" config check
# Certificates from elsewhere (tls.ca empty) are left alone.
if grep -q "$SD_ETC/tls/ca.crt" "$SD_CONF"; then
	if [ ! -e "$SD_ETC/tls/server.crt" ]; then
		"$SD_BIN" -config "$SD_CONF" cert issue
	else
		"$SD_BIN" -config "$SD_CONF" cert show
	fi
fi

step "Konto"
if [ -z "$("$SD_BIN" -config "$SD_CONF" user list)" ]; then
	if [ -n "${SERVERDECK_ADMIN:-}" ] && [ ! -t 0 ]; then
		"$SD_BIN" -config "$SD_CONF" user add "$SERVERDECK_ADMIN" -role admin -password-stdin
	elif [ -t 0 ]; then
		printf 'Name fuer das erste Administratorkonto (Kleinbuchstaben): '
		read -r admin
		until "$SD_BIN" -config "$SD_CONF" user add "$admin" -role admin; do
			printf 'Bitte erneut. Name: '
			read -r admin || die "Kein Konto angelegt."
		done
	else
		warn "Noch kein Konto vorhanden. Anlegen mit: serverdeck user add NAME"
	fi
else
	say "Vorhandene Konten bleiben unveraendert."
fi

step "Dienste"
sysrc serverdeck_enable=YES >/dev/null
if [ $helper = 1 ]; then
	sysrc serverdeck_helper_enable=YES >/dev/null
	service serverdeck_helper restart || { diagnose; die "Der Helper startet nicht."; }
elif service serverdeck_helper onestatus >/dev/null 2>&1; then
	service serverdeck_helper onestop
	sysrc serverdeck_helper_enable=NO >/dev/null
fi
service serverdeck restart || { diagnose; die "Der Webdienst startet nicht."; }
wait_healthy || { diagnose; die "Die Installation ist unvollstaendig."; }

step "Fertig"
url=$(sed -n 's/.*"listen": *\["\([^"]*\)".*/\1/p' "$SD_CONF")
say "ServerDeck $version laeuft: https://$url"
say ""
say "iPhone vorbereiten (einmalig):"
say "  1. In Safari https://$url/ca.crt oeffnen, Warnung uebergehen, Profil laden."
say "  2. Einstellungen > Allgemein > VPN und Geraeteverwaltung: Profil installieren."
say "     Der SHA-256-Fingerabdruck muss mit dem oben angezeigten uebereinstimmen."
say "  3. Einstellungen > Allgemein > Info > Zertifikatsvertrauenseinstellungen: einschalten."
say "  4. https://$url oeffnen, Teilen > Zum Home-Bildschirm."

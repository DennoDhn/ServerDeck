#!/bin/sh
# Updates ServerDeck to a published release, or rolls back. Runs only when a
# person starts it. Never installs anything from a branch.
set -eu
umask 022

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=scripts/common.sh
. "$here/common.sh"

usage() {
	cat <<'U'
Aufruf: update.sh [Optionen]
  -l            verfuegbare Version anzeigen, nichts veraendern
  -t VERSION    bestimmte Version installieren (Vorgabe: neueste)
  -f ARCHIV     lokales Release-Archiv verwenden
  -s SHA256     erwartete Pruefsumme des Archivs (Pflicht bei -f)
  -r            zur vorherigen Version zurueckkehren
  -y            ohne Rueckfragen
U
}

list=0 target='' archive='' sum='' back=0
while getopts lt:f:s:ryh o; do
	case $o in
	l) list=1 ;;
	t) target=${OPTARG#v} ;;
	f) archive=$OPTARG ;;
	s) sum=$OPTARG ;;
	r) back=1 ;;
	y) ASSUME_YES=1 ;;
	h) usage; exit 0 ;;
	*) usage >&2; exit 2 ;;
	esac
done
need_freebsd
[ $list = 1 ] || need_root
old=$(current_version)
[ -n "$old" ] || die "ServerDeck ist nicht installiert."

restart_all() {
	if [ "$(sysrc -qn serverdeck_helper_enable 2>/dev/null)" = YES ]; then service serverdeck_helper restart || return 1; fi
	service serverdeck restart && wait_healthy
}

if [ $back = 1 ]; then
	prev=$(cat "$SD_LIBEXEC/previous" 2>/dev/null) || die "Es gibt keine vorherige Version."
	valid_version "$prev" || die "Der Eintrag zur vorherigen Version ist ungueltig."
	[ -x "$SD_LIBEXEC/$prev/serverdeck" ] || die "Version $prev ist nicht mehr vorhanden."
	"$SD_LIBEXEC/$prev/serverdeck" -config "$SD_CONF" config check || die "Version $prev versteht die jetzige Konfiguration nicht."
	confirm "Von $old zu $prev zurueckkehren?" || die "Abgebrochen."
	activate "$prev"
	printf '%s\n' "$old" >"$SD_LIBEXEC/previous"
	restart_all || { diagnose; die "Version $prev antwortet nicht."; }
	say "ServerDeck $prev ist aktiv."
	exit 0
fi

work=$(mktemp -d /var/tmp/serverdeck-update.XXXXXX)
trap 'rm -rf "${work:?}"' EXIT

if [ -z "$archive" ]; then
	if [ -z "$target" ]; then
		fetch -q -T 20 -o "$work/latest" "https://api.github.com/repos/$SD_REPO/releases/latest" || die "Keine veroeffentlichte Version gefunden oder GitHub nicht erreichbar."
		target=$(tr ',' '\n' <"$work/latest" | sed -n 's/.*"tag_name": *"v\([^"]*\)".*/\1/p' | head -n 1)
	fi
	valid_version "$target" || die "Ungueltige Version: $target"
	say "Installiert: $old, verfuegbar: $target"
	[ $list = 0 ] || exit 0
	[ "$target" != "$old" ] || { say "Nichts zu tun."; exit 0; }
	name=serverdeck-$target-freebsd-$SD_GOARCH.tar.gz
	base=https://github.com/$SD_REPO/releases/download/v$target
	step "Herunterladen"
	fetch -q -T 60 -o "$work/$name" "$base/$name"
	fetch -q -T 20 -o "$work/SHA256SUMS" "$base/SHA256SUMS"
	archive=$work/$name
	sum=$(awk -v n="$name" '$2 == n || $2 == "*" n {print $1}' "$work/SHA256SUMS")
fi
printf '%s' "$sum" | grep -Eq '^[0-9a-f]{64}$' || die "Es fehlt eine gueltige SHA-256-Pruefsumme."
[ "$(sha256 -q "$archive")" = "$sum" ] || die "Die Pruefsumme stimmt nicht. Es wurde nichts veraendert."
say "Pruefsumme stimmt: $sum"

mkdir "$work/new"
tar -xzf "$archive" -C "$work/new" --strip-components 1 --no-same-owner --no-same-permissions
new=$(cat "$work/new/VERSION")
valid_version "$new" || die "Das Archiv enthaelt keine gueltige Version."
[ -z "$target" ] || [ "$new" = "$target" ] || die "Das Archiv enthaelt Version $new statt $target."
[ "$new" != "$old" ] || die "Version $new ist bereits aktiv."
nb=$work/new/bin/serverdeck
[ "$("$nb" version)" = "$new" ] || die "Das neue Binary laeuft auf diesem System nicht."
"$nb" -config "$SD_CONF" config check || die "Die neue Version versteht die vorhandene Konfiguration nicht. Es wurde nichts veraendert."
[ "$(free_mb /usr/local)" -ge 100 ] || die "Unter /usr/local ist zu wenig Platz."

step "Geplante Aenderungen"
say "- Konfiguration und ServerDeck-Daten sichern"
say "- Von $old auf $new wechseln, Dienste neu starten und pruefen"
say "- Bei einem Fehler automatisch zu $old zurueckkehren"
confirm "Fortfahren?" || die "Abgebrochen, es wurde nichts veraendert."

step "Sichern"
"$SD_BIN" -config "$SD_CONF" backup create
install -d -o root -g wheel -m 700 "$SD_LIBEXEC/$old/rc.d" "$SD_LIBEXEC/$old/scripts"
cp -p "$SD_RCD/serverdeck" "$SD_RCD/serverdeck_helper" "$SD_LIBEXEC/$old/rc.d/"
cp -p "$SD_LIBEXEC"/scripts/*.sh "$SD_LIBEXEC/$old/scripts/"

put() { # directory with rc.d and scripts
	for s in serverdeck serverdeck_helper; do install -o root -g wheel -m 555 "$1/rc.d/$s" "$SD_RCD/$s"; done
	# -S replaces the file by renaming, so the running copy of this script is safe.
	for s in common update uninstall; do install -S -o root -g wheel -m 555 "$1/scripts/$s.sh" "$SD_LIBEXEC/scripts/$s.sh"; done
}

step "Wechseln"
install_version "$nb" "$new"
put "$work/new"
activate "$new"
if restart_all; then
	printf '%s\n' "$old" >"$SD_LIBEXEC/previous"
	# Keep the active and the previous version, remove older ones.
	for d in "$SD_LIBEXEC"/*/; do
		v=$(basename "$d")
		if valid_version "$v" && [ "$v" != "$new" ] && [ "$v" != "$old" ]; then rm -rf "/usr/local/libexec/serverdeck/${v:?}"; fi
	done
	say "ServerDeck $new ist aktiv. Zurueck geht es mit: $SD_LIBEXEC/scripts/update.sh -r"
	exit 0
fi
diagnose
warn "Version $new antwortet nicht. Rueckkehr zu $old."
activate "$old"
put "$SD_LIBEXEC/$old"
rm -rf "/usr/local/libexec/serverdeck/${new:?}"
restart_all || die "Auch $old antwortet nicht. Siehe TROUBLESHOOTING.md."
die "Das Update wurde zurueckgenommen, $old laeuft wieder."

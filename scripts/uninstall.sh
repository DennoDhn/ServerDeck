#!/bin/sh
# Removes ServerDeck. Data and configuration stay unless -P is given.
set -eu

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=scripts/common.sh
. "$here/common.sh"

purge=0
while getopts Pyh o; do
	case $o in
	P) purge=1 ;;
	y) ASSUME_YES=1 ;;
	*) say "Aufruf: uninstall.sh [-P] [-y]   -P loescht auch Konfiguration, Konten, Verlauf, Sicherungen und Protokolle"; exit 2 ;;
	esac
done
need_root
need_freebsd

step "Geplante Aenderungen"
say "- Dienste serverdeck und serverdeck_helper stoppen und aus /etc/rc.conf entfernen"
say "- $SD_LIBEXEC, /usr/local/sbin/serverdeck und die Startskripte loeschen"
if [ $purge = 1 ]; then
	say "- ENDGUELTIG loeschen: $SD_ETC, $SD_DATA, $SD_LOG und den Benutzer $SD_USER"
	if [ -d "$SD_DATA/projects" ] && [ -n "$(ls -A "$SD_DATA/projects")" ]; then
		warn "$SD_DATA/projects enthaelt Dateien. Sie werden mitgeloescht."
	fi
else
	say "- Erhalten bleiben: $SD_ETC, $SD_DATA, $SD_LOG und der Benutzer $SD_USER"
fi
confirm "Fortfahren?" || die "Abgebrochen, es wurde nichts veraendert."

for s in serverdeck serverdeck_helper; do
	if [ -x "$SD_RCD/$s" ] && service "$s" onestatus >/dev/null 2>&1; then service "$s" onestop; fi
	for v in enable config nice runas; do
		if sysrc -qn "${s}_$v" >/dev/null 2>&1; then sysrc -qx "${s}_$v" || true; fi
	done
done
# Fixed paths on purpose: nothing here depends on a variable being set.
rm -f /usr/local/etc/rc.d/serverdeck /usr/local/etc/rc.d/serverdeck_helper /usr/local/sbin/serverdeck
rm -f /var/run/serverdeck.pid /var/run/serverdeck_helper.pid
rm -rf /var/run/serverdeck /usr/local/libexec/serverdeck
if [ $purge = 1 ]; then
	rm -rf /usr/local/etc/serverdeck /var/db/serverdeck /var/log/serverdeck
	if pw usershow "$SD_USER" >/dev/null 2>&1; then pw userdel "$SD_USER"; fi
	if pw groupshow "$SD_USER" >/dev/null 2>&1; then pw groupdel "$SD_USER"; fi
fi
say "ServerDeck wurde entfernt."
say "Das CA-Profil auf dem iPhone loeschst du unter Einstellungen > Allgemein > VPN und Geraeteverwaltung."

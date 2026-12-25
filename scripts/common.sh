# Shared by install.sh, update.sh and uninstall.sh. Sourced, not executed.
# shellcheck shell=sh disable=SC2034

SD_LIBEXEC=/usr/local/libexec/serverdeck
SD_ETC=/usr/local/etc/serverdeck
SD_CONF=$SD_ETC/serverdeck.json
SD_DATA=/var/db/serverdeck
SD_LOG=/var/log/serverdeck
SD_RCD=/usr/local/etc/rc.d
SD_USER=serverdeck
SD_BIN=$SD_LIBEXEC/current/serverdeck
SD_REPO=DennoDhn/ServerDeck

say() { printf '%s\n' "$*"; }
step() { printf '\n==> %s\n' "$*"; }
warn() { printf 'WARNUNG: %s\n' "$*" >&2; }
die() { printf 'FEHLER: %s\n' "$*" >&2; exit 1; }

confirm() { # question
	[ "${ASSUME_YES:-0}" = 1 ] && return 0
	[ -t 0 ] || die "Keine Eingabe moeglich. Mit -y wird ohne Rueckfrage fortgefahren."
	printf '%s [j/N] ' "$1"
	read -r _a || return 1
	case $_a in j | J | ja | Ja | y | Y) return 0 ;; esac
	return 1
}

need_root() { [ "$(id -u)" = 0 ] || die "Bitte als root ausfuehren (su - oder sudo)."; }

need_freebsd() {
	[ "$(uname -s)" = FreeBSD ] || die "Dieses Skript laeuft nur unter FreeBSD."
	SD_OSVER=$(freebsd-version -u)
	case $SD_OSVER in
	14.* | 15.*) ;;
	*) die "FreeBSD $SD_OSVER wird nicht unterstuetzt (noetig: 14 oder 15)." ;;
	esac
	SD_ARCH=$(uname -p)
	case $SD_ARCH in
	amd64) SD_GOARCH=amd64 ;;
	aarch64) SD_GOARCH=arm64 ;;
	*) die "Architektur $SD_ARCH wird nicht unterstuetzt." ;;
	esac
}

free_mb() { df -m "$1" | awk 'NR==2 {print $4}'; }

valid_version() { printf '%s' "$1" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$'; }

# install_version SOURCE_BINARY VERSION: puts a binary next to older versions.
install_version() {
	install -d -o root -g wheel -m 755 "$SD_LIBEXEC" "$SD_LIBEXEC/$2"
	install -o root -g wheel -m 555 "$1" "$SD_LIBEXEC/$2/serverdeck.new"
	mv -f "$SD_LIBEXEC/$2/serverdeck.new" "$SD_LIBEXEC/$2/serverdeck"
}

# activate VERSION: switches the "current" link in one atomic rename.
activate() {
	ln -sfn "$1" "$SD_LIBEXEC/current.new"
	mv -fh "$SD_LIBEXEC/current.new" "$SD_LIBEXEC/current"
}

current_version() { readlink "$SD_LIBEXEC/current" 2>/dev/null || true; }

wait_healthy() {
	_i=0
	while [ $_i -lt 30 ]; do
		"$SD_BIN" -config "$SD_CONF" health >/dev/null 2>&1 && return 0
		_i=$((_i + 1))
		sleep 1
	done
	return 1
}

diagnose() {
	warn "ServerDeck antwortet nicht. Diagnose:"
	{
		service serverdeck_helper onestatus
		service serverdeck onestatus
		"$SD_BIN" -config "$SD_CONF" config check
		"$SD_BIN" -config "$SD_CONF" health
		sockstat -46l | grep -i serverdeck
		grep serverdeck /var/log/messages /var/log/daemon.log 2>/dev/null | tail -n 20
		tail -n 5 "$SD_LOG/events.jsonl"
	} 2>&1 | sed 's/^/    /' >&2
	say "Weitere Hilfe: TROUBLESHOOTING.md" >&2
}

# ServerDeck

Verwaltet einen FreeBSD-Server vom iPhone aus. ServerDeck läuft auf dem Server selbst, ist nur im eigenen Netz erreichbar und braucht weder Cloud noch laufende Kosten.

[Projektseite](https://dennodhn.github.io/ServerDeck/) · [Demo mit Beispieldaten](https://dennodhn.github.io/ServerDeck/demo/) · [Installation](INSTALLATION.md)

<img src="docs/img/uebersicht-hell.png" width="260" alt="Übersicht auf dem iPhone, Beispieldaten"> <img src="docs/img/uebersicht-dunkel.png" width="260" alt="Dieselbe Ansicht im dunklen Design">

> **Vorabversion 0.1.0.** Auf FreeBSD in einer virtuellen Maschine geprüft, auf echter Hardware und einem echten iPhone noch nicht. Der genaue Stand steht in [TESTING.md](TESTING.md).

## Funktionen

- **Übersicht:** CPU, Arbeitsspeicher, Swap, Temperatur, Netzwerk, Datenträger, Pakete und ausstehende Aktualisierungen
- **Dienste und Prozesse:** Status sehen, freigegebene Dienste starten, stoppen, neu starten
- **Dateien:** hochladen, bearbeiten, suchen, frühere Fassungen wiederherstellen, nur in freigegebenen Verzeichnissen
- **Abläufe:** Anleitungen von ChatGPT oder Claude als Checkliste abarbeiten, Ausgaben zuordnen, Protokoll exportieren
- **Diagnose:** Protokolle filtern, Bericht als ZIP mit maskierten Zugangsdaten
- **Sicherungen:** von Hand oder nach Zeitplan, mit Prüfsummen, einzeln wiederherstellbar

ServerDeck führt keine frei eingegebenen Befehle aus. Dafür bleibt deine SSH-App zuständig.

## Schnellstart

Auf dem Server, als root per SSH. `COMMIT` ist der Stand, den du geprüft hast:

```sh
pkg install git
cd /var/tmp
git clone https://github.com/DennoDhn/ServerDeck.git && cd ServerDeck
git checkout COMMIT
sh install.sh -c     # prüft und zeigt den Plan, verändert nichts
sh install.sh        # installiert
```

Danach auf dem iPhone die angezeigte Adresse mit `/ca.crt` öffnen, das Profil installieren und ihm vertrauen. Jeder Schritt steht in der [Installationsanleitung](INSTALLATION.md), auch Update, Rückkehr zur alten Version und Entfernen.

Richte **kein Portforwarding** ein. Unterwegs hilft ein VPN ins Heimnetz.

## Dokumentation

| | |
|---|---|
| [INSTALLATION.md](INSTALLATION.md) | Installieren, einrichten, aktualisieren, entfernen |
| [TROUBLESHOOTING.md](TROUBLESHOOTING.md) | Fehler finden |
| [ARCHITECTURE.md](ARCHITECTURE.md) | Aufbau und Entscheidungen |
| [SECURITY.md](SECURITY.md) | Bedrohungsmodell und Grenzen |
| [TESTING.md](TESTING.md) | Was wie geprüft ist, Messwerte, offene Punkte |
| [docs/MODULES.md](docs/MODULES.md) | Eigene Module |
| [ROADMAP.md](ROADMAP.md) · [CHANGELOG.md](CHANGELOG.md) | Ausblick und Änderungen |

## Entwickeln

Go 1.26 oder neuer, für die Browsertests zusätzlich Node.

```sh
go test ./...
npm ci --prefix test/e2e && npx --prefix test/e2e playwright install chromium webkit
node test/e2e/run.cjs
```

## Lizenz

[BSD-2-Clause](LICENSE)

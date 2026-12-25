# Architektur

ServerDeck ist ein statisches Go-Programm. Es läuft als zwei Prozesse und bringt die Weboberfläche mit.

```mermaid
flowchart LR
  iPhone["Safari / Web-App"] -- "HTTPS, nur privates Netz" --> Web["serve<br>Benutzer serverdeck"]
  Web -- "os.Root" --> Dateien["Freigegebene Verzeichnisse"]
  Web -- "Unix-Socket, 5 feste Aufträge" --> Helper["helper<br>root"]
  Helper --> OS["service(8), /var/log, freebsd-update"]
  Conf["serverdeck.json<br>gehört root"] --> Web
  Conf --> Helper
```

## Entscheidungen

| Entscheidung | Grund | Verworfen |
|---|---|---|
| Go, ein statisches Binary | keine Laufzeitumgebung auf 32 GB eMMC, kompiliert für FreeBSD ohne C-Compiler, ausgereiftes TLS und HTTP in der Standardbibliothek, `os.Root` gegen Pfadausbruch | Node und Python (Laufzeit, viele Pakete), Rust (dünnere Standardbibliothek, längerer Bau auf dem N4200) |
| Zwei Prozesse | ein Fehler im Webdienst gibt noch kein root | Webdienst als root, `sudo`/`doas` mit freien Argumenten |
| Dateien statt Datenbank | wenige Datensätze, mit jedem Editor lesbar, leicht zu sichern, keine Schreiblast im Leerlauf | SQLite, MariaDB |
| Oberfläche ohne Framework und ohne Buildschritt | 1.100 Zeilen JavaScript, nichts zu aktualisieren, strikte CSP | React, Vue |
| Eigene lokale CA | vertrauenswürdiges HTTPS ohne öffentliche Domain und ohne Cloud | selbstsigniertes Zertifikat (keine PWA), Let's Encrypt (braucht Domain) |
| Konfiguration nur als root-Datei | wer die Oberfläche übernimmt, kann sich keine weiteren Rechte geben | Einstellungen in der Oberfläche |
| Keine Befehlsausführung | die Ausführung bleibt in der SSH-App mit ihrer eigenen Anmeldung | Web-Terminal |
| Protokolle ohne Hintergrundprozess | gelesen wird nur bei Aufruf | Log-Sammler |

Direkte Abhängigkeiten: `golang.org/x/crypto` (Argon2id), `golang.org/x/sys` (sysctl), `golang.org/x/term` (Passworteingabe), `github.com/pquerna/otp` (Einmalcode).

## Aufbau

| Pfad | Aufgabe |
|---|---|
| `cmd/serverdeck` | Befehlszeile, gibt root-Rechte ab, bevor Daten angefasst werden |
| `internal/app` | verbindet alles, registriert Module, liefert die Oberfläche aus |
| `internal/httpx` | jede Anfrage: Hostname, Herkunft, Sitzung, CSRF, Rolle, Bestätigung, Größe, Rate |
| `internal/auth` | Konten, Argon2id, Einmalcode, Sitzungen, Sperre nach Fehlversuchen |
| `internal/config` | strenges Einlesen und Prüfen der Konfiguration, Liste kritischer Dienste |
| `internal/helper` | root-Prozess, sein Protokoll und die Prüfung der Gegenstelle |
| `internal/sysinfo` | Messwerte über sysctl, statfs, Routing-Socket, `ps`, `pkg` |
| `internal/files` | Dateizugriff, Versionen vor jeder Änderung |
| `internal/workflow` | Anleitungen in Schritte zerlegen, Fortschritt, Export |
| `internal/diag` | Protokolle lesen, filtern, maskieren, Bericht |
| `internal/backup` | Archive mit Prüfsummen, Zeitplan, Aufbewahrung |
| `internal/tlsca` | lokale Zertifizierungsstelle |
| `internal/update` | fragt auf Knopfdruck die neueste Version ab, installiert nichts |
| `web` | Oberfläche, wird ins Binary eingebettet |
| `rc.d`, `scripts`, `install.sh` | FreeBSD-Anbindung, Installation, Update, Rückkehr, Entfernen |
| `demo`, `docs` | öffentliche Projektseite und Demo |

Der Vertrag für eigene Module steht in [docs/MODULES.md](docs/MODULES.md).

## Weg einer Anfrage

1. Verbindungen von außerhalb der erlaubten Netze werden vor TLS getrennt.
2. Der Host-Header muss in `hostnames` stehen, das verhindert DNS-Rebinding.
3. `Origin` und `Sec-Fetch-Site` müssen passen.
4. Rate-Limit je Adresse.
5. Sitzung, Rolle, CSRF-Token und bei Eingriffen die Passwortbestätigung der letzten fünf Minuten.
6. Das Modul prüft die Eingaben und arbeitet.
7. Unerwartete Fehler erscheinen beim Benutzer nur mit einer Kennung. Die Einzelheiten stehen im Ereignisprotokoll.

Jede Route muss bei der Registrierung eine Rolle nennen, sonst startet der Dienst nicht. Ein Test vergleicht alle Routen mit einer ausgeschriebenen Rechtetabelle.

## Daten

| Daten | Ort | Grenze |
|---|---|---|
| Konten | `state/users.json` | |
| Abläufe | `state/workflows/*.json` | |
| Dateiversionen | `versions/` | `versions_mb`, `versions_per_file` |
| Sicherungen | `backups/*.tar.gz` | `keep`, `max_total_mb` |
| Ereignisse | `/var/log/serverdeck/events.jsonl` | 5 Dateien zu 1 MB |
| Sitzungen | nur im Arbeitsspeicher | enden beim Neustart |

Geschrieben wird immer über eine neue Datei, `fsync` und Umbenennen. Im Leerlauf schreibt ServerDeck nichts.

## Web-App

Der Service Worker speichert nur die Oberfläche. Antworten der API werden weder von ihm noch vom HTTP-Cache behalten, und `localStorage` bleibt leer. Eine neue Version wird vollständig geladen und erst nach Zustimmung aktiv, damit kein offener Text verloren geht. Fällt die Verbindung aus, bleibt der Bildschirm stehen, wird als veraltet gekennzeichnet und verbindet sich mit wachsendem Abstand neu. Läuft die Sitzung ab, liegt die Anmeldung über der Seite, ein ungespeicherter Text bleibt erhalten.

Grenzen durch iOS: Uploads laufen nur, solange die App im Vordergrund ist. Die Installation geht nur über Safari und „Zum Home-Bildschirm“. iOS kann gespeicherte Oberflächen nach längerer Nichtnutzung verwerfen, dann werden sie neu geladen. Benötigt wird iOS 17.5 (`light-dark()` in CSS).

## Linux

Linux-Code gibt es nur für Entwicklung und Browsertests. Die Oberfläche kennzeichnet ein solches System. Produktiv wird nur FreeBSD unterstützt.

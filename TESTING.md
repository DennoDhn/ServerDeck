# Testbericht

Stand: Version 0.1.0 vor der Veröffentlichung, Dezember 2026.

## Was die Stufen bedeuten

| Stufe | Bedeutung |
|---|---|
| **Implementiert** | Code ist da |
| **Automatisch getestet** | Unit- und Integrationstests, Linux |
| **Referenzumgebung** | FreeBSD in einer virtuellen Maschine (amd64, 4 CPU, 4 GB, UFS) oder eine Browser-Engine ohne echtes Gerät |
| **Echte Hardware** | CSL Narrow Box mit N4200, echtes iPhone |

Ein bestandener Linux-Test zählt hier nie als FreeBSD-Test.

## Ergebnisse

| Bereich | Automatisch getestet (Linux) | Referenzumgebung | Echte Hardware |
|---|---|---|---|
| Anmeldung, Sperre, Einmalcode, Sitzungen, CSRF, Rollen je Route | ja | FreeBSD 14.5 und 15.1 | offen |
| Dateien: Pfadausbruch, symbolische Links, Konflikte, Versionen | ja, mit Fuzzing | FreeBSD 14.5 und 15.1 | offen |
| Helper: Gegenstelle, Rechte, gesperrte Dienste | ja | FreeBSD 14.5 und 15.1, als root | offen |
| Systemdaten: CPU, RAM, Swap, Dateisysteme, Netz, Datenträger, Pakete | Auswertung | FreeBSD 14.5 und 15.1 | offen |
| Temperatur | nein | nein, die VM hat keinen Sensor | offen |
| Dienste starten und stoppen | mit Platzhalter | FreeBSD 14.5 und 15.1, eigener Testdienst | offen |
| Protokolle, Maskierung, Bericht | ja | FreeBSD 14.5 und 15.1 | offen |
| Sicherung und Wiederherstellung | ja | FreeBSD 14.5 und 15.1 | offen |
| Zertifikate, HTTPS | ja | FreeBSD 14.5 und 15.1 mit curl | offen, besonders iOS |
| Installation, Wiederholung, Entfernen | nur Syntaxprüfung | FreeBSD 14.5 und 15.1 | offen |
| Update, automatische und manuelle Rückkehr | nur Syntaxprüfung | FreeBSD 14.5 und 15.1, mit lokalem Archiv | offen |
| Download eines Releases von GitHub | nein | nein, es gibt noch kein Release | offen |
| Bau auf dem Server | nein | FreeBSD 14.5 | offen |
| Neustart nach Absturz | nein | FreeBSD 14.5 und 15.1 | offen |
| Start beim Hochfahren | nein | nur Reihenfolge mit `rcorder`, kein Neustart der VM | offen |
| Oberfläche in fünf Größen, hell und dunkel | nein | Chromium und WebKit | offen |
| Unterbrochene Verbindung, abgelaufene Sitzung | nein | Chromium und WebKit | offen |
| Web-App: Offline-Hülle, Cache, Update | nein | Chromium und WebKit | offen |
| Projektseite und Demo | nein | Chromium und WebKit | nicht nötig |
| arm64 | nur Übersetzung | nein | offen |

In der FreeBSD-VM bestehen je Version 75 von 75 Prüfungen, darunter alle Go-Tests, dort nativ ausgeführt. WebKit ist die Engine von Safari, unter Linux aber nicht Safari auf iOS. Die Browsertests simulieren an einer Stelle Antworten, weil es unter Linux kein `service(8)` gibt: bei der Bestätigung einer Dienstaktion. Der echte Weg wird in der FreeBSD-VM geprüft, dort ohne Browser.

## Fehler, die erst FreeBSD und WebKit gezeigt haben

- Die Netzwerkzähler standen auf 0. Das `syscall`-Paket von Go liest die Struktur von FreeBSD 8. ServerDeck wertet sie jetzt selbst aus.
- Die Dienste hielten nach dem Start die Ausgabe der aufrufenden Sitzung offen. Eine Installation über eine Pipe wäre dadurch nie zu Ende gegangen. `daemon -f` behebt das, ein eigener Test prüft es.
- `service -e` schreibt für jede unvollständige rc.conf-Variable eine Warnung ins Systemprotokoll. ServerDeck fragt jetzt nur noch nach Änderungen.
- WebKit zeigte beim ersten Besuch den Hinweis auf eine neue Version, und er verdeckte die Schaltfläche „Speichern“.

## Ressourcen

Gemessen am 25. Dezember 2026 in mehreren Läufen unter FreeBSD 14.5 und 15.1 in einer VM auf GitHub-Runnern (AMD EPYC, 4 virtuelle CPUs, 4 GB). **Der N4200 ist deutlich langsamer.** Die CPU-Werte lassen sich nicht übertragen, die Speicherwerte annähernd.

| Messung | Ergebnis | Budget |
|---|---|---|
| Arbeitsspeicher im Leerlauf nach Anmeldung | Webdienst 35 bis 54 MB je nach Lauf, Helper 13 MB | zusammen 80 MB |
| nach vier Anmeldungen und 200-MB-Upload | Webdienst 36 bis 54 MB, Helper 13 MB | zusammen 100 MB |
| CPU-Zeit im Leerlauf | 0,00 s in 60 s | unter 0,1 % |
| CPU-Zeit mit einem Fenster | 0,02 s in 45 s | unter 1 % |
| CPU-Zeit mit vier Fenstern | 0,07 bis 0,09 s in 45 s | unter 2 % |
| Geschriebene Blöcke im Leerlauf und bei Anzeige | 0 | 0 |
| Datenverkehr je Fenster | 1,7 KB alle 5 s ohne TLS-Anteil, rund 1,2 MB je Stunde | 5 MB je Stunde |
| Programmgröße je Version | 9,6 MB | 15 MB |
| Ereignisprotokoll | höchstens 5 MB | 5 MB |

Der Arbeitsspeicher ist der RSS-Wert aus `ps`. Beide Prozesse teilen sich die Programmseiten, die Summe ist daher eher zu hoch. Die Schwankung beträgt etwa so viel wie der Speicher einer Passwortprüfung (19 MB), den FreeBSD vermutlich erst bei Bedarf zurückholt. Ein Fenster im Hintergrund fragt nichts ab. Swap wurde nicht benutzt.

## Sicherheitsprüfungen

gitleaks über den ganzen Verlauf, `govulncheck`, `staticcheck`, `go vet`, Race Detector und shellcheck laufen bei jeder Änderung. Alle Farbpaare erreichen den berechneten Kontrast von WCAG AA. Eine unabhängige Prüfung oder ein Penetrationstest fand nicht statt.

## Offene Prüfungen auf echter Hardware

**Server**

- [ ] `sh install.sh -c`, danach Installation
- [ ] `reboot`, danach sind beide Dienste da und die App antwortet
- [ ] Temperatur nach `kldload coretemp`, Vergleich mit `sysctl dev.cpu.0.temperature`
- [ ] Datenträger: Name und Partitionen des eMMC
- [ ] Netzwerk: Übertragungsrate während eines Kopiervorgangs
- [ ] Verbrauch auf dem N4200: `ps -o rss,time -U serverdeck` im Leerlauf und mit offener App
- [ ] Dauer einer Anmeldung, erwartet unter einer Sekunde
- [ ] Spielserver und ServerDeck gleichzeitig unter Last

**iPhone**

- [ ] Profil installieren und vertrauen, Seite ohne Warnung. Offen ist, ob iOS die Namensbeschränkung der Zertifizierungsstelle annimmt. Falls nicht, gibt es unter [Troubleshooting](TROUBLESHOOTING.md) einen Weg mit eigenem Zertifikat.
- [ ] Zum Home-Bildschirm hinzufügen, Start ohne Browserleiste
- [ ] Hoch- und Querformat, Dynamic Island, Home-Anzeige, Tastatur im Editor
- [ ] Passwortmanager und Einmalcode aus der Passwörter-App
- [ ] Upload aus der Dateien-App, Download in die Dateien-App
- [ ] Wechsel zwischen WLAN und Mobilfunk mit VPN, App nach Stunden wieder öffnen
- [ ] VoiceOver durch Übersicht und Dienste

## Selbst ausführen

```sh
go test -race ./...
node test/e2e/run.cjs                      # BROWSER=webkit für WebKit
node test/e2e/demo.cjs
sh test/freebsd/build.sh                   # Archive und native Tests bauen
SD_DISPOSABLE=yes sh test/freebsd/system.sh "$PWD/build/dist" /tmp/bericht.txt
```

Der letzte Befehl installiert und löscht ServerDeck wirklich. Er gehört nur auf eine Wegwerf-Maschine, nie auf deinen Server.

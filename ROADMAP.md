# Ausblick

Hier stehen Vorhaben, keine Zusagen. Ein Modul entsteht erst, wenn es einen konkreten Einsatz und einen Server zum Prüfen gibt. In der Oberfläche erscheint nichts davon.

## Vor Version 1.0

- Abnahme auf der CSL Narrow Box und einem echten iPhone, siehe offene Punkte in [TESTING.md](TESTING.md)
- Einmalige Wiederherstellungscodes für den Einmalcode
- Passkeys als zweiter Faktor, sobald die Anmeldung mit lokaler Zertifizierungsstelle auf iOS geprüft ist
- Sicherungen auf ein zweites Ziel, etwa einen USB-Datenträger

## Module mit absehbarem Nutzen

| Modul | Auslöser | Offene Frage |
|---|---|---|
| Spielserver, darunter Metin2 | sobald der Server auf der Box läuft | Startskripte als rc.d-Dienste reichen für Start, Stopp und Protokolle schon heute |
| Datenbank | sobald MariaDB in Betrieb ist | Sicherung über `mariadb-dump` mit eigenem Konto, Auftrag im Helper oder eigener Dienst |
| Verlauf der Messwerte | wenn eine Fehlersuche ihn braucht | Speicher als Ringpuffer, damit der eMMC geschont wird |
| Linux-Server | wenn ein zweiter Server dazukommt | Dienste über systemd, eigener Helper |

## Nicht vorgesehen

Zugriff aus dem Internet, ein Web-Terminal, automatische Updates und ein Cloudkonto. Unterwegs ist ein VPN ins Heimnetz der richtige Weg.

# Fehlerdiagnose

Alles hier läuft per SSH als root. Die ersten drei Befehle klären die meisten Fälle:

```sh
service serverdeck status; service serverdeck_helper status
serverdeck config check
serverdeck health
```

Meldungen beim Start stehen im Systemprotokoll: `grep serverdeck /var/log/messages /var/log/daemon.log | tail`. Das eigene Ereignisprotokoll ist `/var/log/serverdeck/events.jsonl`.

| Beobachtung | Ursache und Lösung |
|---|---|
| Safari: „Server nicht gefunden“ | iPhone im falschen WLAN, Gastnetz oder VPN, oder die LAN-Adresse hat sich geändert. `ifconfig` mit `listen` in der Konfiguration vergleichen. |
| Neue LAN-Adresse | `listen` und `hostnames` anpassen, `serverdeck cert issue -new-ca`, beide Dienste neu starten, auf dem iPhone das alte Profil entfernen und das neue laden. Besser: Adresse im Router fest vergeben. |
| Safari: „Verbindung ist nicht privat“ | Profil nicht installiert oder Schritt „Zertifikatsvertrauenseinstellungen“ fehlt. Auch die Uhrzeit von Server und iPhone prüfen. |
| iOS nimmt das Profil nicht an oder warnt trotz Vertrauen | Zertifikat aus einer eigenen CA verwenden: `tls.cert` und `tls.key` darauf zeigen lassen, `tls.ca` leer lassen, beide Dienste neu starten. Bitte melde den Fall mit iOS-Version als Issue. |
| `x509: certificate has expired` | Der Helper erneuert 30 Tage vor Ablauf. Ohne Helper: `serverdeck cert issue && service serverdeck restart`. Das Profil auf dem iPhone bleibt gültig. |
| „Unbekannter Hostname“ | Der aufgerufene Name fehlt in `hostnames`. Ergänzen, `serverdeck cert issue -new-ca`, beide Dienste neu starten und das neue Profil auf dem iPhone laden. Die alte Zertifizierungsstelle darf für neue Namen absichtlich nicht unterschreiben. |
| Dienst startet nicht, `config check` meldet einen Fehler | Die Meldung nennt Feld und Grund. Unbekannte Felder sind absichtlich ein Fehler, damit Tippfehler auffallen. |
| Helper startet nicht: „must belong to root“ | `chown root:serverdeck /usr/local/etc/serverdeck/serverdeck.json && chmod 640 /usr/local/etc/serverdeck/serverdeck.json`, das Verzeichnis gehört `root:wheel` mit `755`. |
| Passwort vergessen | `serverdeck user passwd NAME` |
| Einmalcode verloren | `serverdeck user totp-off NAME` |
| „Zu viele Fehlversuche“ | Die Sperre endet nach einigen Minuten von selbst, `service serverdeck restart` hebt sie sofort auf. |
| Datei lässt sich nicht speichern | Dem Benutzer `serverdeck` fehlen Dateirechte: `su -m serverdeck -c 'test -w /pfad/datei' \|\| echo gesperrt`. Oder das Verzeichnis ist mit `"writable": false` freigegeben. |
| „Zu wenig freier Speicherplatz“ | ServerDeck hält `limits.min_free_mb` frei. Alte Sicherungen in der App löschen oder den Wert anpassen. |
| Temperatur fehlt | `kldload coretemp`, dauerhaft mit `sysrc kld_list+=coretemp`. ServerDeck lädt keine Kernelmodule. |
| Paketaktualisierungen „nicht verfügbar“ | Der Paketkatalog fehlt noch: einmal `pkg update` als root. |
| Update fehlgeschlagen | Das Skript kehrt selbst zurück. Danach `update.sh -r` oder `install.sh` mit der gewünschten Version. |

## Diagnosebericht weitergeben

In der App unter „Diagnose“ den Bericht als ZIP oder JSON laden. Passwörter, Tokens, Schlüssel und ähnliche Werte werden vorher maskiert. Die Maskierung erkennt bekannte Muster, keine beliebigen Geheimnisse. Lies den Bericht durch, bevor du ihn weitergibst.

## Ganz ohne ServerDeck

Fällt ServerDeck aus, laufen Spielserver, Datenbank und SSH unverändert weiter. `service serverdeck stop` und `service serverdeck_helper stop` schalten es vollständig ab.

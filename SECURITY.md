# Sicherheit

## Schwachstelle melden

Bitte nicht als öffentliches Issue, sondern über [Security › Report a vulnerability](https://github.com/DennoDhn/ServerDeck/security/advisories/new). Unterstützt wird die jeweils neueste Version.

## Voraussetzungen

Das Konzept geht davon aus, dass

- der Server nur im Heimnetz oder per VPN erreichbar ist und kein Portforwarding eingerichtet wird,
- niemand Unbefugtes root auf dem Server oder das entsperrte iPhone hat,
- der Quelltext öffentlich ist. Keine Schutzmaßnahme beruht darauf, dass etwas geheim bleibt außer Passwörtern, Schlüsseln und Sitzungen.

## Vertrauensgrenzen

| Grenze | Was sie trennt | Wie |
|---|---|---|
| Browser → Webdienst | jede Eingabe gilt als feindlich | TLS, erlaubte Netze und Hostnamen, Sitzung, CSRF, Rolle, Prüfung jedes Felds |
| Webdienst → Helper | der Webdienst gilt für den Helper als übernehmbar | Unix-Socket nur für die Dienstgruppe, UID der Gegenstelle vom Kernel, fünf feste Aufträge, eigene Prüfung gegen die Konfiguration |
| Webdienst → Dateien | freigegebene Verzeichnisse gegen den Rest | `os.Root`, Dateirechte des Benutzers `serverdeck`, gesperrte Systempfade |
| root → Konfiguration | wer Rechte vergeben darf | Datei gehört root. Die Oberfläche kann sie nicht ändern, der Helper verweigert eine Datei, die andere ändern könnten |

## Bedrohungen und Maßnahmen

| Bedrohung | Maßnahme |
|---|---|
| Passwort raten | Argon2id, mindestens 12 Zeichen, fünf Versuche in fünf Minuten je Adresse und 50 insgesamt, optionaler Einmalcode, der nur einmal gilt |
| Sitzung stehlen | Cookie mit `__Host-`, `Secure`, `HttpOnly` und `SameSite=Strict`; endet nach 30 Minuten ohne Nutzung und spätestens nach 12 Stunden; einzeln beendbar; ein neues Passwort beendet alle anderen |
| Übernommene Sitzung | Eingriffe verlangen das Passwort erneut, die Bestätigung gilt fünf Minuten. Eine frische Anmeldung zählt als Bestätigung |
| CSRF und DNS-Rebinding | Token je Sitzung, Prüfung von `Origin` und `Sec-Fetch-Site`, Liste erlaubter Hostnamen |
| XSS | Oberfläche setzt nur Text, nie HTML; CSP ohne `unsafe-inline` und `unsafe-eval`; Downloads immer als Anhang |
| Pfadausbruch, symbolische Links | Zugriff über `os.Root` (`openat` je Pfadteil), Links werden angezeigt und nie verfolgt, `..` abgelehnt |
| Überschreiben | nur mit passender Prüfsumme des bekannten Stands; alter Inhalt wird vorher gesichert; Ersetzen in einem Schritt |
| Command Injection | keine Shell; feste Programme mit festen Argumenten; Dienstnamen müssen in der Konfiguration stehen |
| Aussperren | `sshd`, Netzwerk, Firewall und weitere sind fest gesperrt, auch wenn die Konfiguration sie freigibt |
| Volllaufender Speicher | Grenzen für Uploads, Anfragen, Versionen, Sicherungen und Protokolle; ein Mindestrest bleibt frei |
| Geheimnisse in Berichten | Maskierung vor dem Export; unbekannte Muster können durchrutschen, die Oberfläche weist darauf hin |
| Mitlesen im Netz | TLS 1.2 oder neuer, ohne TLS startet der Dienst nur auf Loopback |
| Gefälschtes Zertifikat | CA nur auf dem Server, Schlüssel nur für root, Namensbeschränkung auf den eigenen Server |
| Manipuliertes Update | nur auf Befehl, nur Releases, SHA-256, Herkunftsnachweis über GitHub Attestations; Prüfsumme und Archiv liegen allerdings am selben Ort, siehe unten |
| Verwundbare Abhängigkeit | vier direkte Module, `govulncheck` bei jeder Änderung und wöchentlich, Actions auf Commits festgelegt |
| Zugangsdaten im Repository | gitleaks über den ganzen Verlauf bei jeder Änderung |

## Protokolliert wird

Anmeldungen, Fehlversuche, Sperren, verweigerte Zugriffe, Dateiänderungen, Dienstaktionen, Sicherungen, Wiederherstellungen und Kontoänderungen, jeweils mit Zeit, Konto und Adresse. Passwörter, Dateiinhalte und unbekannte Benutzernamen nicht. Dienstaktionen schreibt der Helper zusätzlich ins Systemprotokoll, das der Webdienst nicht ändern kann.

## Bekannte Grenzen

- Wer den Webdienst übernimmt, kann alles, was der Benutzer `serverdeck` darf: freigegebene Dateien ändern, freigegebene Dienste schalten, das eigene Ereignisprotokoll verändern und die Sicherungen löschen. Lade wichtige Sicherungen herunter.
- Schreibrechte auf ein Startskript, das root ausführt, sind so viel wert wie root. Gib solche Verzeichnisse nicht schreibbar frei.
- `ps` zeigt dem Webdienst die Prozesse aller Benutzer, solange `security.bsd.see_other_uids` auf 1 steht.
- Die SHA-256-Datei schützt vor Übertragungsfehlern, nicht vor einem übernommenen GitHub-Konto. Dagegen hilft `gh attestation verify` nur, wenn der Angreifer keine eigenen Releases bauen kann.
- Die Sperre nach Fehlversuchen gilt auch für dich, wenn jemand in deinem Netz sie auslöst. SSH bleibt davon unberührt.
- Es gab keine unabhängige Sicherheitsprüfung.

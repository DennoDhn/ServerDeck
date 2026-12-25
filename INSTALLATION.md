# Installation

ServerDeck wird per SSH auf dem FreeBSD-Server installiert. Das geht vollständig vom iPhone aus, zum Beispiel mit Termius, Blink oder Prompt.

## Voraussetzungen

| | |
|---|---|
| System | FreeBSD 14 oder 15, amd64 oder arm64. Welche Version wie getestet ist, steht in [TESTING.md](TESTING.md). |
| Arbeitsspeicher | mindestens 1 GB |
| Freier Platz | 200 MB mit fertigem Release, 1,5 GB beim Bauen auf dem Server |
| Netzwerk | feste LAN-Adresse (im Router reservieren), kein Portforwarding |
| Rechte | root, über `su -` oder `sudo` |
| iPhone | iOS 17.5 oder neuer |

## 1. Quelltext holen

Prüfe vor der Installation, was du installierst, und merke dir Version oder Commit.

**Weg A: veröffentlichtes Release.** Enthält das fertige Programm, der Server braucht kein Go. Diesen Weg gibt es, sobald unter [Releases](https://github.com/DennoDhn/ServerDeck/releases) eine Version steht.

```sh
su -
V=0.1.0
cd /var/tmp
fetch https://github.com/DennoDhn/ServerDeck/releases/download/v$V/serverdeck-$V-freebsd-amd64.tar.gz
fetch https://github.com/DennoDhn/ServerDeck/releases/download/v$V/SHA256SUMS
sha256 -q serverdeck-$V-freebsd-amd64.tar.gz
grep amd64 SHA256SUMS
tar -xzf serverdeck-$V-freebsd-amd64.tar.gz
cd serverdeck-$V-freebsd-amd64
```

Beide Prüfsummen müssen gleich sein. Wer `gh` auf einem anderen Rechner hat, kann zusätzlich die Herkunft prüfen: `gh attestation verify DATEI --repo DennoDhn/ServerDeck`.

**Weg B: aus dem Quelltext.** Ersetze `COMMIT` durch den vollständigen Commit, den du geprüft hast.

```sh
su -
pkg install git
cd /var/tmp
git clone https://github.com/DennoDhn/ServerDeck.git
cd ServerDeck
git checkout COMMIT
```

`install.sh` baut das Programm dann auf dem Server und installiert dafür bei Bedarf das Paket `go`. Danach kannst du es mit `pkg delete go && pkg autoremove` wieder entfernen. Der Bau dauert auf einem N4200 einige Minuten.

## 2. Prüfen, ohne etwas zu verändern

```sh
sh install.sh -c
```

Das Skript zeigt System, Speicher, Platz, erkannte LAN-Adresse und jede geplante Änderung.

## 3. Installieren

```sh
sh install.sh
```

Nützliche Optionen:

| Option | Bedeutung |
|---|---|
| `-a 192.168.178.20` | LAN-Adresse, falls die Erkennung nicht passt |
| `-p 8443` | Port |
| `-n server.fritz.box` | weiterer Name im Zertifikat, mehrfach möglich |
| `-H` | ohne privilegierten Helper: nur Anzeige und Dateien, keine Dienstaktionen |
| `-y` | ohne Rückfragen |

Du legst dabei Name und Passwort des ersten Kontos fest. Es gibt kein Standardpasswort. Das Skript nennt am Ende die Adresse und den SHA-256-Fingerabdruck der Zertifizierungsstelle. Lass die SSH-Sitzung für den nächsten Schritt offen.

Nicht verändert werden SSH, Bootloader, Firewall und Netzwerk. Ein erneuter Aufruf behält Konfiguration, Konten, Zertifikate und Daten.

## 4. iPhone einrichten

1. In **Safari** `https://DEINE-ADRESSE:8443/ca.crt` öffnen. Die Warnung ist hier erwartet, denn das iPhone kennt die Zertifizierungsstelle noch nicht. „Details einblenden“, dann „diese Website besuchen“ und das Laden des Profils erlauben.
2. **Einstellungen › Allgemein › VPN und Geräteverwaltung**: Profil öffnen, unter „Weitere Details“ den **SHA-256-Fingerabdruck mit der Ausgabe in SSH vergleichen**, dann installieren. Stimmt er nicht, brich ab.
3. **Einstellungen › Allgemein › Info › Zertifikatsvertrauenseinstellungen**: ServerDeck einschalten.
4. `https://DEINE-ADRESSE:8443` öffnen. Es darf keine Warnung mehr erscheinen.
5. **Teilen › Zum Home-Bildschirm**. Danach in der App unter „Konto“ den Einmalcode einschalten.

Die Zertifizierungsstelle liegt nur auf deinem Server und darf nur für die Namen und Adressen deines Servers unterschreiben. Ein fremder Server lässt sich damit nicht vortäuschen.

## 5. Einrichten

Die Konfiguration liegt in `/usr/local/etc/serverdeck/serverdeck.json`. Nur root kann sie ändern, absichtlich nicht die Weboberfläche. Ein vollständiges Beispiel mit Spielserver, Datenbank, eigener Sicherung und Zeitplan ist [examples/spielserver.json](examples/spielserver.json).

```sh
ee /usr/local/etc/serverdeck/serverdeck.json
serverdeck config check
service serverdeck_helper restart
service serverdeck restart
```

**Verzeichnis freigeben.** Unter `roots` eintragen und dem Dienstbenutzer nur die nötigen Rechte geben, zum Beispiel über eine Gruppe:

```sh
pw groupmod spiel -m serverdeck
chmod -R g+rwX /srv/game
```

**Dienst freigeben.** Unter `services` mit `actions` eintragen. Ohne `actions` wird nur der Status angezeigt. Kritische Dienste wie `sshd` lassen sich nie aus der Oberfläche steuern.

**Weitere Konten.** `serverdeck user add NAME -role viewer` (nur lesen), `operator` (arbeiten) oder `admin`.

## Aktualisieren

```sh
/usr/local/libexec/serverdeck/scripts/update.sh -l   # nur nachsehen
/usr/local/libexec/serverdeck/scripts/update.sh      # neueste Version
/usr/local/libexec/serverdeck/scripts/update.sh -r   # zurück zur vorherigen
```

Das Skript prüft Prüfsumme und Verträglichkeit, sichert Konfiguration und Daten, wechselt die Version und fragt den Dienst ab. Antwortet er nicht, stellt es die alte Version selbst wieder her. Es installiert nur veröffentlichte Releases, nie einen Branch.

Wer aus dem Quelltext installiert hat, holt einen geprüften neuen Commit und führt `sh install.sh` erneut aus.

## Entfernen

```sh
/usr/local/libexec/serverdeck/scripts/uninstall.sh      # Daten bleiben
/usr/local/libexec/serverdeck/scripts/uninstall.sh -P   # alles löschen
```

`-P` löscht auch `/var/db/serverdeck/projects` samt Inhalt. Eigene freigegebene Verzeichnisse an anderer Stelle bleiben unberührt. Zum Schluss auf dem iPhone das Profil entfernen.

## Was wo liegt

| Pfad | Inhalt |
|---|---|
| `/usr/local/libexec/serverdeck/` | Programmversionen, `current` zeigt auf die aktive |
| `/usr/local/etc/serverdeck/` | Konfiguration und Zertifikate |
| `/usr/local/etc/rc.d/serverdeck`, `serverdeck_helper` | Startskripte |
| `/var/db/serverdeck/` | Konten, Abläufe, Dateiversionen, Sicherungen |
| `/var/log/serverdeck/` | Ereignisprotokoll, höchstens 5 MB |

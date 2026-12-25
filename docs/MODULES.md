# Eigene Module

Ein Modul ist ein Go-Paket unter `internal/`, das seine Routen registriert:

```go
type Module interface {
	Routes(s *httpx.Server, prefix string)
}
```

Eingetragen wird es in `internal/app/app.go` mit Kennung, Anzeigename und Wert. Daraus entstehen der Pfad `/api/KENNUNG`, der Eintrag in der Navigation und der Schalter `"modules": {"KENNUNG": false}` in der Konfiguration.

```go
a.add("monitoring", "Überwachung", &monitoring.Module{Info: a.Info})
```

## Eine Route

```go
func (m *Module) Routes(s *httpx.Server, prefix string) {
	s.Handle("GET "+prefix+"/state", httpx.Opt{Role: auth.Viewer}, func(c *httpx.Ctx) (any, error) {
		return m.state(), nil
	})
	s.Handle("POST "+prefix+"/reset", httpx.Opt{Role: auth.Operator, Confirm: true}, func(c *httpx.Ctx) (any, error) {
		var in struct{ Name string }
		if err := c.JSON(&in); err != nil {
			return nil, err
		}
		if !known(in.Name) {
			return nil, httpx.BadRequest("Unbekannter Name.")
		}
		c.Audit("monitoring.reset", in.Name, nil)
		return map[string]bool{"ok": true}, m.reset(in.Name)
	})
}
```

`httpx` erledigt Sitzung, Rolle, CSRF, Bestätigung, Größenbegrenzung und Fehlerausgabe. Eine Route ohne gültige Rolle verhindert den Start.

## Regeln

1. **Rechte klein halten.** Module laufen als `serverdeck`. Braucht eines root, bekommt der Helper einen eigenen, fest umrissenen Auftrag ohne freie Pfade, Befehle oder Argumente. Er prüft ihn selbst gegen die Konfiguration.
2. **Neue Einstellungen** kommen in `internal/config`, samt Prüfung und Test. Unbekannte Felder bleiben ein Fehler.
3. **Dateien** nur über `internal/files` oder `os.Root`.
4. **Eingriffe** brauchen mindestens `Operator`, bei Unterbrechungen oder Datenverlust `Confirm`, und immer `c.Audit`.
5. **Text, der den Server verlässt**, läuft durch `diag.Redact`.
6. **Kein Hintergrundprozess** ohne messbaren Nutzen. Daten entstehen beim Aufruf.
7. **Fehlende Werte** werden als fehlend gemeldet, nie als 0.

## Oberfläche

Eine Datei `web/js/views/KENNUNG.js` exportiert eine Funktion `view(el, args)` und wird in `web/js/app.js` unter `views` und `icons` eingetragen. Sie darf eine Aufräumfunktion zurückgeben. Bausteine wie `load`, `panel`, `button` und `confirm` stehen in `web/js/ui.js`. HTML aus Zeichenketten gibt es nicht, `h()` setzt immer Text.

Danach `demo/api.js` um Beispieldaten ergänzen und `sh scripts/demo.sh` ausführen.

## Prüfungen

Die Rechtetabelle in `internal/app/app_test.go` muss jede neue Route nennen, sonst schlägt der Test fehl. Dazu kommen ein Eintrag in `test/e2e/run.cjs` und bei Zugriff auf FreeBSD einer in `test/freebsd/system.sh`.

Welche Module geplant sind und warum es sie noch nicht gibt, steht in der [ROADMAP](../ROADMAP.md).

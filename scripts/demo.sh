#!/bin/sh
# Builds docs/demo from the real interface plus sample data. CI checks that the
# result is committed, so the demo cannot drift from the application.
set -eu
cd "$(dirname "$0")/.."
rm -rf docs/demo
mkdir -p docs/demo
cp -R web/js web/icons web/app.css docs/demo/
cp demo/api.js docs/demo/js/api.js
awk '
/rel="manifest"/ { next }
/<title>/ { print "<title>ServerDeck – Demo mit Beispieldaten</title>"
	print "<meta http-equiv=\"Content-Security-Policy\" content=\"default-src '"'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'none'; form-action 'none'; base-uri 'none'"'\">"; next }
/<\/head>/ { print "<link rel=\"stylesheet\" href=\"demo.css\">" }
{ print }
/<body>/ { t = "Demo mit erfundenen Beispieldaten"
	print "<div class=\"demo-bar\"><span id=\"demo-note\" data-text=\"" t "\">" t "</span> <a href=\"../\">Zum Projekt</a></div>" }
' web/index.html >docs/demo/index.html
cp demo/demo.css docs/demo/demo.css

#!/bin/sh
# Builds what system.sh needs: three release archives (the last one does not
# start) and the Go tests as FreeBSD binaries.
set -eu
cd "$(dirname "$0")/../.."
[ ! -e build ] || { echo "build/ exists" >&2; exit 1; }
mkdir -p build/dist build/fbtests build/src
export ARCHS=amd64 SOURCE_DATE_EPOCH=1700000000
for v in 0.1.0 0.1.1 0.1.2; do
	mkdir "build/src/$v"
	git archive HEAD | tar -x -C "build/src/$v"
	echo $v >"build/src/$v/VERSION"
	if [ $v = 0.1.2 ]; then
		sed -i 's/return a.Run(ctx)/_ = a; return errors.New("broken on purpose")/' "build/src/$v/cmd/serverdeck/main.go"
		grep -q 'broken on purpose' "build/src/$v/cmd/serverdeck/main.go"
	fi
	sh "build/src/$v/scripts/release.sh" $v >/dev/null
	cp "build/src/$v"/dist/*.tar.gz build/dist/
done
for p in internal/*/; do
	ls "$p"*_test.go >/dev/null 2>&1 || continue
	GOOS=freebsd GOARCH=amd64 CGO_ENABLED=0 go test -c -o "build/fbtests/$(basename "$p").test" "./$p"
done
ls -l build/dist build/fbtests

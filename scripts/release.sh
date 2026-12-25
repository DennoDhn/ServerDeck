#!/bin/sh
# Builds release archives into the empty directory dist/. Reproducible: same
# commit, same Go version, same bytes.
set -eu
cd "$(dirname "$0")/.."
version=${1:-$(cat VERSION)}
[ "$version" = "$(cat VERSION)" ] || { echo "VERSION und Tag stimmen nicht ueberein" >&2; exit 1; }
[ ! -e dist ] || { echo "dist/ existiert bereits, bitte zuerst entfernen" >&2; exit 1; }
epoch=${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct)}
build=$(mktemp -d)
trap 'rm -rf "${build:?}"' EXIT
mkdir dist
for arch in ${ARCHS:-amd64 arm64}; do
	n=serverdeck-$version-freebsd-$arch
	mkdir -p "$build/$n/bin" "$build/$n/scripts"
	CGO_ENABLED=0 GOOS=freebsd GOARCH=$arch go build -trimpath -buildvcs=false \
		-ldflags "-s -w -X github.com/DennoDhn/ServerDeck/internal/app.Version=$version" -o "$build/$n/bin/serverdeck" ./cmd/serverdeck
	cp -R install.sh VERSION LICENSE README.md INSTALLATION.md TROUBLESHOOTING.md CHANGELOG.md rc.d examples "$build/$n/"
	cp scripts/common.sh scripts/update.sh scripts/uninstall.sh "$build/$n/scripts/"
	tar --sort=name --owner=0 --group=0 --numeric-owner --mtime="@$epoch" -C "$build" -cf - "$n" | gzip -9n >"dist/$n.tar.gz"
done
(cd dist && sha256sum -- *.tar.gz >SHA256SUMS && cat SHA256SUMS)

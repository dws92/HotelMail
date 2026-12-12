#!/usr/bin/env bash
# Baut alle Release-Dateien nach out/:  scripts/release.sh v1.2.3
#   hotelmail_<os>_<arch>[.exe]   für automatische Updates
#   hotelmail-<system>.zip        zum Herunterladen (mit Demo und LIESMICH)
#   SHA256SUMS                    Prüfsummen, erste Zeile "hotelmail <version>"
# Signiert wird danach mit:  go run ./cmd/hotelmail-sign sign out/SHA256SUMS
set -euo pipefail
VERSION="${1:?Version fehlt, z. B. v1.2.3}"
if [[ ! "$VERSION" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
  echo "Version muss die Form v1.2.3 haben (keine Vorabversionen): $VERSION" >&2
  exit 1
fi
OUT=out
rm -rf "$OUT" && mkdir -p "$OUT/zip"
go run ./scripts/notices   # Lizenzliste passend zu go.mod (wird ins Programm eingebettet)
LDFLAGS="-s -w -X hotelmail/internal/version.Version=$VERSION"

# os arch zip-name
targets=(
  "windows amd64 windows"
  "darwin  arm64 mac-apple-silicon"
  "darwin  amd64 mac-intel"
  "linux   amd64 linux"
  "linux   arm64 linux-arm64"
)
for t in "${targets[@]}"; do
  read -r os arch name <<<"$t"
  ext=""; [[ $os == windows ]] && ext=".exe"
  echo "baue $os/$arch"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="$LDFLAGS" -o "$OUT/hotelmail_${os}_${arch}${ext}" ./cmd/hotelmail
  dir="$OUT/zip/$name/hotelmail"
  mkdir -p "$dir"
  cp "$OUT/hotelmail_${os}_${arch}${ext}" "$dir/hotelmail$ext"
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="$LDFLAGS" -o "$dir/hotelmail-demo$ext" ./cmd/hotelmail-demo
  cp deploy/LIESMICH.txt "$dir/"
  cp LICENSE "$dir/LIZENZ.txt"                                  # GPL-3.0 von HotelMail
  cp COPYRIGHT "$dir/COPYRIGHT.txt"
  cp internal/web/static/lizenzen.txt "$dir/DRITTSOFTWARE.txt"   # enthaltene Bibliotheken + Lizenztexte
  (cd "$OUT/zip/$name" && zip -qr "../../hotelmail-$name.zip" hotelmail)
done
rm -rf "$OUT/zip"

(
  cd "$OUT"
  echo "hotelmail $VERSION" > SHA256SUMS
  sha256sum hotelmail_* hotelmail-*.zip >> SHA256SUMS
)
cat "$OUT/SHA256SUMS"

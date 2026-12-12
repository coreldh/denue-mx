#!/bin/sh
# Run from a clean source directory. No credentials or network downloads.
set -eu
umask 077
cd "$(dirname "$0")/.."
work=$(mktemp -d "${TMPDIR:-/tmp}/denue.XXXXXXXX")
trap 'rm -rf "$work"' EXIT
trap 'exit 1' HUP INT TERM
export GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0 GOWORK=off
go test -trimpath -count=1 -v ./...
go vet -trimpath ./...
go build -trimpath -buildvcs=false -o "$work/denue" ./cmd/denue
mkdir "$work/home"
export HOME="$work/home"
cd "$work"
./denue --help >/dev/null
./denue demo > direct.csv
./denue demo --json > sample.json
./denue export --input sample.json --output export.csv
cmp direct.csv export.csv
test "$(wc -l < direct.csv)" -eq 4
grep -Fq '"FICTICIO Café, Ñandú"' direct.csv
if ./denue search --offline --estado 07 --municipio 019 --giro 621211 >unexpected 2>error; then
  echo "No se esperaba una copia disponible" >&2
  exit 1
fi
grep -Fq 'copia local no disponible' error
test ! -s unexpected
echo 'Pruebas locales correctas. Se verificaron tres registros ficticios sin consultar el INEGI.'

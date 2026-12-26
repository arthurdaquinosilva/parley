#!/bin/sh
# tap.sh VERSION: point the Homebrew formula at release VERSION (v1.2.3),
# once the release workflow has published it, and push it to the tap.
set -eu
v=$1
repo=arthurdaquinosilva/parley tap=arthurdaquinosilva/homebrew-tap
[ "$(git describe --tags --exact-match 2>/dev/null)" = "$v" ] || { echo "tap.sh: check out $v first: the formula holds its man page's checksum" >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
mkdir -p dist
gh release download "$v" --repo "$repo" --pattern SHA256SUMS --dir dist --clobber
./scripts/formula.sh "$v" > "$tmp/parley.rb"
gh repo clone "$tap" "$tmp/tap" -- --quiet
cp "$tmp/parley.rb" "$tmp/tap/Formula/parley.rb"
cd "$tmp/tap"
git add Formula/parley.rb
if git diff --cached --quiet; then echo "the tap already has $v"; exit 0; fi
git commit --quiet -m "parley ${v#v}"
git push --quiet
echo "pushed parley ${v#v} to $tap: brew update && brew upgrade parley"

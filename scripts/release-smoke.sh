#!/bin/sh
# Smoke test of one release archive, run by .github/workflows/release.yml on a runner of the archive's system, with no
# Go or Node set up: unpacks it, checks that its version names the tag and commit, makes a home from the minimal
# example, starts it and fails unless the printed address serves the client's page.
# Usage: scripts/release-smoke.sh <archive.tar.gz> <owner/repo> <tag> <commit>
set -eu

if [ $# -ne 4 ]; then
  echo "usage: $0 <archive.tar.gz> <owner/repo> <tag> <commit>" >&2
  exit 2
fi
archive=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
github=$2
want_version="schematicx $3 (commit $4)"

tmp=$(mktemp -d)
pid=
cleanup() {
  if [ -n "$pid" ]; then
    kill "$pid" 2>/dev/null || true
    wait "$pid" 2>/dev/null || true
  fi
  rm -rf "$tmp"
}
trap cleanup EXIT INT TERM

mkdir "$tmp/unpacked" "$tmp/repo"
tar -xzf "$archive" -C "$tmp/unpacked"
bin=$tmp/unpacked/schematicx

version_out=$("$bin" version)
echo "$version_out"
if [ "$version_out" != "$want_version" ]; then
  echo "want version output '$want_version'" >&2
  exit 1
fi

# init takes the working directory as the repo; --yes asks nothing.
(cd "$tmp/repo" && "$bin" init --yes --example minimal --github "$github" --home "$tmp/sxhome")
# Port 0 takes any free port, so a busy default port can't fail the test; start prints the one it got.
sed 's/^listen:.*/listen: 127.0.0.1:0/' "$tmp/sxhome/config.yaml" >"$tmp/config.yaml"
mv "$tmp/config.yaml" "$tmp/sxhome/config.yaml"
grep -q '^listen: 127.0.0.1:0$' "$tmp/sxhome/config.yaml"

"$bin" start --home "$tmp/sxhome" >"$tmp/start.out" 2>"$tmp/start.err" &
pid=$!

address=
page=
i=0
while [ $i -lt 60 ]; do
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "start exited before serving the page" >&2
    break
  fi
  if [ -z "$address" ]; then
    address=$(grep -m1 '^http' "$tmp/start.out" || true)
  fi
  if [ -n "$address" ] && page=$(curl -fsS "$address" 2>/dev/null) && printf '%s' "$page" | grep -q 'id="root"'; then
    echo "$address serves the client page"
    kill "$pid"
    wait "$pid" || true
    pid=
    exit 0
  fi
  i=$((i + 1))
  sleep 1
done

echo "no client page from start's address '${address}'" >&2
echo "--- start stdout" >&2
cat "$tmp/start.out" >&2
echo "--- start stderr" >&2
cat "$tmp/start.err" >&2
exit 1

#!/bin/sh
# Runs scripts/no-local-paths.sh against fixture repos. Offending strings are built at runtime so this file holds none.
set -u

script="$(cd "$(dirname "$0")" && pwd)/no-local-paths.sh"
failures=0

# run_case NAME CONTENT: commits CONTENT as a.txt in a fresh repo, runs the script there,
# and leaves its exit status in $code and its combined output in $out.
run_case() {
  dir=$(mktemp -d)
  (
    cd "$dir" || exit 1
    git init -q .
    mkdir scripts
    cp "$script" scripts/no-local-paths.sh
    printf 'intro\n%s\n' "$2" > a.txt
    git add .
    git -c user.name=test -c user.email=test@example.com commit -qm fixture
  ) || { echo "FAIL $1: fixture setup"; failures=$((failures + 1)); return; }
  out=$(cd "$dir" && sh scripts/no-local-paths.sh 2>&1)
  code=$?
  rm -rf "$dir"
}

expect_pass() {
  run_case "$1" "$2"
  if [ "$code" -ne 0 ]; then
    echo "FAIL $1: want pass, got exit $code: $out"
    failures=$((failures + 1))
  fi
}

expect_fail() {
  run_case "$1" "$2"
  if [ "$code" -eq 0 ]; then
    echo "FAIL $1: want failure, got exit 0"
    failures=$((failures + 1))
  elif ! printf '%s\n' "$out" | grep -qF "a.txt:2:"; then
    echo "FAIL $1: output does not name a.txt line 2: $out"
    failures=$((failures + 1))
  fi
}

expect_fail "real address" "contact $(printf '%s@%s' jane.doe company.io) today"
expect_fail "real address next to a placeholder" "$(printf '%s@%s' a example.com) or $(printf '%s@%s' jane company.io)"
expect_fail "absolute path" "see $(printf '/%s/%s/x' home someone)"
expect_pass "example.com" "$(printf '%s@%s' jane example.com)"
expect_pass "example.org" "$(printf '%s@%s' jane example.org)"
expect_pass "example.net subdomain" "$(printf '%s@%s' jane mail.example.net)"
expect_pass "placeholder local part" "<name>@<domain>"
expect_pass "npm scope" "@types/node"
expect_pass "npm scope with dash" "@vitejs/plugin-react"
expect_pass "css at-rule" "@media (max-width: 600px)"

if [ "$failures" -ne 0 ]; then
  echo "$failures no-local-paths case(s) failed" >&2
  exit 1
fi
echo "no-local-paths: all cases pass"

#!/bin/sh
# Tests scripts/no-local-paths.sh: each case runs it in a fresh git repo holding one tracked file.
# Failing fixtures are built at runtime so this file passes the check itself.
set -u

script="$(cd "$(dirname "$0")" && pwd)/no-local-paths.sh"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT INT TERM
n=0

# run_case <content>: commits <content> as notes.txt in a new repo, runs the script there; sets rc and out.
run_case() {
  n=$((n + 1))
  repo="$tmp/repo$n"
  mkdir -p "$repo/scripts"
  cp "$script" "$repo/scripts/no-local-paths.sh"
  printf 'intro line\n%s\n' "$1" >"$repo/notes.txt"
  (cd "$repo" && git init -q && git add notes.txt scripts/no-local-paths.sh)
  out=$(cd "$repo" && ./scripts/no-local-paths.sh 2>&1)
  rc=$?
}

fail() {
  echo "FAIL: $1" >&2
  printf '%s\n' "$out" >&2
  exit 1
}

expect_fails_naming_line() {
  name=$1
  content=$2
  # When running the check over a file whose second line holds the content
  run_case "$content"
  # Then it exits non-zero and names notes.txt:2
  [ "$rc" -ne 0 ] || fail "$name: exit status 0, want non-zero"
  case "$out" in
  *notes.txt:2:*) ;;
  *) fail "$name: output does not name notes.txt:2" ;;
  esac
}

expect_passes() {
  name=$1
  content=$2
  # When running the check over a file holding the content
  run_case "$content"
  # Then it exits 0
  [ "$rc" -eq 0 ] || fail "$name: exit status $rc, want 0"
}

# Given a real-looking e-mail address
expect_fails_naming_line "e-mail address" "$(printf 'mail %s@%s today' jane.doe company.io)"

# Given an address in a mailto link
expect_fails_naming_line "mailto address" "$(printf '<a href="mailto:%s@%s">' jane.doe company.io)"

# Given an address whose local part is git, outside an SSH remote
expect_fails_naming_line "git address" "$(printf 'write to %s@%s' git company.io)"

# Given an address in a URL's query string
expect_fails_naming_line "query address" "$(printf 'https://%s?email=%s@%s' company.io jane.doe company.io)"

# Given an address whose local part ends in git, followed by a colon
expect_fails_naming_line "address ending in git" "$(printf 'Contact %s@%s: urgent' digit company.io)"

# Given an address whose local part is git, followed by a colon and a space
expect_fails_naming_line "git address before colon" "$(printf 'Ask %s@%s: now' git company.io)"

# Given an absolute home path
expect_fails_naming_line "home path" "$(printf 'see /%s/%s/x' home alice)"

# Given placeholder addresses at the RFC 2606 domains, including a subdomain
expect_passes "example.com" "someone@example.com"
expect_passes "subdomain of example.org" "a@b.example.org"
expect_passes "example.net" "x@example.net"

# Given an address written as a placeholder
expect_passes "angle-bracket placeholder" "<name>@<domain>"

# Given npm scopes and a CSS at-rule
expect_passes "npm scope types" "@types/node"
expect_passes "npm scope vitejs" "@vitejs/plugin-react"
expect_passes "css media rule" "@media (max-width: 600px)"

# Given an SSH remote and a URL with credentials
expect_passes "ssh remote" "git@github.com:acme/widgets"
expect_passes "ssh url" "ssh://git@github.com/acme/widgets"
expect_passes "url credentials" "https://user:SECRET@github.com/acme/widgets.git"

echo "no-local-paths: all $n cases pass"

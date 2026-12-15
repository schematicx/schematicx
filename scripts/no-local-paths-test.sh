#!/bin/sh
# Runs scripts/no-local-paths.sh against fixture repos. Offending strings are built at runtime so this file holds none.
set -u

script="$(cd "$(dirname "$0")" && pwd)/no-local-paths.sh"
root=$(mktemp -d) || { echo "no-local-paths-test: cannot create a temporary directory" >&2; exit 1; }
[ -d "$root" ] || { echo "no-local-paths-test: temporary directory missing" >&2; exit 1; }
trap 'rm -rf "$root"' EXIT
trap 'exit 1' HUP INT TERM
failures=0
cases=0

# check_case NAME WANT CONTENT: WANT is pass or fail; a failure must name a.txt line 2 in the output.
check_case() {
  cases=$((cases + 1))

  # Given a repo whose tracked a.txt holds CONTENT on line 2
  dir="$root/case$cases"
  mkdir -p "$dir/scripts" || { echo "no-local-paths-test: cannot create $dir" >&2; exit 1; }
  cp "$script" "$dir/scripts/no-local-paths.sh" || exit 1
  printf 'intro\n%s\n' "$3" > "$dir/a.txt" || exit 1
  (cd "$dir" && git init -q . && git add .) || { echo "no-local-paths-test: fixture setup failed" >&2; exit 1; }

  # When running the script in that repo
  out=$(cd "$dir" && sh scripts/no-local-paths.sh 2>&1)
  code=$?

  # Then it exits as WANT says, and a failure names the file and line
  if [ "$2" = pass ] && [ "$code" -ne 0 ]; then
    echo "FAIL $1: want pass, got exit $code: $out"
    failures=$((failures + 1))
  elif [ "$2" = fail ] && [ "$code" -eq 0 ]; then
    echo "FAIL $1: want failure, got exit 0"
    failures=$((failures + 1))
  elif [ "$2" = fail ] && ! printf '%s\n' "$out" | grep -qF "a.txt:2:"; then
    echo "FAIL $1: output does not name a.txt line 2: $out"
    failures=$((failures + 1))
  fi
}

check_case "FailsOnARealAddress" fail "contact $(printf '%s@%s' jane.doe company.io) today"
check_case "FailsOnARealAddressNextToAPlaceholder" fail \
  "$(printf '%s@%s' a example.com) or $(printf '%s@%s' jane company.io)"
check_case "FailsOnAnAddressWithPunctuationBeforeTheAt" fail "$(printf '%s@%s' 'foo!' company.io)"
check_case "FailsOnAnAbsoluteHomePath" fail "see $(printf '/%s/%s/x' home someone)"
check_case "AllowsAnExampleComAddress" pass "$(printf '%s@%s' jane example.com)"
check_case "AllowsAnExampleOrgAddress" pass "$(printf '%s@%s' jane example.org)"
check_case "AllowsAnExampleNetSubdomainAddress" pass "$(printf '%s@%s' jane mail.example.net)"
check_case "AllowsAnUpperCaseExampleDomain" pass "$(printf '%s@%s' a EXAMPLE.COM)"
check_case "AllowsAPlaceholderLocalPart" pass "<name>@<domain>"
check_case "AllowsAnNpmScope" pass "@types/node"
check_case "AllowsAnNpmScopeWithADash" pass "@vitejs/plugin-react"
check_case "AllowsACssAtRule" pass "@media (max-width: 600px)"
check_case "AllowsAScopedPackagePath" pass "node_modules/@socket.io/component-emitter"
check_case "AllowsASingleQuotedScopedImport" pass "import e from '@socket.io/component-emitter'"
check_case "AllowsABacktickQuotedScopedPackage" pass 'run `@socket.io/component-emitter` here'
check_case "AllowsAnAssignedScopedPackage" pass "pkg=@socket.io/component-emitter {@socket.io/x} |@socket.io/y"
check_case "AllowsAMarkdownBoldScopedPackage" pass "**@socket.io/component-emitter**"
check_case "FailsOnAnAddressWithAnEqualsSignBeforeTheAt" fail "$(printf '%s@%s' 'foo=' company.io)"
check_case "FailsOnARealAddressNextToAScopedPackagePath" fail \
  "node_modules/@socket.io/x and $(printf '%s@%s' jane company.io)"

if [ "$failures" -ne 0 ]; then
  echo "$failures no-local-paths case(s) failed" >&2
  exit 1
fi
echo "no-local-paths: all $cases cases pass"

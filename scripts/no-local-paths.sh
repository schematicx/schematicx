#!/bin/sh
# Fails when a tracked file holds an absolute path from someone's machine or an e-mail address, other than
# placeholders at example.com/.org/.net or <name>@<domain>.
# Matches by pattern, never by a real user name, so the check itself publishes none.
status=0

if git grep -nE '/Users/[^/<]+/|/home/[^/<]+/|[A-Za-z]:\\Users\\[^\\<]+\\' -- . ':!scripts/no-local-paths.sh'; then
  echo "Absolute local paths found (above). Use repo-relative paths or placeholders like /Users/<name>/." >&2
  status=1
fi

# Before looking for addresses, each line loses what is allowed: URL credentials (scheme://user:pass@), the SSH user
# of an scp-like remote (git@host:path), which is not a person, and addresses at the RFC 2606 example domains.
addresses=$(git grep -nIE '@[A-Za-z0-9-]+\.' -- . ':!scripts/no-local-paths.sh' |
  sed -E \
    -e 's,[A-Za-z][A-Za-z0-9+.-]*://[^/?#@[:space:]]*@,://,g' \
    -e 's,(^|[^A-Za-z0-9._%+-])git@[A-Za-z0-9.-]+:([^[:space:]]),\1:\2,g' \
    -e 's#[A-Za-z0-9._%+-]+@([A-Za-z0-9-]+\.)*example\.(com|org|net)(\.?([^A-Za-z0-9.-]|$))#\3#g' |
  grep -E '[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}')
if [ -n "$addresses" ]; then
  printf '%s\n' "$addresses"
  echo "E-mail addresses found (above). Use placeholders like <name>@<domain> or someone@example.com." >&2
  status=1
fi

exit "$status"

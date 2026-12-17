#!/bin/sh
# Fails when a tracked file holds an absolute path from someone's machine or an e-mail address, other than
# placeholders at example.com/.org/.net or <name>@<domain>.
# Matches by pattern, never by a real user name, so the check itself publishes none.
status=0

if git grep -nE '/Users/[^/<]+/|/home/[^/<]+/|[A-Za-z]:\\Users\\[^\\<]+\\' -- . ':!scripts/no-local-paths.sh'; then
  echo "Absolute local paths found (above). Use repo-relative paths or placeholders like /Users/<name>/." >&2
  status=1
fi

# The leading character keeps URL credentials (scheme://user:pass@host) out: a local part after ':' or '/' is skipped.
# The SSH user git (git@github.com:owner/repo) is not a person.
addresses=$(git grep -nIoE '(^|[^A-Za-z0-9._%+/:-])[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}' \
  -- . ':!scripts/no-local-paths.sh' |
  grep -vE ':[0-9]+:([^A-Za-z0-9._%+-])?git@' |
  grep -vE '@([A-Za-z0-9-]+\.)*example\.(com|org|net)$')
if [ -n "$addresses" ]; then
  printf '%s\n' "$addresses"
  echo "E-mail addresses found (above). Use placeholders like <name>@<domain> or someone@example.com." >&2
  status=1
fi

exit "$status"

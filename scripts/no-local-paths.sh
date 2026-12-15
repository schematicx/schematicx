#!/bin/sh
# Fails when a tracked file holds an absolute path from someone's machine or an e-mail address.
# Matches by pattern, never by a real user name, so the check itself publishes none.
status=0

if git grep -nE '/Users/[^/<]+/|/home/[^/<]+/|[A-Za-z]:\\Users\\[^\\<]+\\' -- . ':!scripts/no-local-paths.sh'; then
  echo "Absolute local paths found (above). Use repo-relative paths or placeholders like /Users/<name>/." >&2
  status=1
fi

# A local part of <placeholder> cannot match, since < and > are outside the class; RFC 2606 domains are dropped after.
emails=$(git grep -noE '[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}' -- . ':!scripts/no-local-paths.sh' |
  grep -viE '@([A-Za-z0-9-]+\.)*example\.(com|org|net)$')
if [ -n "$emails" ]; then
  printf '%s\n' "$emails"
  echo "E-mail addresses found (above). Use placeholders like <name>@<domain> or name@example.com." >&2
  status=1
fi

exit "$status"

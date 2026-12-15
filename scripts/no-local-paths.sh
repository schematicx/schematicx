#!/bin/sh
# Fails when a tracked file holds an absolute path from someone's machine or an e-mail address.
# Matches by pattern, never by a real user name, so the check itself publishes none.
status=0

if git grep -nE '/Users/[^/<]+/|/home/[^/<]+/|[A-Za-z]:\\Users\\[^\\<]+\\' -- . ':!scripts/no-local-paths.sh'; then
  echo "Absolute local paths found (above). Use repo-relative paths or placeholders like /Users/<name>/." >&2
  status=1
fi

# One match per line (file:line:address) so a placeholder address cannot hide a real one on the same line.
# The local part takes every unquoted RFC 5322 atom character, so only a `<placeholder>` local part escapes it.
# A match ending in / is a scoped package (@scope.io/pkg), not an address, whatever precedes its @.
emails=$(git grep -noE '[A-Za-z0-9.!#$%&'"'"'*+/=?^_`{|}~-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/?' \
  -- . ':!scripts/no-local-paths.sh' |
  grep -vE '/$' |
  grep -ivE '@([A-Za-z0-9-]+\.)*example\.(com|org|net)$')
if [ -n "$emails" ]; then
  printf '%s\n' "$emails"
  echo "E-mail addresses found (above). Use placeholders like <name>@example.com." >&2
  status=1
fi

exit "$status"

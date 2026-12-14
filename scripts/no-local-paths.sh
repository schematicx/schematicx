#!/bin/sh
# Fails when a tracked file holds an absolute path from someone's machine.
# Matches by pattern, never by a real user name, so the check itself publishes none.
if git grep -nE '/Users/[^/<]+/|/home/[^/<]+/|[A-Za-z]:\\Users\\[^\\<]+\\' -- . ':!scripts/no-local-paths.sh'; then
  echo "Absolute local paths found (above). Use repo-relative paths or placeholders like /Users/<name>/." >&2
  exit 1
fi

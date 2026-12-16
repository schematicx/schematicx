check:
	./scripts/no-local-paths.sh
	$(MAKE) check-web

# The client: types, unit tests, lint and build, then pixel-diff's own tests (they skip loudly without Chromium).
check-web:
	cd web && npm ci --no-audit --no-fund && npm test && npm run lint && npm run build
	cd web/pixel-diff && npm ci --no-audit --no-fund && node warm.mjs && node --test && node cache-check.mjs

.PHONY: check check-web

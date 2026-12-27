# The client is built right after the path check: web/embed.go embeds web/dist, so every Go step needs it.
check:
	./scripts/no-local-paths.sh
	./scripts/no-local-paths_test.sh
	node --test scripts/dependency-age.test.mjs
	cd web && npm ci --no-audit --no-fund && npm run build
	golangci-lint fmt --diff
	golangci-lint run
	sqlc diff
	go test -race -shuffle=on ./...
	go run ./cmd/schematicx check
	$(MAKE) check-web

# The client's types, unit tests and lint, then pixel-diff's own tests (which skip loudly without Chromium), the
# compare against design/refs/app.html and the accessibility check (both fail without Chromium). The compare runs after
# cache-check, so its vite server does not count against that check. Then web/e2e opens the pages against the real
# binary, which embeds the client: the build and its npm ci run earlier in check.
check-web:
	cd web && npm run coverage && npm run lint
	cd web/pixel-diff && npm ci --no-audit --no-fund && node warm.mjs && node --test && node cache-check.mjs && node check-design.mjs && node check-a11y.mjs
	cd web/e2e && npm ci --no-audit --no-fund && node run.mjs

.PHONY: check check-web

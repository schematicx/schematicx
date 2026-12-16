# The client is built right after the path check: web/embed.go embeds web/dist, so every Go step needs it.
check:
	./scripts/no-local-paths.sh
	cd web && npm ci --no-audit --no-fund && npm run build
	golangci-lint fmt --diff
	golangci-lint run
	sqlc diff
	go test -race ./...
	go run ./cmd/schematicx check
	$(MAKE) check-web

# The client's types, unit tests and lint, then pixel-diff's own tests (they skip loudly without Chromium). The build
# and its npm ci run earlier in check.
check-web:
	cd web && npm test && npm run lint
	cd web/pixel-diff && npm ci --no-audit --no-fund && node warm.mjs && node --test && node cache-check.mjs

.PHONY: check check-web

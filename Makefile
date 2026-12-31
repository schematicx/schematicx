# Serial make builds prerequisites in the order they are listed and stops at the first failure, so this order is
# today's single run: Go, the client and pixel-diff's tests, the accessibility and demo file checks, then e2e. Setup
# runs once.
check: check-go check-web-unit check-design check-web-e2e

# A -j from the command line or MAKEFLAGS would start later steps before an earlier one fails, and the accessibility
# check's vite server during cache-check. CI gets its parallelism from separate jobs instead.
.NOTPARALLEL:

# The path check comes before the client build: a leaked path fails fast, before minutes of npm.
paths:
	./scripts/no-local-paths.sh
	./scripts/no-local-paths_test.sh
	./scripts/install_test.sh
	node --test scripts/dependency-age.test.mjs

# web/embed.go embeds web/dist, so every Go step and the binary e2e runs need the built client.
web-build:
	cd web && npm ci --no-audit --no-fund && npm run build

# Builds Vite's dependency cache once, before pixel-diff's parallel tests and the accessibility check start their dev
# servers.
pixel-diff-warm: web-build
	cd web/pixel-diff && npm ci --no-audit --no-fund && node warm.mjs

# Go caches no test results for -shuffle runs, so only CI (where GitHub Actions sets CI) shuffles and runs every package.
GO_TEST_FLAGS := $(strip -race $(if $(CI),-shuffle=on))

check-go: paths web-build
	golangci-lint fmt --diff
	golangci-lint run
	sqlc diff
	go test $(GO_TEST_FLAGS) ./...
	go run ./cmd/schematicx check

web-lint: web-build
	cd web && npm run coverage && npm run lint

# pixel-diff's own tests skip loudly without Chromium.
check-web-unit: web-lint pixel-diff-warm
	cd web/pixel-diff && node --test && node cache-check.mjs

# web/e2e opens the pages against the real binary, which embeds the built client.
check-web-e2e: web-build
	cd web/e2e && npm ci --no-audit --no-fund && node --test engine.test.mjs && node run.mjs

check-web: check-web-unit check-web-e2e

# The accessibility check, then the demo file check; both fail without Chromium. The name stays because CI calls it. In
# check this runs after cache-check, so the accessibility check's vite server does not count against that check.
check-design: pixel-diff-warm
	cd web/pixel-diff && node check-a11y.mjs && node check-demo-file.mjs

.PHONY: check check-go check-web check-web-unit check-web-e2e check-design paths web-build pixel-diff-warm web-lint

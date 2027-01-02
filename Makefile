.PHONY: test test-race vet check-deps check-api vulncheck exercise cover cover-html cover-func testall ci ci-versions ci-go ci-hybrid ci-trpc ci-ts prepush hooks

REPORT_DIR := test-reports

test:
	go test ./...

# Run tests with race detector (5 iterations to catch intermittent races).
test-race:
	go test -race -count=5 -timeout 300s ./...

vet:
	go vet ./...

# JSON-only packages must not pull in grpc/protobuf/connect/gorm (issue 17).
check-deps:
	scripts/check-deps.sh

# No exported signature mentions gorilla/websocket (PR 104).
check-api:
	scripts/check-api.sh

# Scans the root module, hybrid/ and trpc/ with govulncheck, failing if any fails (panyam/ci-actions#11).
vulncheck:
	go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
	cd hybrid && go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...
	cd trpc && go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...

# The observable_relay mission's exercise (issue 51): 300 grpcws subscribers,
# 10 that never read, checked against /metrics.
exercise:
	go run ./cmd/grpcws-demo -exercise

cover: ## Run tests with coverage summary
	go test -cover ./... -count=1 -timeout 60s

cover-html: ## Run tests with coverage and generate HTML report
	@mkdir -p $(REPORT_DIR)
	go test -coverprofile=$(REPORT_DIR)/coverage.out ./... -count=1 -timeout 60s
	go tool cover -html=$(REPORT_DIR)/coverage.out -o $(REPORT_DIR)/coverage.html
	@echo "Coverage report: $(REPORT_DIR)/coverage.html"

cover-func: ## Show per-function coverage sorted by lowest (top 30)
	@mkdir -p $(REPORT_DIR)
	go test -coverprofile=$(REPORT_DIR)/coverage.out ./... -count=1 -timeout 60s
	go tool cover -func=$(REPORT_DIR)/coverage.out | sort -k3 -n | head -30

testall: vet cover-html test-race ## Run full test suite: vet + coverage + race detection
	@echo ""
	@echo "=== servicekit testall complete ==="
	@echo "Coverage report: $(REPORT_DIR)/coverage.html"

# CI runs these, on GitHub (one group per job in ci.yml) and locally (scripts/local-ci).
ci:
	scripts/ci.sh all

ci-versions:
	scripts/ci.sh versions

ci-go:
	scripts/ci.sh go

ci-hybrid:
	scripts/ci.sh hybrid

ci-trpc:
	scripts/ci.sh trpc

ci-ts:
	scripts/ci.sh ts

# The pre-push hook runs this while CI runs on GitHub.
prepush: test test-race

# Installs local-ci's pre-push hook in this clone.
hooks:
	scripts/local-ci install-hook

# devci runs this after a green run on master, in a worktree detached at that commit. It tags
# the next patch version without a GitHub release; `dagbump publish` makes the release later.
# The flags are in dagbump's README, "Staged releases".
tag-next:
	go run github.com/panyam/devloop/cmd/dagbump@v0.8.4 release --next-patch --no-github-release --allow-lagging --branch $(LOCAL_CI_BRANCH)

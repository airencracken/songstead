.DEFAULT_GOAL := help
VERSION ?= $(shell cat VERSION)

.PHONY: help build test test-race test-js test-mutations test-mutation-shard test-sandbox test-cli test-browser test-scale check check-base demo
help:
	@echo 'Songstead: make build, test, test-race, test-js, test-mutations, check, demo'
build:
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=$(VERSION)" -o bin/songstead ./cmd/songstead
test:
	go test ./...
# RACE_SHARD=I/N runs every Nth race test, starting at test I; CI spreads
# shards 0 to N-1 over parallel jobs.
RACE_SHARD ?= 0/1
test-race:
	GOWORK=off python3 scripts/comfy.py race --shard "$(RACE_SHARD)"
test-scale: ## Time read paths and print query plans with about 20,000 recommendations
	SONGSTEAD_SCALE=1 go test ./internal/store -run '^TestScaleReadPaths$$' -count=1 -v
test-packaging:
	python3 scripts/test_packaging.py
test-js:
	node --test internal/web/static/*.test.js
test-mutations:
	python3 scripts/comfy.py mutate scripts/mutations.json scripts/mutations/search_index.json
test-cli: build
	python3 scripts/test_cli.py
	python3 "$$(go list -m -f '{{.Dir}}' github.com/airencracken/comfylib)/tools/check_password_cli.py" --binary bin/songstead --command create-owner --data-env SONGSTEAD_DATA_DIR --prompt "Password: " --confirmation "Confirm password: "
	python3 "$$(go list -m -f '{{.Dir}}' github.com/airencracken/comfylib)/tools/check_setup.py" --binary bin/songstead --app songstead
# Shard MUTATION_SHARD=I/N of the entries test-mutations tests; shards 0 to
# N-1 together test every entry once. See scripts/mutation_shard.py.
test-mutation-shard:
	@dir=$$(mktemp -d) || exit 1; \
		table=$$(python3 scripts/mutation_shard.py "$(MUTATION_SHARD)" "$$dir" scripts/mutations.json scripts/mutations/search_index.json); \
		status=$$?; \
		if [ "$$status" -eq 0 ]; then python3 scripts/comfy.py mutate "$$table"; status=$$?; fi; \
		rm -r -- "$$dir" || exit 1; \
		exit "$$status"
# check is check-base and test-mutations, run CHECK_JOBS steps at a time with
# each step's output printed whole. CI runs check-base and the mutation
# shards in parallel jobs instead.
CHECK_JOBS ?= 4
check:
	@$(MAKE) --no-print-directory -j$(CHECK_JOBS) --output-sync=target check-base test-mutations
check-base: test-suite-assets test-config test-design-mutations test-containers test-race test-js test-packaging test-cli
	python3 scripts/test_mutation_shard.py
	go vet ./...
	@test -z "$$(gofmt -l cmd internal scripts)" || { echo 'Run gofmt on cmd, internal and scripts'; exit 1; }
demo: build
	python3 scripts/demo.py

test-sandbox:
	COMFYWARE_SANDBOX_TEST=1 go test ./cmd/songstead -run 'TestRealSandbox' -count=1

test-browser: build
	cd scripts/browser && npm ci && npm test

.PHONY: test-containers test-container-lifecycle
test-containers: ## Check container release, schema, mutation and publication contracts
	python3 scripts/comfy.py test-containers

test-container-lifecycle: ## Exercise a local image (build it first; needs Docker)
	python3 scripts/comfy.py container-lifecycle --image songstead:local --version "$(VERSION)" --upgrade

.PHONY: test-container-registry
test-container-registry: ## Exercise real multi-platform publication in an isolated local registry
	python3 scripts/comfy.py container-registry

.PHONY: test-design-mutations
test-design-mutations: ## Verify invitation design regressions reject deliberate defects
	GOWORK=off go mod download
	GOWORK=off python3 scripts/comfy.py mutate scripts/mutations/design.json

.PHONY: test-config
test-config:
	python3 scripts/comfy.py service-config

.PHONY: test-suite-assets
test-suite-assets: ## Verify shared module integration and deployment contracts
	python3 scripts/comfy.py check
	python3 scripts/comfy.py check-docs
	python3 scripts/comfy.py suite-deployment
	python3 scripts/comfy.py release-dispatch

.PHONY: release-preflight test-metrics-browser
release-preflight:
	python3 scripts/comfy.py release-plan --require-clean --cold-cache --output .release/plan.json

test-metrics-browser:
	python3 scripts/comfy.py metrics-browser

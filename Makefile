# Recurring tasks. `make` or `make help` lists them; CI runs the same targets.
.DEFAULT_GOAL := help
SHELL := bash

# Tools outside the module, pinned to one version for everyone.
STATICCHECK := go run honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@v1.10.0

# Build tags of the tests that need Docker, a C++ compiler or Geofox
# credentials to run. They must always compile.
TAGS := smoke,firmware,live

# Container engine: Docker if its daemon answers, otherwise Podman.
ENGINE ?= $(shell docker info >/dev/null 2>&1 && echo docker || echo podman)
# Name of the image; the installation tests expect this one.
IMAGE ?= hvv-backend

# `make serve` keeps its files in DATA, laid out like /data of the container,
# and listens on PORT.
DATA ?= data
PORT ?= 8080

PYTHON ?= python3
SCRIPTS := scripts/check-esphome.sh scripts/check-coverage.sh scripts/configure-credentials.sh

.PHONY: help check fmt lint test test-race coverage vuln golden build serve \
	image compose-config up down logs smoke browser firmware screens esphome python shell live clean

help: ## List the targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-15s %s\n", $$1, $$2}'

check: lint coverage vuln ## Everything CI checks for the Go code

fmt: ## Format all Go files with gofmt
	gofmt -w .

lint: ## gofmt check, go vet and Staticcheck, including the tagged tests
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then echo "These files need gofmt (make fmt):"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	go vet -tags $(TAGS) ./...
	$(STATICCHECK) -tags $(TAGS) ./...

test: ## Unit tests (offline)
	go test ./...

test-race: ## Unit tests with the race detector
	go test -race -count=1 ./...

coverage: ## Unit tests with the race detector and the coverage floors
	go test -race -coverprofile=coverage.out ./...
	scripts/check-coverage.sh coverage.out

vuln: ## Scan the module and the standard library for known vulnerabilities
	$(GOVULNCHECK) ./...

golden: ## Rewrite the expectations of the web and configuration tests; review the diff
	go test ./internal/web -run TestScenarios -update
	go test ./internal/config -run TestDocuments -update

build: ## Build the backend as a static binary into dist/hvv-anzeiger
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dist/hvv-anzeiger ./cmd/hvv-anzeiger

# The binary is started directly: "go run" would not pass a termination
# signal on to it.
serve: build ## Build and run the backend on 127.0.0.1 with the files in data/ (PORT=8080, DATA=data)
	dist/hvv-anzeiger serve --port $(PORT) \
		--config $(DATA)/config.json --credentials $(DATA)/credentials.env \
		--station_cache $(DATA)/stations.json --departure_cache $(DATA)/departures.json \
		--web_env $(DATA)/web.env

image: ## Build the container image (ENGINE=docker|podman, IMAGE=hvv-backend)
	$(ENGINE) build -t $(IMAGE) .

compose-config: ## Validate the three combinations of the Compose files
	$(ENGINE) compose -f compose.yaml config --quiet
	$(ENGINE) compose -f compose.yaml -f compose.host.yaml config --quiet
	HVV_HOSTNAME=hvv.example.com ACME_EMAIL=admin@example.com CF_DNS_API_TOKEN=placeholder \
		$(ENGINE) compose -f compose.yaml -f compose.traefik.yaml config --quiet

up: ## Build and start the backend with Compose (compose.yaml, or COMPOSE_FILE from .env)
	$(ENGINE) compose up -d --build

down: ## Stop the Compose project
	$(ENGINE) compose down

logs: ## Show the last lines of the backend's log
	$(ENGINE) compose logs --tail=50 hvv

smoke: ## Installation tests; the Compose part needs Docker on Linux and `make image` first
	go test -tags smoke -count=1 -v ./internal/e2e

browser: ## Browser tests of the web interface (after npm ci --prefix browser)
	npm test --prefix browser

firmware: ## Firmware tests on the host; needs a C++17 compiler and HVV_ARDUINOJSON=<ArduinoJson>/src
	@test -n "$$HVV_ARDUINOJSON" || { echo "HVV_ARDUINOJSON must name the src directory of ArduinoJson v7.4.3"; exit 1; }
	go test -tags firmware -count=1 -v ./internal/firmwaretest

screens: ## Draw the ESP32 screens of README.md from the recorded draw operations
	go test -count=1 -run TestReadmeScreens ./internal/firmwaretest -readme

esphome: ## Validate the ESPHome profiles; ARGS="--compile <profile>" also builds one (needs esphome)
	bash scripts/check-esphome.sh $(ARGS)

python: ## Ruff and the tests of the Python code (needs requirements-dev.txt installed)
	ruff check .
	$(PYTHON) -m unittest tests/test_ha_api_response.py tests/test_update_esphome_stations.py

shell: ## Syntax check and ShellCheck for the shell scripts
	@for script in $(SCRIPTS); do bash -n "$$script" || exit 1; done
	shellcheck $(SCRIPTS)

live: ## Query the real Geofox service once; needs data/credentials.env
	go test -tags live -count=1 -v -run '^TestLive' ./internal/geofox

clean: ## Remove build output
	rm -rf dist coverage.out

# OGPVE — target umum. Di mesin dev apa pun; target node Ubuntu 26.04 sama seperti ini.
.PHONY: build build-go build-ui test lint run-api run-agent dev clean cve-check

BIN_DIR := bin

build: build-go build-ui ## build semua (Go + Vue bila web/ sudah ada)

build-go: ## build binary Go ke bin/
	mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/ogpve-api ./cmd/ogpve-api
	go build -o $(BIN_DIR)/ogpve-agent ./cmd/ogpve-agent

build-ui: ## build frontend Vue (dilewati bila belum ada package.json — Fase M2)
	@if [ -f web/package.json ]; then \
		cd web && (command -v pnpm >/dev/null && pnpm install --frozen-lockfile || npm ci) && \
		(command -v pnpm >/dev/null && pnpm build || npm run build); \
	else echo "web/package.json belum ada — UI dilewati (M2)"; fi

test: ## go test + uji diri pelacak CVE
	go test ./...
	python3 scripts/cve/track_ubuntu_cve.py --selftest

lint: ## gofmt check + go vet
	@test -z "$$(gofmt -l cmd internal)" || (echo "gofmt belum rapi:"; gofmt -l cmd internal; exit 1)
	go vet ./...

run-agent: build-go ## jalankan agent (dev: port 8081)
	./$(BIN_DIR)/ogpve-agent -listen 127.0.0.1:8081 -scope-file scripts/cve/ogpve-packages.txt

run-api: build-go ## jalankan API (dev: port 8080, db data/ogpve.db)
	./$(BIN_DIR)/ogpve-api -listen 127.0.0.1:8080 -db data/ogpve.db -agent-url http://127.0.0.1:8081

cve-check: ## lacak CVE resolute vs baseline (butuh jaringan ke Canonical)
	python3 scripts/cve/track_ubuntu_cve.py \
		--baseline docs/security/baselines/ubuntu-26.04-2026-12-16.json --usn-latest 20

clean: ## hapus artefak build
	rm -rf $(BIN_DIR) data

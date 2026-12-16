# OGPVE — target umum. Di mesin dev apa pun; target node Ubuntu 26.04 sama seperti ini.
.PHONY: build build-go build-ui test lint run-api run-agent dev clean cve-check

BIN_DIR := bin

build: build-ui build-go ## build semua (UI dulu agar ter-embed ke binary)

build-go: ## build binary Go ke bin/
	mkdir -p $(BIN_DIR)
	go build -o $(BIN_DIR)/ogpve-api ./cmd/ogpve-api
	go build -o $(BIN_DIR)/ogpve-agent ./cmd/ogpve-agent

build-ui: ## build frontend Vue ke internal/webui/dist (ter-embed ke ogpve-api)
	@if [ -f web/package.json ]; then \
		rm -rf internal/webui/dist/assets internal/webui/dist/index.html; \
		cd web && (if [ -f package-lock.json ]; then npm ci; else npm install; fi) && npm run build; \
	else echo "web/package.json belum ada — UI dilewati"; fi

test: ## go test + uji diri pelacak CVE + typecheck Vue (bila web terpasang)
	go test ./...
	python3 scripts/cve/track_ubuntu_cve.py --selftest
	@if [ -d web/node_modules ]; then cd web && npm run typecheck; else echo "web/node_modules belum ada — typecheck dilewati (npm install di web/)"; fi

lint: ## gofmt check + go vet
	@test -z "$$(gofmt -l cmd internal)" || (echo "gofmt belum rapi:"; gofmt -l cmd internal; exit 1)
	go vet ./...

run-agent: build-go ## jalankan agent (dev: port 8081, worker task + VM di DB/run-dir dev)
	./$(BIN_DIR)/ogpve-agent -listen 127.0.0.1:8081 -db data/ogpve.db -run-dir /tmp/ogpve-qemu -scope-file scripts/cve/ogpve-packages.txt

run-api: build-ui build-go ## jalankan API (dev: port 8080, db data/ogpve.db)
	./$(BIN_DIR)/ogpve-api -listen 127.0.0.1:8080 -db data/ogpve.db -agent-url http://127.0.0.1:8081

cve-check: ## lacak CVE resolute vs baseline (butuh jaringan ke Canonical)
	python3 scripts/cve/track_ubuntu_cve.py \
		--baseline docs/security/baselines/ubuntu-26.04-2026-12-16.json --usn-latest 20

clean: ## hapus artefak build
	rm -rf $(BIN_DIR) data

# 検査とテストをまとめて動かす。Go と Node.js が要る。
GO ?= go

.PHONY: check check-go check-web image e2e

check: check-go check-web

check-go:
	@test -z "$$(gofmt -l cmd internal web/*.go)" || { echo "gofmt が必要なファイル:"; gofmt -l cmd internal web/*.go; exit 1; }
	$(GO) vet ./...
	$(GO) tool -modfile=tools/go.mod staticcheck ./...
	$(GO) test ./...

check-web: web/node_modules e2e/node_modules
	cd web && npm run check
	cd e2e && npx tsc && ../web/node_modules/.bin/biome ci .

web/node_modules: web/package-lock.json
	cd web && npm ci --no-audit --no-fund
	@touch web/node_modules

e2e/node_modules: e2e/package-lock.json
	cd e2e && npm ci --no-audit --no-fund
	@touch e2e/node_modules

image:
	docker build -t webirc:dev .

# コンテナと本物のブラウザで動かす、通しのテスト。Docker が要る
e2e: image
	e2e/run.sh

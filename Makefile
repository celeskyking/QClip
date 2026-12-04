SHELL := /bin/bash
PYTHON ?= python3

# 本机开发默认值。生产别用这两个变量。
CTX_ADDR ?= 127.0.0.1:8787
CTX_DATABASE_URL ?= postgres://ctx:ctx-dev-only@127.0.0.1:5433/ctx?sslmode=disable
CTX_PUBLIC_URL ?= http://127.0.0.1:8787
CTX_BLOB_DIR ?= ./data/blobs
CTX_KEK ?= $(shell test -f .env && grep -E '^CTX_KEK=' .env | cut -d= -f2-)
# 测试用独立库，绝不复用主库——曾经有一次清理测试数据把真实账号一起删了。
CTX_TEST_DSN ?= postgres://ctx:ctx-dev-only@127.0.0.1:5433/ctx_test?sslmode=disable

.PHONY: help build app install test vet fmt run db db-backup up down logs token mcp-config clean

help:
	@echo "make db         start postgres only"
	@echo "make db-backup  dump the local database into backups/"
	@echo "make run        run qclip serve against local postgres"
	@echo "make build      build bin/qclip"
	@echo "make app        build the macOS menu bar app (dist/QClip.app)"
	@echo "make install    build and install to /Applications, then open"
	@echo "make icon       regenerate assets/icon-1024.png + macapp/Resources/AppIcon.icns"
	@echo "make token      issue a device token"
	@echo "make test       run unit tests"
	@echo "make up         docker compose up (db + qclip)"
	@echo "make down       docker compose down"
	@echo "make mcp-config print the Claude Code MCP config"

build:
	CGO_ENABLED=0 go build -trimpath -o bin/qclip ./cmd/qclip

icon:
	$(PYTHON) assets/icon.py
	iconutil -c icns assets/AppIcon.iconset -o macapp/Resources/AppIcon.icns

app: icon
	./macapp/build.sh

# 装到 /Applications 再启动：图标、权限、开机启动都依赖"它是个正常的 .app"。
# 直接跑 dist 里的二进制会导致 Dock 显示通用图标，辅助功能授权也容易对不上。
install: app
	rm -rf "/Applications/QClip.app"
	cp -R "dist/QClip.app" "/Applications/QClip.app"
	-open "/Applications/QClip.app"

db:
	docker compose up -d db

# 本地库备份：任何"清理数据"的动作之前先跑一次。
# 命名卷 ctx-pgdata 让容器重建不丢库，但误删容器仍会丢，所以备份是最后一道。
db-backup:
	@mkdir -p backups
	@docker compose exec -T db pg_dump -U ctx ctx | gzip > "backups/ctx-$$(date +%Y%m%d-%H%M).sql.gz"
	@echo "saved to backups/ctx-$$(date +%Y%m%d-%H%M).sql.gz"

run:
	CTX_ADDR=$(CTX_ADDR) \
	CTX_DATABASE_URL=$(CTX_DATABASE_URL) \
	CTX_PUBLIC_URL=$(CTX_PUBLIC_URL) \
	CTX_BLOB_DIR=$(CTX_BLOB_DIR) \
	CTX_KEK=$(CTX_KEK) \
	go run ./cmd/qclip serve

token:
	CTX_DATABASE_URL=$(CTX_DATABASE_URL) CTX_KEK=$(CTX_KEK) \
	go run ./cmd/qclip token $${NAME:-device}

test:
	@docker compose exec -T db psql -U ctx -d ctx -tAc "select 1 from pg_database where datname='ctx_test'" | grep -q 1 \
	  || docker compose exec -T db createdb -U ctx ctx_test
	CTX_TEST_DSN=$(CTX_TEST_DSN) go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

up:
	docker compose up -d --build

down:
	docker compose down

logs:
	docker compose logs -f qclip

mcp-config: build
	./bin/qclip mcp-config

clean:
	rm -rf bin data

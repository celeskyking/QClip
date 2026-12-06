SHELL := /bin/bash
PYTHON ?= python3

# 本机开发默认值。生产别用这两个变量。
CTX_ADDR ?= 127.0.0.1:8787
CTX_DATABASE_URL ?= postgres://ctx:ctx-dev-only@127.0.0.1:5433/ctx?sslmode=disable
CTX_SQLITE_PATH ?= ./data/qclip.db
CTX_PUBLIC_URL ?= http://127.0.0.1:8787
CTX_BLOB_DIR ?= ./data/blobs
CTX_KEK ?= $(shell test -f .env && grep -E '^CTX_KEK=' .env | cut -d= -f2-)
# 测试用独立库，绝不复用主库——曾经有一次清理测试数据把真实账号一起删了。
CTX_TEST_DSN ?= postgres://ctx:ctx-dev-only@127.0.0.1:5433/ctx_test?sslmode=disable

# 生产 compose 的入口文件；变量替换读 deploy/.env。
PROD_COMPOSE := docker compose -f deploy/docker-compose.prod.yml

.PHONY: help init build app install dmg keys release release-github release-local release-s3 check update-selftest test test-postgres vet fmt run run-sqlite token-sqlite quickstart smoke-device-login db db-backup up down logs ps restart \
	docker-config docker-token docker-passwd docker-kek docker-backup docker-restore \
	up-sqlite down-sqlite logs-sqlite \
	prod-up prod-down prod-logs prod-ps prod-config mcp-config clean

help:
	@echo "本机开发:"
	@echo "  make init       create .env with a fresh CTX_KEK (idempotent)"
	@echo "  make db         start postgres only"
	@echo "  make db-backup  dump the local database into backups/"
	@echo "  make run        run qclip serve against local postgres"
	@echo "  make run-sqlite run qclip serve against ./data/qclip.db (no postgres)"
	@echo "  make quickstart  build + start SQLite server + print App steps"
	@echo "  make smoke-device-login  automated device-code login test (no GUI)"
	@echo "  make token      issue a device token (local binary, postgres)"
	@echo "  make token-sqlite  issue a device token against ./data/qclip.db"
	@echo "  make build      build bin/qclip"
	@echo "  make test       run unit tests (SQLite by default)"
	@echo "  make test-postgres  run tests against the compose Postgres"
	@echo ""
	@echo "Docker（单机 / 内网，根目录 docker-compose.yml）:"
	@echo "  make up-sqlite  single-container SQLite stack (no postgres)"
	@echo "  make up         docker compose up -d --build"
	@echo "  make down       docker compose down"
	@echo "  make logs       follow qclip logs"
	@echo "  make ps         show container status"
	@echo "  make restart    restart qclip"
	@echo "  make docker-token NAME=laptop [READ_ONLY=1]   issue a token inside the container"
	@echo "  make docker-passwd              change the login password"
	@echo "  make docker-kek                 export the generated master key"
	@echo "  make docker-backup              dump the database into backups/"
	@echo "  make docker-restore FILE=...    restore a dump"
	@echo "  make docker-config              validate compose + print resolved config"
	@echo ""
	@echo "Docker（公网 / Caddy TLS，deploy/docker-compose.prod.yml）:"
	@echo "  make prod-up    build and start the production stack"
	@echo "  make prod-down  stop the production stack"
	@echo "  make prod-logs  follow qclip logs"
	@echo "  make prod-ps    show container status"
	@echo ""
	@echo "macOS App 与发布:"
	@echo "  make app           build the macOS menu bar app (dist/QClip.app)"
	@echo "  make install       build and install to /Applications, then open"
	@echo "  make dmg           build a drag-to-Applications DMG"
	@echo "  make keys          generate the Ed25519 update-signing key pair"
	@echo "  make release       app + server: build, sign, emit dist/releases (ARGS=...)"
	@echo "  make release-github                 publish a GitHub Release (needs gh)"
	@echo "  make release-local BASE_URL=...     publish to a static directory"
	@echo "  make release-s3 S3=... BASE_URL=... publish to S3/R2"
	@echo "  make update-selftest  Go signing <-> Swift verifier cross-check"
	@echo "  make mcp-local-check  App 内嵌 MCP + 本地缓存端到端自检"
	@echo ""
	@echo "检查:"
	@echo "  make check         local CI: gofmt + vet + go test + update-selftest + bash -n"
	@echo ""
	@echo "其他:"
	@echo "  make mcp-config    print the Claude Code MCP config"
	@echo "  make clean         remove bin/ and data/"

# 首次本机开发：没有 .env 就复制一份并生成随机主密钥。
# 已有 .env 不动，避免覆盖用户配置。
init:
	@if [ ! -f .env ]; then \
		cp .env.example .env; \
		key=$$(openssl rand -hex 32); \
		sed -i.bak "s|^CTX_KEK=.*|CTX_KEK=$$key|" .env && rm -f .env.bak; \
		echo "created .env with a fresh CTX_KEK"; \
	fi

build:
	CGO_ENABLED=0 go build -trimpath -o bin/qclip ./cmd/qclip

icon:
	$(PYTHON) assets/icon.py
	iconutil -c icns assets/AppIcon.iconset -o macapp/Resources/AppIcon.icns

app:
	./macapp/build.sh

# 装到 /Applications 再启动：图标、权限、开机启动都依赖"它是个正常的 .app"。
# 直接跑 dist 里的二进制会导致 Dock 显示通用图标，辅助功能授权也容易对不上。
install: app
	rm -rf "/Applications/QClip.app"
	cp -R "dist/QClip.app" "/Applications/QClip.app"
	-open "/Applications/QClip.app"

# 首次安装用的 DMG：双击挂载后把 QClip 拖进 Applications。
# 自动更新仍然用 make release 产出的 zip；DMG 不参与更新链路。
dmg:
	./scripts/make-dmg.sh

# 更新签名密钥：只需要做一次。私钥必须在发布机器上备份好，丢了就没法给
# 已安装的旧版本发更新了（旧版本只认这一把公钥）。
keys:
	go run ./cmd/qclip-release keygen -out keys

# 打包、签名、生成 latest.json。参数透传，例如：
#   make release ARGS="--publish local --base-url https://qclip.example.com/releases"
#   make release ARGS="--publish github"
#   make release ARGS="--publish s3://bucket/qclip --base-url https://cdn.example.com/qclip"
release:
	./scripts/release.sh $(ARGS)

# 常用发布目标的短命令。额外的 notes/merge 之类还是走 ARGS：
#   make release-github ARGS='--notes-file docs/releases/0.3.0.md'
release-github:
	./scripts/release.sh --publish github $(ARGS)

release-local:
	@test -n "$(BASE_URL)" || { echo "usage: make release-local BASE_URL=https://qclip.example.com/releases [ARGS=...]"; exit 1; }
	./scripts/release.sh --publish local --base-url "$(BASE_URL)" $(ARGS)

release-s3:
	@test -n "$(S3)" || { echo "usage: make release-s3 S3=s3://bucket/prefix BASE_URL=https://cdn.example.com/prefix [ARGS=...]"; exit 1; }
	@test -n "$(BASE_URL)" || { echo "release-s3 also needs BASE_URL (public HTTPS URL of that prefix)"; exit 1; }
	./scripts/release.sh --publish "$(S3)" --base-url "$(BASE_URL)" $(ARGS)

# Go 签名 ↔ Swift 验签的交叉自检，不需要启动 App。
update-selftest:
	./scripts/update-selfcheck.sh

# App 内嵌 MCP 读本机缓存，不需要 GUI / 服务端。
mcp-local-check:
	./scripts/mcp-local-check.sh

# 本地跑一遍 CI 会跑的检查（数据库测试没有 CTX_TEST_DSN 时会自动跳过，
# 想连库跑完整版用 make test）。CI 里同一套逻辑见 .github/workflows/ci.yml。
check:
	@files="$$(git ls-files '*.go')"; \
	if [ -z "$$files" ]; then exit 0; fi; \
	unformatted="$$(gofmt -l $$files)"; \
	if [ -n "$$unformatted" ]; then \
	  echo "gofmt needed on:" >&2; echo "$$unformatted" >&2; exit 1; \
	fi
	go vet ./...
	go test ./... -count=1
	./scripts/update-selfcheck.sh
	@for f in scripts/*.sh macapp/build.sh; do bash -n "$$f" || exit 1; done

db:
	docker compose up -d db

# 本地库备份：任何"清理数据"的动作之前先跑一次。
# 命名卷让容器重建不丢库，但误删卷仍会丢，所以备份是最后一道。
db-backup:
	@set -euo pipefail; \
	 mkdir -p backups; \
	 out="backups/ctx-$$(date +%Y%m%d-%H%M).sql.gz"; \
	 docker compose exec -T db pg_dump -U ctx ctx | gzip > "$$out" \
	   || { rm -f "$$out"; echo "备份失败（db 容器在运行吗？）" >&2; exit 1; }; \
	 echo "saved to $$out"

run:
	@test -n "$(CTX_KEK)" || { echo "缺少 CTX_KEK：先运行 make init（或把它写进 .env）"; exit 1; }
	@CTX_ADDR=$(CTX_ADDR) \
	CTX_DATABASE_URL=$(CTX_DATABASE_URL) \
	CTX_PUBLIC_URL=$(CTX_PUBLIC_URL) \
	CTX_BLOB_DIR=$(CTX_BLOB_DIR) \
	CTX_KEK=$(CTX_KEK) \
	go run ./cmd/qclip serve

# 一键本地测试：SQLite + 前台服务 + 打印 App 接入步骤。
quickstart:
	./scripts/quickstart.sh

# 自动验证设备码登录全流程（SQLite，无 GUI）。
smoke-device-login:
	./scripts/smoke-device-login.sh

# 单机 SQLite：不需要 docker/postgres，适合个人使用。
run-sqlite:
	@test -n "$(CTX_KEK)" || { echo "缺少 CTX_KEK：先运行 make init（或把它写进 .env）"; exit 1; }
	@CTX_ADDR=$(CTX_ADDR) \
	CTX_DATABASE_URL= \
	CTX_SQLITE_PATH=$(CTX_SQLITE_PATH) \
	CTX_PUBLIC_URL=$(CTX_PUBLIC_URL) \
	CTX_BLOB_DIR=$(CTX_BLOB_DIR) \
	CTX_KEK=$(CTX_KEK) \
	go run ./cmd/qclip serve

token:
	@test -n "$(CTX_KEK)" || { echo "缺少 CTX_KEK：先运行 make init（或把它写进 .env）"; exit 1; }
	@CTX_DATABASE_URL=$(CTX_DATABASE_URL) CTX_KEK=$(CTX_KEK) \
	go run ./cmd/qclip token $${NAME:-device} $${READ_ONLY:+--read-only}

token-sqlite:
	@test -n "$(CTX_KEK)" || { echo "缺少 CTX_KEK：先运行 make init（或把它写进 .env）"; exit 1; }
	@CTX_DATABASE_URL= CTX_SQLITE_PATH=$(CTX_SQLITE_PATH) CTX_KEK=$(CTX_KEK) \
	go run ./cmd/qclip token $${NAME:-device} $${READ_ONLY:+--read-only}

# 默认用 SQLite 跑（每个测试一个临时文件），不需要先起 Postgres。
test:
	go test ./...

# 显式跑 Postgres 版：会把测试库建在 compose 的 db 容器里。
test-postgres:
	@docker compose exec -T db psql -U ctx -d ctx -tAc "select 1 from pg_database where datname='ctx_test'" | grep -q 1 \
	  || docker compose exec -T db createdb -U ctx ctx_test
	CTX_TEST_DSN=$(CTX_TEST_DSN) go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

# ---- Docker（单机 / 内网）----

up:
	docker compose up -d --build

# 单容器 SQLite 栈（无 Postgres）。
up-sqlite:
	docker compose -f docker-compose.sqlite.yml up -d --build

down-sqlite:
	docker compose -f docker-compose.sqlite.yml down

logs-sqlite:
	docker compose -f docker-compose.sqlite.yml logs -f qclip

down:
	docker compose down

logs:
	docker compose logs -f qclip

ps:
	docker compose ps

restart:
	docker compose restart qclip

docker-config:
	docker compose config

docker-token:
	docker compose exec qclip qclip token $${NAME:-device} $${READ_ONLY:+--read-only}

docker-passwd:
	docker compose exec qclip qclip passwd

# 导出当前生效的主密钥：优先容器里的 CTX_KEK，否则读自动生成的 /data/kek。
docker-kek:
	@set -euo pipefail; \
	 mkdir -p backups; \
	 out="backups/kek-$$(date +%Y%m%d-%H%M)"; \
	 kek="$$(docker compose exec -T qclip printenv CTX_KEK || true)"; \
	 if [ -n "$$kek" ]; then \
	   printf '%s\n' "$$kek" > "$$out"; \
	 else \
	   docker compose exec -T qclip cat /data/kek > "$$out" \
	     || { rm -f "$$out"; echo "导出失败：容器没在运行，或者既没有 CTX_KEK 也没有 /data/kek" >&2; exit 1; }; \
	 fi; \
	 chmod 600 "$$out"; \
	 echo "master key saved to $${out}（离线保存，别和数据库备份放在一起）"

docker-backup:
	@set -euo pipefail; \
	 mkdir -p backups; \
	 out="backups/qclip-$$(date +%Y%m%d-%H%M).sql.gz"; \
	 docker compose exec -T db pg_dump -U ctx ctx | gzip > "$$out" \
	   || { rm -f "$$out"; echo "备份失败（db 容器在运行吗？）" >&2; exit 1; }; \
	 echo "saved to $$out"; \
	 echo "别忘了 make docker-kek 导出主密钥"

docker-restore:
	@set -euo pipefail; \
	 test -n "$(FILE)" || { echo "usage: make docker-restore FILE=backups/qclip-YYYYMMDD-HHMM.sql.gz"; exit 1; }; \
	 test -f "$(FILE)" || { echo "no such file: $(FILE)"; exit 1; }; \
	 gunzip -c "$(FILE)" | docker compose exec -T db psql -U ctx -d ctx; \
	 echo "restored from $(FILE)"

# ---- Docker（公网 / Caddy TLS）----

prod-up:
	@test -f deploy/.env || { echo "缺少 deploy/.env：cp deploy/.env.example deploy/.env 后填 CTX_DOMAIN / ACME_EMAIL / POSTGRES_PASSWORD"; exit 1; }
	$(PROD_COMPOSE) up -d --build

prod-down:
	@test -f deploy/.env || { echo "缺少 deploy/.env，无法解析 compose 配置"; exit 1; }
	$(PROD_COMPOSE) down

prod-logs:
	@test -f deploy/.env || { echo "缺少 deploy/.env，无法解析 compose 配置"; exit 1; }
	$(PROD_COMPOSE) logs -f qclip

prod-ps:
	@test -f deploy/.env || { echo "缺少 deploy/.env，无法解析 compose 配置"; exit 1; }
	$(PROD_COMPOSE) ps

prod-config:
	@test -f deploy/.env || { echo "缺少 deploy/.env：cp deploy/.env.example deploy/.env 后填好再试"; exit 1; }
	$(PROD_COMPOSE) config

mcp-config: build
	./bin/qclip mcp-config

clean:
	rm -rf bin data

# 部署（Docker / Docker Compose）

按场景选：

| 场景 | 文件 | 数据库 | 对外端口 |
|---|---|---|---|
| 个人 / 单机 | `docker-compose.sqlite.yml` | SQLite 文件 | `127.0.0.1:8787` |
| 本机 / 内网 / 家庭服务器 | 根目录 `docker-compose.yml` | 容器内 Postgres 17 | `127.0.0.1:8787` + `127.0.0.1:5433`（本机 CLI 连库用） |
| 公网 VPS + 域名 | `deploy/docker-compose.prod.yml` | 容器内 Postgres 17 | 只有 Caddy 的 80/443 |

三种拓扑都用同一个镜像，不需要在宿主机装 Go。SQLite 适合个人使用；
多人共享、需要多进程或更大检索规模时用 Postgres。

前置：

- Docker Engine 24+ / Docker Desktop 4.30+（带 Compose v2）
- Docker Compose **v2.24+**（根 compose 用了 `env_file: required: false`）
- 公网部署还需要一个域名，A/AAAA 记录已指向 VPS，且 80/443 可达

### 镜像源

国内网络直接访问 Docker Hub 经常超时 / Bad Gateway，所以 compose 默认把
`postgres`、`alpine`、`golang`、`caddy` 指向 DaoCloud 公共镜像：

```text
docker.m.daocloud.io/library/<image>
```

海外或想用官方源时：

```bash
QCLIP_REGISTRY_MIRROR=docker.io docker compose up -d --build
# 或写进 .env：
# QCLIP_REGISTRY_MIRROR=docker.io
```

单独 `docker build` 时用：

```bash
docker build --build-arg REGISTRY=docker.m.daocloud.io -t qclip .
```

`qclip` 镜像本身仍然是本地构建，不走镜像仓库。

---

## 1. 快速开始（本机 / 内网）

```bash
git clone <repo> qclip && cd qclip

docker compose up -d --build
# 或者：make up
```

不需要先写 `.env`。首次启动会自动：

1. 建数据库表（迁移在启动时跑）
2. 生成一把主密钥，写到数据卷的 `/data/kek`
3. 不创建任何账号 —— 打开网页，第一个账号自动成为 owner
4. 打开左侧「接入 Agent」：macOS 默认「App 本地 MCP」（读 App 本机缓存、无 token）；其他系统用「CLI 桥」，也可切到直连 HTTP

```bash
open http://127.0.0.1:8787
```

查看状态与日志：

```bash
docker compose ps
docker compose logs -f qclip
```

### 让局域网设备访问

默认只监听 `127.0.0.1`（不把未加密的服务暴露到网络）。手机/平板要访问时：

```bash
# .env（可以没有，追加即可）
echo 'QCLIP_BIND=0.0.0.0:8787' >> .env
# 签名链接需要知道真实地址，否则 MCP 里的下载链接会指向 127.0.0.1
echo 'CTX_PUBLIC_URL=http://192.168.1.10:8787' >> .env

docker compose up -d
```

> 局域网访问走明文 HTTP，仅限可信网络。对公网请用下一节。

### 只有一台机器 / 个人使用：SQLite

不需要 Postgres，一个容器 + 一个 `.db` 文件：

```bash
docker compose -f docker-compose.sqlite.yml up -d --build
# 或：make up-sqlite
open http://127.0.0.1:8787
```

- 数据在 `qclip-sqlite-data` 卷：`/data/qclip.db`、`/data/blobs`、`/data/kek`（`CTX_SQLITE_PATH=/data/qclip.db`）
- 首次启动自动建表、生成 KEK
- 只支持单实例：不要让多个 qclip 进程同时写同一个 db 文件
- 多租户/多人共享建议用 Postgres：SQLite 没有 Postgres RLS，只有应用层 `tenant_id` 过滤
- 检索在 Go 内存里过滤，适合几千到几万条；更大规模换 Postgres
- SQLite 文件本身不加密（内容字段是密文，标题/摘要/检索 token 是明文）；用 FileVault/LUKS 保护整盘

本地开发也可以不用 Docker：

```bash
make init
make run-sqlite     # CTX_SQLITE_PATH=./data/qclip.db
```

---

## 2. 公网部署（VPS + 域名 + 自动 TLS）

`deploy/` 下的栈包含 Caddy，负责申请/续期证书；qclip 与 Postgres 不发布任何端口。

### 2.1 配置

```bash
cp deploy/.env.example deploy/.env
$EDITOR deploy/.env
```

至少改三项：

```dotenv
# 只写域名，不要带 https://
CTX_DOMAIN=clip.example.com
# 证书过期提醒邮箱
ACME_EMAIL=you@example.com
# 建议：openssl rand -hex 16
POSTGRES_PASSWORD=<随机串>
```

### 2.2 启动

```bash
make prod-up
# 等价于：
# docker compose -f deploy/docker-compose.prod.yml up -d --build
```

第一次启动 Caddy 会申请证书，通常 10–30 秒：

```bash
make prod-logs
# 看到 "certificate obtained successfully" 即可
```

打开 `https://<你的域名>`，创建管理员账号。

### 2.3 为什么必须走 Caddy

- cookie 的 `Secure` 标志依赖 `X-Forwarded-Proto: https`，Caddy 已配置
- 明文暴露 8787 会让会话 cookie 和 bearer token 在公网裸奔
- Caddy 顺带加了 HSTS、`nosniff`、`Referrer-Policy`

---

## 3. 主密钥（KEK）

KEK 加密每个租户的 DEK，DEK 再加密内容。**KEK 丢了，库里所有内容都解不开，
备份也救不回来。**

### 优先级

```
CTX_KEK 环境变量  >  CTX_KEK_FILE 文件  >  自动生成（仅当 CTX_KEK_AUTOGEN=1）
```

compose 的默认行为：

- 没有 `.env` 或 `.env` 里 `CTX_KEK` 为空 → 首次启动生成到数据卷的 `/data/kek`
- `.env` 里设了 `CTX_KEK` → 直接使用它（`docker compose` 会通过 `env_file` 传进容器）
- 显式指定文件 → 设 `CTX_KEK_FILE`，例如 Docker secret：`/run/secrets/qclip_kek`

### 导出并离线保存

```bash
# 单机栈
make docker-kek          # 保存到 backups/kek-YYYYMMDD-HHMM，权限 600

# 生产栈
docker compose -f deploy/docker-compose.prod.yml exec -T qclip cat /data/kek \
  > qclip-kek.txt
chmod 600 qclip-kek.txt
```

把文件挪到密码管理器 / 离线介质。**不要**和数据库备份放在同一块盘上。

### 想显式固定密钥

```bash
# repo 根目录 .env
echo "CTX_KEK=$(openssl rand -hex 32)" >> .env
docker compose up -d
```

固定之后容器会优先使用 `.env` 里的 `CTX_KEK`，不再读写 `/data/kek`
（之前自动生成的文件仍留在卷里，但会被忽略）。`make docker-kek` 会导出
当前真正生效的那把密钥。

> 换 KEK 等于清空数据。迁移机器时先恢复旧 KEK，再起服务。

---

## 4. 日常操作

```bash
make ps                # 容器状态
make logs              # 跟随 qclip 日志
make restart           # 重启 qclip（不重建）
make down              # 停止并删除容器，保留数据卷
make docker-token NAME=laptop   # 在容器里签发设备令牌
make docker-passwd              # 修改登录密码
```

> 给 Agent 用的令牌请用 `--read-only`（或在网页「接入 Agent」里生成）：
> `docker compose exec qclip qclip token agent --read-only`。

> `make docker-*` 只操作根目录的单机栈；生产栈用 `make prod-*` 或
> `docker compose -f deploy/docker-compose.prod.yml ...`。
> `docker compose down -v` 会连数据卷一起删 —— 那是删库操作。

### 升级

```bash
git pull
make docker-backup     # 先备份
make up                # 重建并启动；迁移在启动时自动执行
```

生产栈用 `make prod-up`。镜像 tag 默认是 `local` / `prod`，需要保留旧镜像时
用 `QCLIP_VERSION=0.2.1` 指定。

### 对象存储（建议）

把密文 blob 放到 S3 兼容存储（R2 / MinIO / OSS / AWS）。写在 repo 根目录 `.env`：

```dotenv
CTX_BLOB_PROVIDER=s3
CTX_BLOB_S3_ENDPOINT=<S3 端点>
CTX_BLOB_S3_REGION=auto            # R2 用 auto，S3/OSS 填实际区域
CTX_BLOB_S3_BUCKET=qclip-blobs
CTX_BLOB_S3_ACCESS_KEY=...
CTX_BLOB_S3_SECRET_KEY=...
CTX_BLOB_S3_PATH_STYLE=true        # MinIO / 部分 R2 端点需要
```

```bash
docker compose up -d
docker compose logs qclip | grep "blob storage"
# impl=s3:<bucket>
```

桶不可访问时只告警，时间线与检索不受影响；也可以之后在网页「管理 → 存储」里改。

---

## 5. 备份与恢复

需要备份这几样东西（Postgres 与 SQLite 二选一）：

| 内容 | 位置 | 命令 |
|---|---|---|
| 数据库（密文 + 元数据） | `pgdata` 卷 | `make docker-backup` |
| SQLite 数据库 | `qclip-sqlite-data` 卷的 `/data/qclip.db` | 停服后连 `-wal`/`-shm` 一起拷 |
| 附件密文 | `ctxdata` 卷（或 S3） | 用 S3 生命周期/版本策略，或打包卷 |
| 主密钥 | `/data/kek` 或 `.env` 的 `CTX_KEK` | `make docker-kek` |

```bash
make docker-backup     # backups/qclip-YYYYMMDD-HHMM.sql.gz
make docker-kek        # backups/kek-YYYYMMDD-HHMM
```

恢复数据库（先停掉 qclip，只起数据库，恢复完再启动）：

```bash
make down
docker compose up -d db
make docker-restore FILE=backups/qclip-20261204-1200.sql.gz
make up
```

恢复后确认 KEK 与备份时一致，否则密文解不开（表现为登录后看不到内容或
`envelope: authentication failed`）。

本地卷附件（未用 S3 时）：

```bash
# 备份
docker run --rm -v qclip_ctxdata:/data -v "$PWD/backups":/backup docker.m.daocloud.io/library/alpine:3.22 \
  tar czf /backup/blobs-$(date +%F).tgz -C /data blobs
# 恢复
docker run --rm -v qclip_ctxdata:/data -v "$PWD/backups":/backup docker.m.daocloud.io/library/alpine:3.22 \
  tar xzf /backup/blobs-$(date +%F).tgz -C /data
```

卷名前缀取决于 clone 目录名（默认 `qclip_`）；用 `docker volume ls` 确认。

SQLite 备份（停服后拷贝，避免 WAL 写到一半）：

```bash
docker compose -f docker-compose.sqlite.yml stop qclip
docker run --rm \
  -v qclip_qclip-sqlite-data:/data \
  -v "$PWD/backups":/backup docker.m.daocloud.io/library/alpine:3.22 \
  sh -c 'cp /data/qclip.db* /backup/'
docker compose -f docker-compose.sqlite.yml start qclip
```

恢复时停服、把 `qclip.db` / `qclip.db-wal` / `qclip.db-shm` 放回卷里的 `/data`，
再启动。KEK 必须与备份时一致。

---

## 6. 配置项

容器内的服务端仍读 `CTX_*` 环境变量。compose 负责把容器需要的那几项
覆盖成容器内网值（数据库地址、监听地址、blob 目录、KEK 文件），
其余都可以写在 `.env` 里。

| 变量 | 默认 | 说明 |
|---|---|---|
| `CTX_KEK` | 空 | 主密钥；空则用 `CTX_KEK_FILE` |
| `CTX_KEK_FILE` | `/data/kek`（compose 设置） | 主密钥文件 |
| `CTX_KEK_AUTOGEN` | `1`（compose 设置） | 文件不存在时自动生成 |
| `CTX_SQLITE_PATH` | 空 | SQLite 数据库路径；与 `CTX_DATABASE_URL` 二选一 |
| `CTX_DATABASE_URL` | 空 | Postgres DSN 或 `sqlite:///path`；与 `CTX_SQLITE_PATH` 二选一 |
| `CTX_PUBLIC_URL` | `http://127.0.0.1:8787` | 对外地址，拼签名链接 |
| `CTX_TTL_HOURS` | `168` | transient 保留小时数 |
| `CTX_MAX_UPLOAD_MB` | `50` | 单条上限 |
| `CTX_MAX_INLINE_KB` | `256` | 超过则走 blob 接口 |
| `CTX_BOOTSTRAP_HANDLE` | `default` | 预置管理员用户名（配合密码） |
| `CTX_BOOTSTRAP_PASSWORD` | 空 | 预置管理员密码；仅空库时生效 |
| `CTX_BLOB_*` | 本地目录 | 对象存储配置，见上一节 |
| `QCLIP_BIND` | `127.0.0.1:8787` | **仅根 compose**：宿主机监听地址 |
| `QCLIP_VERSION` | `dev` / `prod` | 镜像 tag 与二进制版本 |
| `POSTGRES_PASSWORD` | `ctx-dev-only`（根） | 生产栈必填 |
| `CTX_DOMAIN` / `ACME_EMAIL` | 无 | **仅生产栈**，Caddy 用 |

`CTX_BOOTSTRAP_*` 适合 CI：第一次启动直接建好管理员，跳过网页初始化。
密码至少 8 位，只在租户表为空时生效。

---

## 7. 排错

**端口被占**

```
Error response from daemon: Bind for 127.0.0.1:8787 failed: port is already allocated
```

改 `QCLIP_BIND=127.0.0.1:8788`，或停掉占用 8787 的进程。

**qclip 反复重启**

```bash
docker compose ps
docker compose logs qclip
```

常见原因：

- `CTX_KEK_FILE /data/kek does not exist` → `CTX_KEK_AUTOGEN` 被设成了 0，改回 1 或提供 `CTX_KEK`
- `cannot parse key` → `/data/kek` 损坏，从离线备份恢复
- `a new master key was generated ..., but the database already has N account(s)` →
  数据卷里没有旧 KEK（例如把数据库备份恢复到新机器）。把备份的主密钥写进
  `.env` 的 `CTX_KEK` 或放回 `/data/kek`，再启动；不要用新生成的密钥继续。
  确实要丢弃旧数据从头开始时，才用 `docker compose down -v` 一并删掉数据卷。
- `password authentication failed for user "ctx"` → 卷已初始化后改了 `POSTGRES_PASSWORD`。
  要么改回旧密码，要么进库执行 `ALTER USER ctx PASSWORD '<新密码>';`
- `/data` 权限错误（bind mount 时）→ 容器内是 UID 10001：
  `sudo chown -R 10001:10001 ./data`

**数据库不健康**

```bash
docker compose logs db
```

`pg_isready` 不过时 qclip 不会启动（`depends_on: condition: service_healthy`）。

**Caddy 拿不到证书**

- DNS 是否已生效：`dig +short <域名>`
- 80/443 是否被防火墙/安全组挡住
- 已有别的 web server 占用 80：`ss -lntp | grep -E ':(80|443)'`

**Compose 报 `env_file` 不支持**

升级 Docker Compose 到 v2.24+；或者删掉 `docker-compose.yml` 里的
`env_file` 段，把需要的 `CTX_*` 直接写进 `environment`。

**忘记密码**

```bash
make docker-passwd
```

---

## 8. 上线检查清单

- [ ] 只有 Caddy 的 80/443 对外（`ss -lntp`），8787 / 5433 不对公网
- [ ] `https://域名/` 能打开，证书有效
- [ ] 未登录访问 `/v1/items` 返回 401
- [ ] 管理员密码是强密码
- [ ] `make docker-kek` 导出的主密钥已离线保存（与数据库备份分开）
- [ ] 数据库与附件有定时备份，且做过一次恢复演练
- [ ] 对象存储桶为私有，Block Public Access 已开，AK/SK 只含 `tenants/*` 的 Put/Get/Delete
- [ ] 桶默认加密为 SSE-KMS（AWS / MinIO / OSS / COS）或确认 R2 默认静态加密；理由与取舍见 [ADR-005](adr-005-s3-encryption.md)
- [ ] 已用 `aws s3 cp` 直接取一个 blob，确认是密文（`strings` 搜不到原文）
- [ ] 日志、数据库备份、release 包使用独立桶，不与用户 blob 混放
- [ ] `docker compose logs qclip` 无持续报错

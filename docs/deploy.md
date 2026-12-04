# 公网部署

目标：一台 VPS + 一个域名，全程 TLS，只有 80/443 对外。

## 0. 前置

- 域名 A 记录指向 VPS
- VPS 已装 Docker / Docker Compose
- **先备份 `CTX_KEK`**：它丢了等于所有内容永久不可读

## 1. 拉代码并配置

```bash
git clone <repo> ctx-inbox && cd ctx-inbox
cp .env.example .env
sed -i "s/^CTX_KEK=.*/CTX_KEK=$(openssl rand -hex 32)/" .env
# 生产必须改这三项
#   CTX_DATABASE_URL  → 由 compose 覆盖，不用管
#   POSTGRES_PASSWORD → 在 deploy/.env 里设
#   CTX_PUBLIC_URL    → https://你的域名
```

在 `deploy/` 下再建一个 `.env`：

```bash
echo "POSTGRES_PASSWORD=$(openssl rand -hex 16)" > deploy/.env
```

## 2. 改域名

`deploy/Caddyfile` 里把 `ctx.example.com` 换成你的域名（两处：站点地址和 email）。

## 3. 起服务

```bash
cd deploy
docker compose -f docker-compose.prod.yml up -d --build
docker compose -f docker-compose.prod.yml logs -f qclip
```

首次启动会打印 **账号密码 + bootstrap token**，只打印一次：

```
level=WARN msg="fresh database: credentials created ..." handle=default password=xxxx token=yyyy
```

## 4. 首次登录

浏览器打开 `https://你的域名/`，用 `default` + 打印出来的密码登录（`default` 是自动创建的 owner/管理员），
然后**立刻改密码**：

```bash
docker compose -f docker-compose.prod.yml exec qclip qclip passwd
```

## 5. 之后

- 添加家人：管理 → 成员 → 添加成员
- 调保留时长：管理 → 时间线遗忘
- 客户端（CLI / Mac App / MCP）仍用 token，在管理 → 设备与令牌里签发

## 对象存储（强烈建议）

VPS 的磁盘不是放附件的地方。把密文 blob 放 S3 兼容存储：

```bash
# deploy/.env 或服务端 .env
CTX_BLOB_PROVIDER=s3
CTX_BLOB_S3_ENDPOINT=<r2/minio/oss 的 S3 端点>
CTX_BLOB_S3_REGION=auto            # R2 用 auto，S3/OSS 填实际区域
CTX_BLOB_S3_BUCKET=ctx-blobs
CTX_BLOB_S3_ACCESS_KEY=...
CTX_BLOB_S3_SECRET_KEY=...
CTX_BLOB_S3_PATH_STYLE=true        # MinIO / 部分 R2 端点需要
```

启动日志会打印 `blob storage configured impl=s3:<bucket>`；桶不可访问时只告警，时间线与检索不受影响。

## 备份

```bash
# 数据库（只含密文与元数据；没有 KEK 打不开）
docker compose -f docker-compose.prod.yml exec -T db \
  pg_dump -U ctx ctx | gzip > backup-$(date +%F).sql.gz
# 密文 blob：如果用对象存储，交给桶自己的版本/生命周期策略；
# 本地存储时才需要打包：
# docker run --rm -v ctx-inbox_ctxdata:/data -v $PWD:/backup alpine \
#   tar czf /backup/blobs-$(date +%F).tgz -C /data blobs
```

**KEK 必须单独离线保存**，不要和备份放在一起。

## 检查清单

- [ ] 只有 80/443 对外（`ss -lntp`）
- [ ] `https://域名/` 能打开且证书有效
- [ ] 未登录访问 `/v1/items` 返回 401
- [ ] 默认密码已修改
- [ ] `CTX_KEK` 已离线备份
- [ ] 备份定时任务已配置

# ADR-005：S3 静态加密的边界与落地

- **状态**：提议（2026-12）
- **相关**：[spec-v1.md](spec-v1.md) §1.2 / §1.4、[ADR-001](adr-001-storage.md)、[docs/deploy.md](deploy.md) §4
- **问题**：希望"通过 S3 访问也看不到真正的对象数据"。云桶自带的加密能不能做到？做不到的话，QClip 该怎么补？

## 结论先行

1. **云桶的 SSE-S3 / SSE-KMS 做不到"有 S3 读权限也看不到"。** 它们加密的是存储介质，S3 在 `GET` 时会自动解密；有 `s3:GetObject` + `kms:Decrypt` 的人（以及云厂商自己）看到的仍是明文。SSE 防的是磁盘/快照失窃和合规检查，不是"桶管理员"。
2. **唯一能让"只有 S3 凭据"打不开的桶级选项是 SSE-C**：密钥随每次请求提供，S3 只存加盐 HMAC，不存密钥。但它有明确的代价（AWS 2026-04 起新桶默认禁用、控制台不可用、预签名必须带签名头、密钥丢失即数据永久丢失、各家支持不一），不适合作为 QClip 的默认方案。
3. **针对 S3/云存储这一层，QClip 其实已经做到了**：大对象在 CLI / macOS App 里先用每对象 CEK 做 AES-256-GCM，再把密文上传到 S3。直接 `aws s3 cp` 下来看到的是 `nonce || ciphertext || tag`，不是原文。**但这对 QClip 服务端/数据库管理员，以及能访问云主机的云管理员不成立**——服务端会拿到 CEK、持有 KEK，DB 里还有明文的标题/摘要/检索 token，见 §1.1 和 §2.6。
4. **但这是"约定"，还不是"保证"**：`POST /v1/blobs` 接收任意字节且不校验格式；S3 层没有配置/校验服务端加密；对象键里的 UUIDv7 还会泄露创建时间。只要有一个客户端 bug 或第三方调用方直接传明文，明文就会静静躺在桶里。
5. **建议**：以**客户端信封加密**作为唯一权威保证（已有，补齐协议校验）；S3 层启用**默认 SSE-KMS** 作为纵深防御；用桶策略、KMS 策略、版本化/日志做运维加固。**不引入 SSE-C，不做完整 E2EE**（除非产品明确改口径）。

一句话：**"S3 里是不是密文"不该由桶来回答，而应由写入协议来保证；桶的 SSE 只是第二层。但它只回答 S3 层，不回答"服务端管理员能不能看"。**

---

## 1. 需求与威胁模型

把"通过 S3 访问"拆成几种真实攻击者，结论完全不同：

| # | 场景 | 攻击者拿到什么 | 客户端加密（现状） | SSE-S3 | SSE-KMS | SSE-C | 说明 |
|---|---|---|---|---|---|---|---|
| 1 | 桶被误公开 / AK-SK 泄露 | 只读对象 | ✅ 看到密文 | ❌ 自动解密 | ⚠️ 还需 `kms:Decrypt` | ✅ 无密钥打不开 | 最常见 |
| 2 | 云厂商内部 / 磁盘 / 快照 | 存储介质或内部权限 | ✅ | ✅ | ✅（厂商持有 CMK） | ✅（厂商无密钥） | SSE 的主场 |
| 3 | 云账号管理员（有 KMS 权限） | `GetObject` + `Decrypt` | ✅ | ❌ | ❌ | ✅ | SSE-KMS 防不住 |
| 4 | 拿到 DB 备份 | `items.cek_wrapped` | ✅ 没有 KEK 解不开 | — | — | — | 与 S3 无关 |
| 5 | 拿到 DB + KEK，或拿到服务端 root | 全部 | ❌ 服务端能解 | ❌ | ❌ | ⚠️ 取决于密钥放哪 | 只有 E2EE 能防 |
| 6 | 拿到 S3 写权限 | 可覆盖/删除 | ⚠️ GCM 能发现篡改，但可用性受损 | — | — | — | 靠版本化/Object Lock |

**本次的目标是第 1、2 类**（S3/云存储侧看不到内容），不是第 5 类。第 5 类需要完整 E2EE，和 v1.1 "服务端可解密、可索引、可摘要"的口径冲突，见 §5.4。

**明确不承诺**（沿用 spec §1.4）：对象大小、上传时间、租户归属、对象数量这些元数据，S3 侧仍然可见。SSE 只加密对象数据，不加密对象元数据（[AWS 文档](https://docs.aws.amazon.com/AmazonS3/latest/userguide/ServerSideEncryptionCustomerKeys.html)、[COS 文档](https://cloud.tencent.com/document/product/436/18145)都写明了这一点）。QClip 没有往 S3 写用户自定义 metadata，但对象键本身仍带信息（见 §2.4）。

### 1.1 "管理员"的四种含义

"任何管理员都看不到"这句话必须先拆开，否则很容易把 S3 层的密文误当成服务端层的保证。

| 管理员 | 能拿到什么 | 当前密文是否保护 | 说明 |
|---|---|---|---|
| 云 / S3 存储管理员 | 桶里的对象、对象键、大小、时间、SSE 配置 | ✅ 对象体是密文；❌ 元数据可见 | 本次要防的对象 |
| 数据库只读管理员 | `items` / `threads` / `blobs` 全表 | ⚠️ 正文是密文；❌ `title` / `summary` / `search_tokens` 是明文派生 | 见 §2.6 |
| QClip 服务端 root / 云主机管理员 | DB + `CTX_KEK` / `/data/kek` + 进程内存 | ❌ 可以解任意租户的内容 | 不是 E2EE，防不住 |
| 应用内 owner（只有网页/API 权限） | 自己租户 + 成员列表 + 存储配置 | ✅ 不能通过 API 读别的租户；⚠️ 可 `POST /v1/tenants` 用已知密码建新成员（只影响新账号）；若同时有服务器权限则等同上一行 | 见 §2.6 |

关键结论：**客户端加密只把"云/S3 管理员"挡在外面；它挡不住"服务端/DB 管理员"，因为服务端本来就要解密。** spec §1.4 已经写明"不承诺服务端看不到明文"，这不是实现遗漏，是 v1.1 的口径。要挡住服务端/DB 管理员，只有 E2EE，见 §5.5。

---

## 2. 现状核查（以当前工作区代码为准）

### 2.1 内容是怎么进 S3 的

只有一条路径会写对象存储：`items.blob_key`。

| 通道 | 谁加密 | 落到哪 | 代码 |
|---|---|---|---|
| `text` / `content_b64` | 服务端现场生成 CEK 加密 | Postgres `content_ct` | `internal/httpapi/api.go:353-382` |
| `content_ct`（客户端加密） | CLI / App | Postgres `content_ct` | `internal/httpapi/api.go:384-407` |
| `blob_key`（服务端中转） | 客户端先加密，`POST /v1/blobs` 原样落盘 | S3 / 本地目录 | `internal/cli/cli.go:210-256`、`macapp/Sources/ClipboardCapture.swift:59-92`、`internal/httpapi/api.go:633-657` |
| `blob_key`（预签名直传） | 客户端先加密，PUT 到预签名 URL | S3 | `internal/httpapi/admin.go:107-144` |

关键点：`internal/blob/s3.go:76-110` 的 `Put` 只做三件事——落临时文件、算 SHA-256、`PutObject`。它**不加密、不校验内容**，`ContentType` 固定 `application/octet-stream`。所以"S3 里是密文"完全取决于调用方先加密。

CLI 的加密在 `internal/cli/cli.go:210-219`：

```go
itemID := id.New()
cek, err := envelope.NewKey()
ct, err := envelope.Seal(cek, data, []byte(itemID))
```

macOS App 在 `ClipboardCapture.swift:59-92` 用 CryptoKit 做同一件事，AAD 同样是 item id。

### 2.2 密文格式与密钥层级

`internal/envelope/envelope.go:62-91`：

- 算法 AES-256-GCM；
- 密文 = `nonce(12) || ciphertext || tag(16)`；
- AAD = item id；
- CEK（32B）每条随机；CEK 用租户 DEK 包裹；DEK 用服务端 KEK 包裹后入库（`internal/store/store.go:277`、`internal/store/access.go:111-129`）。

这带来两个当前就成立的性质：

1. **S3 只读**：没有 CEK，GCM 解不开；CEK 不在 S3，在 Postgres（且被 DEK 包裹）。
2. **对象搬移**：把密文从 item A 挪到 item B，AAD 不匹配 → `ErrOpen`。

### 2.3 读取路径

`internal/store/access.go:106-134`：先 `envelope.Open(dek, cek_wrapped, tenant|id)` 拿 CEK，再 `envelope.Open(cek, ciphertext, itemID)`。S3 的 `Read` 只是把字节取回来，SSE 对它是透明的。

### 2.4 对象键与元数据

`internal/blob/s3.go:80` 和 `internal/blob/blob.go:67`：

```
tenants/<tenant-id>/<uuid>
```

`<uuid>` 来自 `internal/id/id.go` 的 UUIDv7，前 48 位是毫秒时间戳。所以有桶读权限的人即使看不到内容，也能从 key 得到：

- 这是哪个租户的对象（租户 UUID 前缀）；
- 对象大概是什么时候创建的（UUIDv7 时间戳 + `Last-Modified`）；
- 租户的对象数量与大小分布。

这在 spec §1.4 的"不承诺元数据隐藏"范围内，但如果要把 S3 侧的信息压到最低，可以改（见 §5.3）。

### 2.5 当前缺什么

| 缺口 | 后果 | 证据 |
|---|---|---|
| `POST /v1/blobs` 不校验"是不是密文" | 客户端 bug / 第三方调用方传明文，明文会进 S3；创建 item 时也不校验，直到第一次读取才 GCM 失败 | `internal/httpapi/api.go:633-657` |
| 预签名直传完全不经过服务端 | 同上，且服务端在 item 创建时只 `Head` 大小，不看内容 | `internal/httpapi/api.go:409-445` |
| S3 配置没有 SSE 字段 | 桶如果没开默认加密，连"介质加密"都没有；QClip 也不会提醒 | `internal/blob/factory.go:21-39`、`internal/httpapi/storage.go:70-90` |
| 没有桶策略/权限的代码或文档约束 | 误配公开桶、AK 权限过大时无告警 | 当前仅在 `docs/deploy.md:346` 有一行 checklist |
| 没有端到端测试证明 S3 字节 ≠ 明文 | 回归时无法发现 | 现有测试只覆盖 envelope 单元 |

### 2.6 数据库里的明文派生数据（重要）

即使 `content_ct` 是密文，下面这些字段是明文的；有 DB 读权限、没有 KEK 的人也能看到大量内容：

| 字段 | 内容 | 来源 |
|---|---|---|
| `items.title` | 文本/链接的首行（CLI 截 120/200 字）；图片/文件的文件名 | `internal/cli/cli.go:635-653`、`macapp/Sources/CtxClient.swift:278-289` |
| `items.summary` | 标题 + 正文前 2 句（≤140 字）+ 5 个关键词 | `internal/store/index.go:58-66`、`internal/summarize/summary.go:22-45` |
| `items.search_tokens` | 标题 + 正文的分词（≤1MB 内容，最多 20 万字符） | `internal/store/index.go:42-70` |
| `items.source_url` / `source_app` / `mime` / `bytes` | 来源 URL、来源 App、类型、大小 | `internal/httpapi/api.go:342-350` |
| `threads.summary` | 线程摘要 | `internal/store/schema.sql:91-100` |

`sensitivity=no_agent` 会跳过索引（`internal/store/index.go:44-48`），但 `title` 仍然明文，且这只针对被标记的条目。**所以"DB 管理员看不到正文"目前不成立**；"DB 管理员看不到标题/摘要/关键词"也不成立。

**核查结论**：正常路径（CLI / macOS App）下，S3 里已经是密文；但"永远不会有明文"目前是**约定**，不是**被强制和验证的不变量**。同时，**DB 里的明文派生数据让"管理员看不到别人复制的东西"这个目标在服务端/DB 层不成立**。这两件事要分开看。

---

## 3. 云桶到底提供了什么

### 3.1 四种模式

| 模式 | 密钥在哪 | S3 `GET` 时谁解密 | 有 S3 读权限的人看到什么 | 备注 |
|---|---|---|---|---|
| **SSE-S3 / SSE-OSS / SSE-COS** | 云厂商托管 | S3 自动 | **明文** | 防介质失窃，不防读权限 |
| **SSE-KMS** | 云 KMS 的 CMK（客户管理或厂商管理） | S3 调 KMS 解密 | 有 `kms:Decrypt` 就是**明文**；没有则 403 | 可做密钥策略、轮换、审计；有请求配额/费用 |
| **SSE-C** | 客户每次请求携带 | S3 用请求里的密钥解密 | **没有密钥就打不开** | S3 只存加盐 HMAC；密钥丢失 = 数据丢失 |
| **客户端加密（QClip 现状）** | 客户端 / 应用 | 客户端 / 应用 | **密文** | 与桶无关；换桶、迁移都不影响 |

补充：

- **DSSE-KMS**（AWS）：双层 KMS 加密，合规场景用，仍然是"有 KMS 权限就能解"。
- **S3 Bucket Key**（AWS）：降低 SSE-KMS 的 KMS 调用费用，不改变信任边界。
- **对象元数据**：SSE 不加密 metadata；不要往 S3 metadata 里放标题、来源 URL 等敏感字段（QClip 目前没放）。

### 3.2 各厂商支持矩阵

| 能力 | AWS S3 | Cloudflare R2 | MinIO（AIStor/社区） | 阿里云 OSS | 腾讯云 COS |
|---|---|---|---|---|---|
| 默认静态加密 | ✅ 2023-01-05 起新对象默认 SSE-S3 | ✅ 所有对象和 metadata 默认 AES-256，Cloudflare 托管密钥 | 需配置 KMS/KES | 需配置 SSE-KMS 或 SSE-OSS | 需配置 SSE-COS / SSE-KMS |
| SSE-S3（厂商托管密钥） | ✅ | 默认即此类（不单独暴露开关） | ✅ | ✅（SSE-OSS） | ✅（SSE-COS） |
| SSE-KMS（客户 CMK） | ✅ + DSSE-KMS | ❌ 未见 CMK 模式 | ✅（MinIO KMS / KES） | ✅ | ✅ |
| SSE-C（客户每次带密钥） | ✅，但 **2026-04 起新桶默认禁用**，需显式开 `BlockedEncryptionTypes=NONE`；控制台不支持 | ✅ | ✅，要求 HTTPS | ❌（官方文档只列 SSE-KMS / SSE-OSS） | ✅，控制台不支持 |
| 预签名 + SSE | 默认加密自动生效；SSE-C 需把加密头签进 URL，且客户端每次带密钥 | 预签名支持；SSE-C 同样要带头 | 支持 | 支持默认加密 | 文档明确：预签名上传不能用 SSE-COS |
| 适合 QClip 的默认选择 | SSE-KMS + 桶默认加密 | 客户端加密（默认 EAR 只是厂商层） | SSE-KMS | SSE-KMS 或客户端加密 | SSE-KMS |

**读表要点**：

- "桶自带加密"通常指**介质加密**，对拥有读权限的调用方是透明的；它不能满足"通过 S3 访问看不到"。
- 只有 **SSE-C** 和**客户端加密**能改变"只有 S3 凭据能不能读"的答案。
- 各家对 SSE-C 的支持和限制不一致，把它做成 QClip 的默认可移植方案不现实。

---

## 4. 方案对比

| 维度 | A. 只开 SSE-S3 / SSE-KMS | B. SSE-C | C. 客户端加密 + 校验（现状强化） | D. 完整 E2EE |
|---|---|---|---|---|
| 防"桶只读凭据" | ❌（KMS 除外） | ✅ | ✅ | ✅ |
| 防"云厂商/介质" | ✅ | ✅ | ✅ | ✅ |
| 防"服务端被攻破" | ❌ | ⚠️ 取决于密钥存放 | ❌（服务端能解） | ✅ |
| 预签名直传 | ✅ | ⚠️ 需客户端持密钥/签名头，基本要放弃或改代理 | ✅ | ✅（但共享/索引要重做） |
| 运维复杂度 | 低 | 高 | 中 | 很高 |
| 迁移/换桶 | 无影响 | 每个对象绑定密钥，迁移要带密钥 | 无影响 | 无影响 |
| 与现有代码冲突 | 无 | `Put/Get/Head/Presign` 全要带密钥 | 需要协议版本 | 需要重做索引/摘要/共享 |
| 建议 | **作为第二层** | 仅特殊合规部署 | **作为第一层（采纳）** | 暂不重启 |

### 为什么不是 B（SSE-C）

1. **AWS 2026-04 起新桶默认禁用 SSE-C**，要专门开；控制台不能上传/修改 SSE-C 对象。
2. **预签名直传会变得很别扭**：SSE-C 的 URL 必须把 `x-amz-server-side-encryption-customer-*` 头签进签名，客户端每次 PUT/GET 都要带密钥；这等于把长期密钥分发到每个设备。要么放弃直传改服务端代理，要么每设备持有密钥——两者都比现在差。
3. **密钥丢失 = 对象永久打不开**；轮换要对每个对象做 self-copy。
4. **阿里云 OSS 官方文档只列了 SSE-KMS / SSE-OSS，没有 SSE-C**；COS 也有控制台/预签名限制，方案不可移植。
5. **它防不住服务端被攻破**：QClip 服务端必须持有 SSE-C 密钥才能读，攻破服务端仍然全解。它真正的价值是"存储管理员和应用管理员职责分离"，QClip 当前没有这种组织需求。

### 为什么不是 D（完整 E2EE）

spec v1.1 已经明确放弃"服务端不可解密"，因为服务端要做索引、摘要、共享授权。真要做 E2EE，需要：

- 客户端生成并保存长期密钥，CEK 用客户端密钥包裹，服务端永远拿不到 CEK；
- 共享要改成"用接收方公钥重包裹"，跨租户检索基本不可行；
- 丢失设备 = 丢失内容，需要 recovery kit；
- 现有的 BM25 索引、摘要、agent 只读能力都要重新设计。

这是产品口径变更，不是一次安全加固。**本次不做**；如果将来要做，另开 ADR。

---

## 5. 推荐方案

### 5.0 分层

```
第 0 层（边界）：把 QClip 服务端 / KEK / DB 放在云管理员碰不到的地方（§5.6）
第 1 层（权威）：客户端信封加密 —— S3 里只有密文
第 2 层（纵深）：桶默认 SSE-KMS —— 介质/快照也有加密
第 3 层（运维）：桶策略 + KMS 策略 + 版本化 + 日志 + 最小权限
第 4 层（验证）：启动校验 + 端到端测试 + 直连 S3 的验收脚本
```

原则：**不要用第 2 层去替代第 1 层**。SSE 配置可能被人改掉、桶可能被换掉，而客户端加密跟着数据走。**如果第 0 层不成立（服务端就在云管理员的地盘上），第 1 层只能防 S3 管理员，防不住云管理员**——他可以直接读 KEK 或进程内存。

### 5.1 P0：桶侧加固（不改协议，0.5–1 天）

优先在 IaC / 云控制台做，QClip 应用只读校验。原因：预签名直传不经过应用，只有桶默认加密能覆盖它。

**必做：**

1. **专用桶**：`qclip-blobs` 只放密文 blob；发布包、数据库备份、日志各用独立桶。
2. **Block Public Access**：禁止任何匿名读；桶 ACL 关闭。
3. **默认加密 = SSE-KMS**：专用 CMK，开启 S3 Bucket Key；不要用 `aws/s3` 默认密钥（无法做细粒度 key policy）。
4. **TLS-only**：桶策略 `Deny` 当 `aws:SecureTransport=false`。
5. **最小权限 IAM**：QClip 角色只允许 `s3:PutObject` / `s3:GetObject` / `s3:DeleteObject` on `arn:aws:s3:::qclip-blobs/tenants/*`；不需要 `ListBucket`；禁止 `s3:*`。
6. **KMS key policy**：只有 QClip 角色能 `kms:GenerateDataKey` / `kms:Decrypt`；人类管理员走 break-glass 角色并留痕；开启 CloudTrail。
7. **版本化 + 生命周期**：防误删/覆盖；transient 对象按 TTL 过期；非当前版本设短保留。
8. **访问日志**：S3 server access log 或 CloudTrail data events；日志桶用 SSE-S3（AWS 文档明确：日志目标桶用 SSE-KMS 可能收不到日志）。
9. **备份桶单独加密**：数据库备份、blob 归档放独立桶，开 Object Lock（合规模式）或至少版本化 + MFA delete。

**关于桶策略强制加密头的坑**：

- 如果你写 `Deny PutObject if Null s3:x-amz-server-side-encryption`，**预签名 PUT 不会自动带这个头**，会被 403。
- 二选一：
  - **推荐**：依赖桶默认加密 + 启动时 `GetBucketEncryption` 校验；策略只做 TLS/公开访问/权限限制。
  - 或者：用 minio-go 的 `PresignHeader` 把 `x-amz-server-side-encryption: aws:kms` 和 key id 签进 URL，客户端 PUT 时带同样的头；这要改客户端协议，收益不大。

**不要做的事**：

- 不要用 SSE-S3 冒充"看不到明文"；它只是介质加密。
- 不要把 SSE-C 作为默认；理由见 §4。
- 不要把 `s3:ListBucket` 给应用；QClip 没有列桶需求。
- 不要把 release 包和用户 blob 混在一个桶；release 是公开产物，会破坏桶策略的最小权限。

### 5.2 P1：把"只存密文"变成协议（2–3 天）

目标：即使客户端有 bug，服务端也能拒绝把明文写进 S3。

**格式 v2（建议）**：

```
magic   "QCLB"        4B
version 0x02           1B
alg     0x01 (AES-GCM) 1B
nonce                  12B
ciphertext             nB
tag                    16B
```

- AAD = `header(6B) || item id`；格式头因此也被 GCM 认证，改版本/算法会直接 `ErrOpen`。租户绑定已经由"CEK 用该租户 DEK 包裹"保证，不需要再塞 tenant id 进 AAD。
- 旧数据（v1，无头）继续可读：`OpenAuto` 先看前 4 字节是不是 `QCLB`，不是就按 v1 解析。
- `sha256` / `bytes` 改为对**完整 v2 字节**计算；服务端 `Head` 校验大小。

**服务端强制**：

1. `POST /v1/blobs`：peek 前 8 字节，不是 `QCLB` 就 400 `blob must be sealed`；这样中转路径不可能落明文。
2. 预签名路径：在 `POST /v1/items` 里，对 `blob_key` 做一次 **Range GET 前 8 字节**（给 `blob.Storage` 加 `ReadRange`），不是 `QCLB` 就拒绝。成本是一次很小的读，换来的是一条可测试的不变量。
3. 新客户端在创建 item 时带 `"blob_format": "v2"`；老服务端因为 `DisallowUnknownFields` 会明确报错，避免"新客户端 + 老服务端"静默写出 v2 但读不回。部署顺序：**先服务端，后客户端**。
4. 不建议服务端再包一层加密：内容已经是密文，再包一层只防"客户端 bug"，却增加一次全量加解密和密钥管理；用格式校验 + GCM 已经够。**备选方案**是服务端在 `Put` 前用租户密钥再封一层，S3 只存服务端密文——它能把"任何经服务端的字节"都变成密文，但预签名路径仍绕过，读要拆两层，密钥仍在服务端（防不住服务端被攻破），收益只是防客户端 bug，成本高于格式校验，因此不采纳。

**最严格模式**（如果连"客户端可能传明文"都不接受）：关闭 `/v1/blobs/presign`，所有 blob 强制走服务端中转，由服务端校验 magic（或重新加密）。代价是大文件要占服务端带宽和临时磁盘；QClip 上限 50MB，通常可接受，但会失去"服务端不中转大文件"的设计目标。这个开关可以做成实例级配置（`CTX_BLOB_ALLOW_PRESIGN=false`），默认保持开启。

**边界说明**：magic 校验能挡住"误传明文"，挡不住"恶意客户端伪造头"——恶意客户端本来就有权上传自己的数据，且伪造头的内容在读取时会 GCM 失败。要防这一类，只能服务端解密验证（读全量、接触明文）或关闭直传由服务端重新加密；这属于"防恶意租户"，不是本 ADR 的 S3 机密性目标。

**客户端改动**：

- CLI `internal/cli/cli.go`：`envelope.SealBlob(cek, data, itemID)`；
- macOS `ClipboardCapture.swift`：`AES.GCM.seal` 后拼 6 字节头；
- 未来 iOS / 浏览器上传：复用同一格式；
- 测试：`SealBlob` → `Put` → 读回字节，断言以 `QCLB` 开头、不含原文；篡改任意一位 → `ErrOpen`；把密文换到另一个 item → 失败。

### 5.3 P2：密钥与元数据（1–2 天）

- **KEK 托管**：生产环境不要把 KEK 长期放在 `.env`；用云 KMS 解封（启动时 `kms:Decrypt` 一次，内存缓存），或至少 `0600` 文件 + 离线备份。当前 `CTX_KEK` / `CTX_KEK_FILE` 的语义不变，只换来源。
- **轮换**：租户 DEK 轮换不需要重加密 blob，只需把该租户所有 `cek_wrapped` 用新 DEK 重包；KEK 轮换则重包所有 DEK。写一个 `qclip rotate-dek` / 后台任务，带 dry-run 和审计。
- **对象键去时间戳**：blob 的 `<uuid>` 改用 UUIDv4（随机），或 `HMAC(instance_salt, tenantID)` 作为前缀、随机后缀。这样 S3 列表不再泄露精确创建时间和租户 UUID。注意：现有对象键不能改，只对新对象生效；读取按 `blob_key`，不受影响。
- **大小泄露**：GCM 只增加 28 字节（v2 增加 34 字节），对象大小几乎等于原文大小。如果这是不可接受的元数据泄露，需要填充到固定块大小（如 4KB 的倍数），代价是存储和带宽；按 spec §1.4，当前不做。
- **内存/日志**：确认请求日志不打印 body / `cek`；Go 无法保证清零，但避免把 CEK 放进错误信息、metrics、trace。

### 5.4 可选的 P3：SSE-C / E2EE

- **SSE-C**：只在"存储管理员与应用管理员必须职责分离"的部署里考虑。前提是放弃或代理预签名直传、接受 AWS 新桶默认禁用、有密钥托管和轮换方案。不是产品默认。
- **E2EE**：需要产品重新定义"服务端可索引/可摘要"的边界，另开 ADR；不要在本次安全加固里夹带。

### 5.5 如果目标是"任何管理员都看不到"

那本 ADR 的方案不够，需要改产品口径，做 E2EE：

- 客户端生成并保管租户/用户密钥；CEK 用客户端公钥或客户端主密钥包裹，服务端只存 `cek_wrapped`，永远不接收明文 CEK；
- 服务端不再做 BM25/摘要，检索和摘要改到客户端（或本地 bridge）；
- 共享改为用接收方公钥重包裹 CEK；撤销仍然是删授权 + 不再给新密钥；
- agent 只能通过本地 bridge（持有密钥）读，不能直连服务端；
- 设备丢失/换机需要 recovery kit，否则内容永久丢失；
- 代价：现有 Web 端、MCP 直连、服务端搜索、摘要都要重做。

在 E2EE 之前，只能做"降低暴露面"，不能做"保证"：

1. 删除 `POST /v1/tenants` 的"owner 直接建号并设密码"路径，强制邀请制（`internal/httpapi/settings.go:85-126`）；
2. `title` / `summary` / `search_tokens` / `source_url` 不落明文（加密存储，或读取时现算）；
3. KEK 放 KMS，DB 管理员和 KMS 权限分离；
4. 给敏感条目一个"不索引、不摘要、标题用占位"的模式。

这些能防"DB 备份泄露"和"随手翻库"，但防不住拿到服务端 root 的人——只要服务端能解密，root 就能。要写进对外承诺，只能上 E2EE。

### 5.6 最省事的解法：把信任边界画在云外

如果威胁模型是"S3 管理员 + 云平台管理员"，而 QClip 服务端也跑在同一家云上，那么当前方案有一个根本问题：**云管理员能碰到运行解密服务的机器**。他不需要破解 S3，直接读 `/data/kek`、DB 或进程内存就行。

所以在"不改代码"的前提下，最有效的做法是**拆分信任域**：

```text
┌─────────────── 可信域（你自己的机器 / NAS / 家里）───────────────┐
│  qclip server + Postgres + KEK(/data/kek)                       │
│  只有你能登录；云管理员碰不到                                     │
└──────────────────────────┬──────────────────────────────────────┘
                           │ TLS（只发密文）
┌──────────────────────────▼──────────────────────────────────────┐
│  不可信域（云）: S3 / R2 / OSS 桶                                 │
│  只有 tenants/<id>/<uuid> 的密文 + 对象元数据                       │
└─────────────────────────────────────────────────────────────────┘
```

这样：

- S3 / 云存储管理员：看到密文；
- 云平台管理员：只能看到密文和网络流量（TLS），看不到 KEK / DB / 内存；
- 代价：服务端要有一台你能控制的机器；可用性、带宽、备份由你负责；
- **TLS 也要在可信域终止**：不要用云上的 Caddy / Nginx 反代或会解密的 CDN；那等于把明文交给云。用可信域内的 Caddy、WireGuard / Tailscale，或云上只做 L4/TCP 转发；
- **注意**：这里的"云外"指不在任何你不信任的云上。把服务端从 A 云搬到 B 云，只是换了信任对象，没有消除"云管理员"——B 云的管理员仍能看到明文；
- **注意**：DB 也必须在可信域。如果 DB 用云托管，`title` / `summary` / `search_tokens` 仍会泄露；备份、日志同理。

如果服务端必须放在云上（没有自己的机器），那"云管理员"就等同于"服务端 root"，只有 E2EE（§5.5）能防；KMS 分域、加密 DB 字段只能提高门槛，不能保证——因为运行中的服务端必须能解密，云管理员可以用它当解密 oracle。

---

## 6. 落地清单

| 优先级 | 文件/位置 | 改动 | 工作量 | 风险 |
|---|---|---|---|---|
| P0 | 云 IaC / 控制台 | 专用桶、默认 SSE-KMS、TLS-only、Block Public、版本化、日志、最小权限 | 0.5–1d | 低；注意日志桶用 SSE-S3 |
| P0 | `docs/deploy.md` | 增加"桶安全基线"清单和验收命令 | 0.5d | 无 |
| P0.5 | `internal/blob/s3.go`、`internal/blob/factory.go`、`internal/httpapi/storage.go` | 增加 `sse_mode` / `kms_key_id` 配置；`PutObjectOptions.ServerSideEncryption`；启动时 `GetBucketEncryption` 校验（`require_sse` 时可拒绝启动） | 1d | 低；R2 可能不支持该 API，需按 provider 跳过 |
| P0.5 | `internal/web/app.js`、`internal/web/index.html` | 存储表单加 SSE 模式/KMS key（可选，也可只走环境变量） | 0.5d | 低 |
| P1 | `internal/envelope/envelope.go` | `SealBlob` / `OpenAuto`，v2 头 + v1 兼容 | 0.5d | 中；格式变更 |
| P1 | `internal/blob/blob.go`、`internal/blob/s3.go` | `ReadRange(ctx, key, off, n)`（Local 用 `ReadAt`，S3 用 `SetRange`） | 0.5d | 低 |
| P1 | `internal/httpapi/api.go` | `/v1/blobs` 校验 magic；`/v1/items` 预签名路径 Range 校验；`blob_format` 字段 | 1d | 中；版本顺序 |
| P1 | `internal/cli/cli.go`、`macapp/Sources/ClipboardCapture.swift` | 输出 v2；`blob_format: v2` | 0.5d | 中；需服务端先上 |
| P1 | `internal/envelope/*_test.go`、`internal/httpapi/*_test.go` | 密文格式/篡改/搬移/明文拒绝测试 | 1d | 低 |
| P2 | `internal/store/*`、CLI | DEK/KEK 轮换任务；对象键改 v4 | 1–2d | 中；需迁移脚本 |
| P3 | — | SSE-C 或 E2EE | 另评估 | 高 |

**建议节奏**：先做 P0（当天就能把桶的"介质加密 + 权限"补齐），再做 P0.5（让应用能校验桶），P1 跟下一个客户端版本一起发。P1 不做也不影响"正常路径 S3 里是密文"这一事实；它解决的是"例外路径"和"可验证性"。

---

## 7. 验收标准

### 7.1 手工验证（对现有部署）

```bash
# 1) 桶的默认加密
aws s3api get-bucket-encryption --bucket "$BUCKET"

# 2) 随便取一个 blob，确认不是明文
KEY=$(aws s3api list-objects-v2 --bucket "$BUCKET" --prefix tenants/ --max-items 1 \
      --query 'Contents[0].Key' --output text)
aws s3 cp "s3://$BUCKET/$KEY" - | xxd | head -4
# 期望：前几个字节是随机 nonce（v1）或 "QCLB"（v2），不是可读文本
aws s3 cp "s3://$BUCKET/$KEY" - | strings | grep -i "你的测试明文" && echo "FAIL: plaintext found" || echo "OK: no plaintext"

# 3) 对象的加密状态（若用 SSE-KMS）
aws s3api head-object --bucket "$BUCKET" --key "$KEY" \
  --query '{SSE:ServerSideEncryption,KMS:SSEKMSKeyId}'
```

### 7.2 负例

- 用 `curl` 往 `POST /v1/blobs` 传一段明文 → 必须 400（P1 后）。
- 把 item A 的 blob 字节复制到 item B 的 key，再用 B 的 CEK 读 → 必须 `ErrOpen`。
- 用租户 A 的 token 读租户 B 的 blob/item → 必须 404/403。
- 桶策略：不带 TLS 的 PUT、匿名 GET、非 QClip 角色的 GET → 必须 403。
- KMS：非 QClip 角色调用 `Decrypt` → 必须 AccessDenied。
- 预签名直传 + 桶默认 SSE-KMS → 上传成功，`HeadObject` 显示加密；不能因为默认加密而 403。

### 7.3 自动化

- `internal/envelope`：`SealBlob`/`OpenAuto` 的格式、篡改、v1 兼容测试。
- `internal/blob`：用 fake `Storage` 断言 `Put` 收到的字节以 `QCLB` 开头（P1 后）。
- `internal/httpapi`：`/v1/blobs` 明文拒绝；`/v1/items` 预签名 mock 的 Range 校验。
- 可选：CI 起一个 MinIO，跑"上传 → 直接 GET → 断言无明文"的集成测试。

---

## 8. 风险与回滚

| 风险 | 影响 | 缓解 |
|---|---|---|
| P1 版本顺序错（新客户端 + 老服务端） | 上传成功但读不回 | 服务端先上；`blob_format` 触发老服务端 400；客户端提示升级 |
| 旧 v1 数据 | 不能强制 magic | `OpenAuto` 兼容 v1；只对新建 item 强制 v2 |
| SSE-KMS 费用/限流 | 上传延迟、KMS 配额 | 开 S3 Bucket Key；监控 KMS `Throttling`；必要时回退 SSE-S3（仍满足介质加密） |
| 桶策略写死加密头 | 预签名 PUT 403 | 不改策略，靠默认加密 + 启动校验；或 `PresignHeader` |
| R2/OSS 不支持 `GetBucketEncryption` | 启动校验误报 | provider 能力探测，失败只 warn；R2 本来就默认加密 |
| 对象键改格式 | 老对象读不到 | 只改新对象；读取按 DB 里的 `blob_key`，不重新拼 |
| SSE-C 密钥丢失 | 数据永久不可读 | 不默认启用；若启用，密钥进 KMS/离线备份，做轮换演练 |

**回滚**：P0 是桶配置，改回默认加密/策略即可；P0.5 的 `require_sse` 可关；P1 保留 v1 读取，服务端回滚后旧数据仍可读，新 v2 数据在旧服务端读不了——所以 P1 的回滚要连同客户端一起，或保留 `OpenAuto` 的向下兼容版本。

---

## 9. 明确不做 / 不承诺

- **不做完整 E2EE**：服务端仍能解密（spec v1.1 口径），因此"拿到服务端 root + KEK"仍能读内容。要防这一类，只能改产品口径。
- **不隐藏元数据**：对象大小、时间、租户分组、数量在 S3 侧仍可见；P2 的随机 key/填充只是可选增强。
- **不承诺"任何管理员看不到"**：当前只有云/S3 管理员被密文挡住；服务端/DB 管理员仍可解密，DB 里还有明文标题/摘要/检索 token，见 §1.1 / §2.6 / §5.5。要对外承诺这一点，必须上 E2EE。
- **不承诺防住"能碰云主机"的云管理员**：如果服务端、DB 或 KEK 在云管理员可访问的范围内，他不需要破解 S3，直接读密钥/内存即可。解法是把服务端/KEK/DB 移出云（§5.6），或上 E2EE；SSE 帮不上忙。
- **不把 SSE 当访问控制**：SSE-KMS 不是"只有 QClip 能读"的保证；真正的访问控制是桶策略 + IAM + KMS key policy，真正的机密性是客户端加密。
- **不默认用 SSE-C**：除非有明确的"存储管理员不可信"合规要求，并接受预签名/运维代价。
- **不把 release 包放进 blob 桶**：公开产物会迫使桶策略放宽。

---

## 10. 参考

- AWS S3 SSE-C（含 2026-04 默认禁用、控制台不支持、预签名限制）：<https://docs.aws.amazon.com/AmazonS3/latest/userguide/ServerSideEncryptionCustomerKeys.html>
- AWS S3 指定 SSE-C（含预签名 URL 行为、桶策略示例）：<https://docs.aws.amazon.com/AmazonS3/latest/userguide/specifying-s3-c-encryption.html>
- AWS S3 默认加密（2023-01-05 起 SSE-S3）：<https://docs.aws.amazon.com/AmazonS3/latest/userguide/default-bucket-encryption.html>
- AWS S3 SSE-KMS（`kms:Decrypt`、Bucket Key、加密上下文）：<https://docs.aws.amazon.com/AmazonS3/latest/userguide/UsingKMSEncryption.html>
- Cloudflare R2 静态加密（AES-256，含 metadata，Cloudflare 托管密钥）：<https://developers.cloudflare.com/r2/reference/data-security/>
- Cloudflare R2 SSE-C：<https://developers.cloudflare.com/r2/examples/ssec/>
- Cloudflare R2 预签名 URL：<https://developers.cloudflare.com/r2/api/s3/presigned-urls/>
- 阿里云 OSS 数据加密（SSE-KMS / SSE-OSS / 客户端加密）：<https://help.aliyun.com/en/oss/user-guide/data-encryption/>
- 腾讯云 COS 服务端加密（SSE-COS / SSE-KMS / SSE-C）：<https://cloud.tencent.com/document/product/436/18145>
- MinIO AIStor SSE（SSE-KMS / SSE-S3 / SSE-C）：<https://docs.min.io/aistor/installation/linux/server-side-encryption/>

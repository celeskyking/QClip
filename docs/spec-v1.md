# QClip — v1.1 架构与规格

> 代号 `ctx`。定位：**一个人和 TA 的 agent 共用的上下文收件箱**。
> 人写入、agent 只读；默认私有、显式共享；传输全加密、存储可解密、租户强隔离；Brain 跑在自有云服务器。
>
> v1.1 变更：安全模型按"传输加密 + 租户隔离"重写，放弃严格 E2EE（不再要求服务端不可解密），
> 因此删除 MK_local / T1 加密分级 / recovery kit，恢复"N 个租户共用一个实例"的方案。

## 0. 非目标

- 不做系统级剪贴板全量同步
- 不做多人实时协同、不做公开内容市场、不做音视频转写
- 不做"全量自动向量化"（只有 promoted 才处理）

## 1. 安全模型

三层，口径写死，避免后面扯皮：

### 1.1 传输加密（硬要求）

- 对外只有 443，TLS 1.3（最低 1.2），ACME 自动续期；边缘直接拒绝明文回退。
- HSTS（`max-age=31536000; includeSubDomains`），`:80` 只留 ACME 挑战。
- 上传走短时预签名 URL（≤5 分钟），签名绑定租户前缀与最大体积。
- 令牌只走 `Authorization` header，**不进 query string、不进日志**。
- 移动端开 ATS（iOS）/ `cleartextTrafficPermitted=false`（Android）；CLI 校验证书，不提供 `-k`。
- 内网服务间走 docker 网络；跨主机才上 mTLS。

### 1.2 静态加密

- 磁盘：VPS 开 LUKS（或云盘加密），密钥由云厂商 KMS 或本地文件托管。
- 应用层：**每租户一把 DEK**（32B），每条 item 一把 CEK（32B），CEK 用 DEK 包裹，内容用 CEK 做 AES-256-GCM。DEK 用服务端 KEK 包裹后入库。
- 目的有三个，都不依赖"服务端不可解密"：
  1. 拖库（拿到 DB 备份）也读不出内容；
  2. **crypto-shredding**：删租户 = 删 DEK，密文立刻变成永久垃圾，比逐条删除可靠；
  3. 换存储/迁移时不用担心明文扩散。

### 1.2.5 认证与会话

| 调用方 | 凭据 | 说明 |
|---|---|---|
| 浏览器 | 会话 cookie | HttpOnly + SameSite=Lax + Secure（TLS 时）；7 天有效；服务端可撤销 |
| CLI / App / agent | Bearer device token | 长期令牌，可随时在管理页撤销 |

- 密码：PBKDF2-HMAC-SHA256（60 万轮 + 16 字节盐），只存哈希。
- 会话：令牌 32 字节随机，库里只存 SHA-256；退出即撤销，每次请求现查库。
- CSRF：cookie 认证的写操作必须带 `X-Ctx-Csrf: 1`（自定义头会触发 CORS 预检）。
- 暴力破解：按 (IP, handle) 计数，5 次失败后指数退避（30s → 15min 上限）。
- 账号枚举：账号不存在 / 未设密码 / 密码错，对外统一返回同一个 401 文案。
- 邀请：只有 owner 可发；token 32 字节随机、库里只存 SHA-256；一次性（事务内 `update ... returning` 消费）、7 天有效、可撤销；接受端点按 IP 限流。
- 页面加固：CSP `default-src 'none'` + 同源脚本样式、`X-Frame-Options: DENY`、无内联代码。

### 1.3 租户隔离（主战场）

"家人/同事之间不能随便看到"是这一层的目标。手上有八道闸，任何一道单独失效都不该导致泄露：

| # | 闸 | 做法 |
|---|---|---|
| 1 | 认证 | token 绑定 `(tenant_id, device_id)`，短 TTL + refresh，可撤销 |
| 2 | 数据 | 所有表带 `tenant_id`；Postgres RLS 策略强制；应用层查询构造器单点注入 |
| 3 | 密钥 | 每租户 DEK；跨租户刷 id 也解不开密文 |
| 4 | 对象存储 | key 固定 `tenants/{tid}/...`；预签名只由服务端针对已校验租户签发 |
| 5 | ID | UUIDv7，不可枚举；绝不自增 |
| 6 | 缓存/队列/索引 | Redis key、job、pgvector 全部带 tenant 作用域，禁止全局 key |
| 7 | 共享 | 唯一合法的跨租户读路径：`grants` 表显式授权 + 只读 + 可撤销 |
| 8 | 测试 | **跨租户负例测试进 CI**：拿 A 的 token 读 B 的资源，必须 404/403 |

第 8 条最重要。隔离不是设计出来的，是测出来的——RLS 写错一行，前面七道闸全白搭。

### 1.4 明确不承诺的

- 不承诺"服务端看不到明文"（VPS 供应商理论上能读内存）
- 不承诺防住拿到 root 的攻击者
- 不承诺元数据隐藏（大小、时间、谁发给谁，服务端可见）

## 2. 部署拓扑

```
 手机 iOS/Android            Mac（开发 / 重计算 / 本地缓存）        云 VPS                          R2
 ┌──────────────┐          ┌────────────────────────┐          ┌──────────────────────┐      ┌──────────┐
 │ 分享扩展      │          │ 菜单栏 + 全局快捷键      │          │ edge: Caddy (TLS)     │      │ 密文 blob │
 │ 本地加密队列  │─────────▶│ stdio MCP 代理(可选)     │─────────▶│ qclip  (API/索引/RLS)  │─────▶│ 预签名直传│
 │ 最近 50 条缓存│  HTTPS   │ 重任务 worker            │  HTTPS   │ ctx-mcp (HTTPS)       │      └──────────┘
 └──────────────┘          └────────────────────────┘          │ ctx-ai (embedding)    │
                                                                │ postgres + pgvector   │
                                                                │ openviking (可选)     │
                                                                └──────────────────────┘
```

- **VPS 是唯一 7×24 节点**：收件、索引、轻量 AI、对外 MCP。
- **Mac 是可选的重计算节点**：醒着时从队列领长文摘要、OpenViking 摄入这类活。
- **R2 只存密文**，预签名直传，`qclip` 不经手大文件。

**为什么又回到"单实例多租户"**：上一版为了密码学隔离主张一租户一容器，但跨实例共享要额外做加密信封投递，成本高。现在隔离要求降到"授权隔离"，RLS + 每租户 DEK 就够，而且共享在同库内就是一条 grant 记录。真到要招待陌生人那天，再把租户拆成容器——schema 已经是 tenant 化的，迁移不返工。

## 3. 密钥层级

```
KEK            服务端主密钥，来自环境变量 / age 文件 / 云 KMS
 └─ DEK        每租户一把，KEK 包裹后入库
     └─ CEK    每条 item 一把随机，DEK 包裹；内容用 CEK 做 AES-256-GCM
```

- 共享：不重加密，靠授权校验 + 同库读取。共享是"授权"不是"复制"，`grant` 撤销即刻生效。
- 轮换：KEK 轮换只重包 DEK；DEK 轮换重包该租户所有 CEK（几千条秒级）。
- **不再有 recovery kit**，也就没有"丢钥匙就全没了"的用户体验灾难 —— 这是放弃严格 E2EE 换来的最大实际收益。

## 4. 读写路径

**捕获（手机）**
```
选内容 → 本地拦截规则 → 生成 CEK 加密 → 预签名 PUT 密文得 blob_key
      → POST /v1/items（元数据 + 包裹后的 CEK）→ 返回 id
      → 本地缓存最近 50 条（加密）
```

**agent 读取（Claude Code 在 Mac）**
```
stdio 代理 ──HTTPS──▶ ctx-mcp: recent() 返回索引卡
                        ↓ 选中后
                      get(id) → 服务端解密 → 明文（标注 untrusted）
```

**写回剪贴板（人按快捷键 / 命令行）**
```
qclip copy <id> ──HTTPS──▶ GET /v1/items/{id}/content → 服务端解密
              └───────▶ 写入系统剪贴板 → 在任意 App 里 Cmd+V
```

这一条是产品的主干，不是附属功能：**inbox 是记忆，剪贴板是手**。只有"存进去"和"读出来"两条腿都在，才替代得了原来的复制粘贴。

服务端不参与剪贴板写入——那是客户端能力，各平台差异极大：

| 平台 | 文本 | 文件 / 图片 |
|---|---|---|
| macOS | `pbcopy` | 菜单栏 App 已用 NSPasteboard 解决；CLI 仍只能退化成路径 |
| Linux | `wl-copy` / `xclip` | 只能退化成路径文本 |
| Windows | `clip` | 只能退化成路径文本 |

实测 `osascript` 的几种"设剪贴板为文件"写法会**静默产生一个空剪贴板**——比失败更糟，所以 CLI 不采用，文件类退化为"把落盘路径放进剪贴板"。真正要支持 `Cmd+V` 直接粘出附件，必须由 M1.5 的托盘 App 调 NSPasteboard，这是原生代码才能做的事。

## 5. 同步与一致性

- item 创建后不可变 → **追加式 op log**：`create / promote / share / delete / tag`，带 `(device_id, seq)`。
- 设备各自维护 watermark，拉增量；离线捕获进本地加密队列，恢复后补传。
- 冲突：LWW（时间戳 + device_id tiebreak）；删除永远优先。
- 幂等：客户端生成 `client_op_id`，重放不重复。

## 6. AI

CPU-only 的 VPS 跑不动大模型，拆两级：

| 任务 | 位置 | 说明 |
|---|---|---|
| embedding（bge-m3 类 ONNX） | VPS | 每块 50–150ms |
| 一句话摘要 + 分类 | VPS，1–4B 量化 | 异步 30–60s 可接受 |
| 长文结构化摘要、多文档综述 | Mac worker | 队列领取 |
| OpenViking 摄入 | Mac（推荐）或 ≥16G VPS | 吃内存 |
| 第三方 LLM API | **按租户开关，默认关** | 开了在条目上打 `sent_to` 标记 |

即使现在允许服务端解密，第三方 API 仍是把内容送出你自己的边界，所以要按租户显式开启并留痕。

## 7. MCP

- **远程**：`https://ctx.example.com/mcp`，streamable HTTP + Bearer（绑定 tenant/device，只读 scope）。主路径。
- **本地**：`ctx-mcp-stdio` 可选，理由是离线缓存与低延迟，不再承担本地解密。

工具面（只读，唯一写操作是产生 draft）：

```
recent(limit=5, since?, kind?, include_agent_outputs=false)
get(id, mode="summary"|"full", cursor?)
search(query, kind?, thread_id?, after?, before?, limit=10)
list_threads() / get_thread(id) / get_selection()
materialize(id)              → 预签名 URL，不返回内容本体
mark_seen(ids)
propose_capture(...)         → 生成 draft，等人批准
```

硬约束：默认隐藏 agent 自己的产出；`get` 单次 ≤ 8KB，超出给 cursor；`sensitivity=no_agent` 对所有工具不可见；返回体带 `trust: "untrusted"`。

## 8. 客户端矩阵

| 端 | 角色 | v1 |
|---|---|---|
| iOS | 分享扩展 + 应用（时间线、promote、批 draft） | ✅ |
| macOS | 原生菜单栏 App：⌥⌘V 唤起 → ↑↓ 选 → ↩ 粘进前台 App；含 stdio 代理 | ✅ |
| CLI | `put / pull / pack / recent / share` | ✅ |
| Web | 管理 + 浏览（单页，同源，可添加到主屏幕） | ✅ |
| Android | 分享目标 + 前台读剪贴板 | M2 |
| Windows | 同 macOS | M2 |
| 浏览器扩展 | 抓当前页 / 选区 | M2 |

**iOS 实现坑**：分享扩展约 30 秒 / 120MB 上限，不能在扩展内做"读大文件→加密→上传"。扩展只把 `NSItemProvider` 落进共享容器写待办，交给主 App 或 background URLSession。

## 9. 捕获与拦截（全部本地）

自动捕获、零误传、零摩擦三者只能选两个，**默认显式捕获**，自动监听是可选高级模式。

1. 系统标记：`org.nspasteboard.ConcealedType` / `ExcludedFromClipboardHistory`、Android `EXTRA_IS_SENSITIVE`
2. 来源拒绝名单：密码管理器、银行、验证器
3. 内容规则：Luhn 卡号、验证码形态、私钥头、`sk-`/`ghp_`、身份证/手机号、高熵串
4. 垃圾过滤：纯空白、<3 字符、2 分钟内重复
5. 撤销窗口：5 分钟内不入索引，toast 一键撤销

命中的条目直接丢弃（连本地都不留），而不是"加密后上传再标记敏感"。

## 10. 数据模型

```sql
tenants(id, handle, dek_wrapped, created_at)
users(id, tenant_id, ...)            -- v1 一人一租户，未来可多成员
devices(id, tenant_id, name, platform, token_hash, last_seen_at)
agent_tokens(id, tenant_id, device_id, name, scopes, last_used_at, revoked_at)

items(
  id, tenant_id, kind, title, mime, bytes, sha256,
  blob_key, text_inline, excerpt, source_app, source_url,
  thread_id, state,                  -- transient | promoted | archived
  visibility, sensitivity,           -- private|shared / normal|no_agent
  cek_wrapped, expires_at, captured_at, last_seen_at, seen_count,
  embed_status, deleted_at
)

ops(id, tenant_id, device_id, seq, type, payload, client_op_id unique, created_at)
threads(id, tenant_id, title, summary, created_at)
selections(id, tenant_id, note, expires_at) / selection_items(...)
grants(id, grantor_tenant, resource_type, resource_id, grantee_tenant, mode, live, expires_at, revoked_at)
drafts(id, tenant_id, agent_token_id, kind, title, body, thread_id, status, proposed_at)
audit_events(id, tenant_id, actor_type, actor_id, action, target, ts)
jobs(id, tenant_id, type, payload, status, claimed_by, attempts, created_at)
```

所有表必须有 `tenant_id` 且进 RLS 策略；`audit_events` 接受跨租户共享事件的双方各记一条。

生命周期：`transient`（TTL 7d）→ promote → `promoted`（永久）→ `archived`。去重按 `(tenant_id, sha256)` 30 天内合并计数。软删 30 天后物理删。

## 11. 运维

- **备份**：密文 blob 在 R2 再备一份；DB 每日加密快照。备份文件里也没有明文（DEK 被 KEK 包裹）。
- **升级**：Mac 上 `docker buildx` 出 multi-arch，VPS `compose pull && up -d`。
- **启动**：KEK 从 `systemd` credential 或 age 文件读，无需人工解封（放弃 E2EE 后不再有这个摩擦）。
- **限额**：每租户 5GB、单条默认 50MB、promote 后 200MB；MCP 每 token 60 req/min。
- **监控**：`/healthz`、队列积压、索引延迟、**跨租户拒绝计数**（这个指标突然跳动就是攻击或 bug）。

## 12. 里程碑

| | 内容 | 验收 |
|---|---|---|
| **M0** | `qclip` 最小实现（单租户、items、密文仓、DEK 信封）+ 只读 MCP + CLI `put/pull` + compose | Mac 上 `compose up`，快捷指令存一条，Claude Code 能 `recent()` 并读全文 |
| **M1** ✅ | 多租户 + 跨租户负例测试 + Web 管理页 + promote + thread | 拿 A 的 token 读 B 的资源，测出 404 |
| **M2** ✅ | 桌面快捷键 + 共享 grant（快照/实时）+ 线程 + 审计页 | 把一个 thread 共享给家人，撤销后立刻失效 |
| **M2.5** ✅ | 账号密码登录 + 会话 + CSRF + 限流；成员管理（owner）；按租户 TTL；Web logo | 公网可部署：未登录拿不到任何数据 |
| **M3** | OpenViking 冷层 + 自动分类 + 家庭空间 | promoted 语料可被 agent 按目录浏览 |

**唯一真正要看的指标：一周内你还有多少次手动复制粘贴。归零才算成立。**

## 13. 待决

- **D1**：VPS 规格与区域（建议 4C8G / Ubuntu 24.04 起步）
- **D2**：服务端语言（Rust / Go / TypeScript 三选一，影响镜像体积与 AI 侧互操作）
- **D3**：OpenViking 放 VPS 还是 Mac worker
- **D4**：产品名

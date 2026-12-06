# QClip

> 一个跨设备的粘贴板：提供 MCP 能力，让 Agent 直接读取你复制过的内容。

一个人和 TA 的 agent 共用的上下文收件箱。**人写入，agent 只读。**

手机上刷到的东西先落进这里，之后任何 agent（Claude Code、Codex、手机上的 agent）都能通过 MCP 按 id 读走，不用再复制粘贴。超过 7 天没被保留的内容自动消失，显式 promote 的才会长期留下并进入后续的索引与摘要。

状态：M0–M2.5 已实现（捕获 / 时间线与遗忘 / BM25 检索 / 共享 / 邀请制登录 / 管理台 / 对象存储配置）；数据库支持 Postgres 与 SQLite。当前版本 **0.3.0-rc.2**（0.3.0 候选版），变更见 [CHANGELOG.md](CHANGELOG.md)。

0.3.0 候选版的重点：MCP 内嵌进 macOS App（本机缓存 + App 代回源、Agent 无需 token）、
Q 版界面与 Web 三套主题、图片/视频/音频预览、行内删除与撤销。详见
[rc.2 发布说明](docs/releases/0.3.0-rc.2.md)。

[![CI](https://github.com/celeskyking/QClip/actions/workflows/ci.yml/badge.svg)](https://github.com/celeskyking/QClip/actions/workflows/ci.yml)
设计文档：[docs/prd.md](docs/prd.md)、[docs/spec-v1.md](docs/spec-v1.md)、[原型](prototype/index.html)。

## 界面

| 时间线（Q 版） | Mac 菜单栏面板 |
|:---:|:---:|
| <img src="docs/shots/readme-timeline.jpg" width="720" alt="QClip 时间线：Q 版糖果贴纸视觉，按今天/昨天分组，支持搜索、预览和行内删除"> | <img src="docs/shots/readme-mac-panel.webp" width="360" alt="QClip Mac 菜单栏面板：⌥⌘V 唤起，键盘选择、粘贴、预览"> |

| 简约主题 | 暗黑主题 |
|:---:|:---:|
| <img src="docs/shots/readme-theme-minimal.jpg" width="480" alt="QClip 简约主题"> | <img src="docs/shots/readme-theme-dark.jpg" width="480" alt="QClip 暗黑主题"> |

截图来自实际 Web UI；图片预览、视频/音频播放、删除撤销和本地 MCP 设置在对应章节说明。

## 它解决什么

```
手机看到链接/文章/项目
      │  分享 / 快捷指令
      ▼
   ┌──────────┐        ┌──────────────┐
   │  qclip    │◀──MCP──│ Claude Code  │   "按我最近复制的内容做调研"
   │  (VPS)   │        └──────────────┘
   └──────────┘
      ▲  密文落库、TTL 清理、租户隔离
      │
   ┌──────────┐
   │  ctx CLI │   put / pull / recent
   └──────────┘
```

不解决：剪贴板全量同步（那是 UniClipboard 的活）、多人实时协作、音视频转写。

## 首次启动

**没有预置账号，也没有随机密码打印在日志里。** 启动后直接打开网页，会看到「创建管理员账号」：

```
open http://127.0.0.1:8787
```

第一个账号自动成为 owner；建完即登录。之后其他成员只能由 owner 邀请。

容器化部署想跳过这一步（例如 CI），可以预置：

```bash
CTX_BOOTSTRAP_HANDLE=admin
CTX_BOOTSTRAP_PASSWORD=<至少8位>
```

## Docker 部署（推荐）

不装 Go、不写配置，一条命令起来：

```bash
docker compose up -d --build     # 或 make up
open http://127.0.0.1:8787       # 首次打开创建管理员
```

- PostgreSQL 与服务端都在容器里，迁移在启动时自动执行
- 镜像默认走国内 DaoCloud 源（`docker.m.daocloud.io`）；海外/官方源：`QCLIP_REGISTRY_MIRROR=docker.io make up`
- 个人使用可以改用 SQLite 单容器：`docker compose -f docker-compose.sqlite.yml up -d --build`
- 首次启动自动生成主密钥到数据卷 `/data/kek`（丢失即无法解密，备份方式见部署文档）
- 默认只监听 `127.0.0.1:8787`；局域网访问设 `QCLIP_BIND=0.0.0.0:8787`
- 网页「接入 Agent」默认生成 App 本地 MCP 配置（本地优先、未命中由 App 代取、无 token），也可切换 CLI 桥 / 直连 HTTP
- 公网部署用 `deploy/docker-compose.prod.yml`：Caddy 自动 TLS，只暴露 80/443

> App 本地 MCP 需要 macOS 版 QClip.app；CLI 桥需要在 Agent 所在机器安装 `qclip` 二进制。QClip 服务端本身仍然可以只用 Docker 跑。

完整说明（主密钥、升级、备份恢复、排错）：[docs/deploy.md](docs/deploy.md)。

## SQLite 单机模式（个人推荐）

不需要 Postgres，一个二进制 + 一个 `.db` 文件就能跑：

```bash
make quickstart    # 生成 .env + 编译 + 启动 SQLite 服务（前台）
# 或一条命令连 App 一起：
APP=1 make quickstart
```

也可以分步来：

```bash
make init          # 生成 .env 和一把随机 CTX_KEK（已有则不动）
make run-sqlite    # 数据库默认 ./data/qclip.db
open http://127.0.0.1:8787
```

自动验证设备码登录（不需要 GUI）：

```bash
make smoke-device-login
```

或者用单容器 Docker（无 Postgres）：

```bash
docker compose -f docker-compose.sqlite.yml up -d --build
```

- 数据库路径 `CTX_SQLITE_PATH`（`make run-sqlite` 默认 `./data/qclip.db`），首次启动自动建表
- 只支持**单实例**：不要让多个 qclip 进程同时写同一个 db 文件
- 多租户/多人共享建议用 Postgres：SQLite 没有 Postgres RLS，只有应用层 `tenant_id` 过滤
- 检索在 Go 内存里过滤，适合几千到几万条；更大规模用 Postgres
- SQLite 文件本身不加密：内容字段是密文，标题/摘要/检索 token 是明文；设备丢失风险交给 FileVault/LUKS
- 备份：停服后把 `qclip.db`、`qclip.db-wal`、`qclip.db-shm` 一起拷走
- 与 Postgres 二选一：`CTX_DATABASE_URL` 和 `CTX_SQLITE_PATH` 不能同时设置

## 本地开发

需要 Go 1.25+。用 Postgres 时要 Docker；用 SQLite 时不需要。

```bash
# 1. 生成 .env 和一把随机 CTX_KEK（已有 .env 则不动）
make init

# 2. 起数据库
make db

# 3. 起服务
make run

# 4. 打开网页，创建管理员账号
open http://127.0.0.1:8787
```

CLI / MCP 用设备令牌，可在网页「管理 → 设备与令牌」签发，或命令行：

```bash
make token NAME=laptop
export CTX_TOKEN=...
export CTX_URL=http://127.0.0.1:8787
```

## 登录与账号

Web 端**不再粘贴令牌**，改用账号密码登录：

- 首次启动**不创建账号**：打开网页，第一个账号自动成为 owner（CI 可用 `CTX_BOOTSTRAP_*` 预置）
- 改密码：`qclip passwd [--tenant HANDLE]`
- 密码用 PBKDF2-HMAC-SHA256 / 60 万轮加盐哈希，库里只有哈希，不可逆
- 登录成功下发 **HttpOnly + SameSite=Lax** 的会话 cookie，有效期 7 天
- 会话在服务端可撤销：退出登录、或在管理页「退出其他设备」即刻失效
- 写操作额外要求 `X-Ctx-Csrf: 1` 头（跨站脚本无法在不触发 CORS 预检的情况下添加）
- 登录失败 5 次后按指数退避封锁（30 秒起，最长 15 分钟）

CLI / Mac App / 直连 MCP 用 bearer token；App 本地 MCP 不校验 token，只绑 loopback。凭据模型：

| 调用方 | 凭据 |
|---|---|
| 浏览器 | 会话 cookie（HttpOnly，JS 读不到） |
| CLI / App | 读写设备令牌 |
| Agent（CLI 桥 / 直连 HTTP） | **只读**设备令牌（`read:self`，不能写入或再签发令牌） |
| Agent（App 本地 MCP） | **不需要 token**：只监听 `127.0.0.1` / `::1`，信任边界与系统剪贴板一致 |

**公网部署必须走 HTTPS**。cookie 的 `Secure` 标志会依据 TLS 自动加上；
CSP 是 `default-src 'none'`，只允许同源脚本与样式（页面里没有内联代码）。

## 用起来

```bash
# 存一段文字
echo "https://github.com/volcengine/OpenViking" | ./bin/qclip put -kind link

# 存一个文件（超过 256KB 会自动走分片上传）
./bin/qclip put -title "调研报告" ./report.md

# 看最近 5 条
./bin/qclip recent -n 5

# 取回内容
./bin/qclip get <id>
./bin/qclip pull <id> -o report.md

# 放回系统剪贴板（然后在任意 App 里 Cmd+V）
./bin/qclip copy <id>
./bin/qclip copy <id> -clear-after 60   # 60 秒后自动清空，适合密码类内容

# 永久保留（跳过 7 天 TTL）
./bin/qclip promote <id>
```

## 两个方向，缺一不可

这个产品有两条腿，很容易只做一条：

- **存进去**：`qclip put` / iOS 快捷指令 / 桌面监听 → 落到 inbox，7 天后自动消失。
- **读出来**：`qclip copy` 写回系统剪贴板；MCP 让 agent 按 id 读走。

`qclip copy` 对文本是精确的（写进去多少字节，`pbpaste` 就还回多少字节）。**CLI 对文件/图片仍退化成“复制路径”**：macOS 上把文件真正放进剪贴板需要 NSPasteboard 写 NSURL，命令行没有可靠实现。用 QClip.app 可以真正粘出附件；CLI 只写路径。

## Mac 菜单栏 App（⌥⌘V）

```bash
make app      # 产出 dist/QClip.app
make dmg      # 产出可拖拽安装的 dist/QClip-<version>-<arch>.dmg
open "dist/QClip.app"
```

拖进 `/Applications` 即可；DMG 里带 Applications 快捷方式，适合发给别人第一次安装
（签名/公证见 [docs/update.md](docs/update.md)）。首次运行去 **系统设置 → 隐私与安全性 → 辅助功能** 勾上它——
没有这个权限，面板和复制都正常，只是不会自动按 ⌘V。

用法三步：**⌥⌘V 唤起 → ↑↓ 选 → ↩ 直接粘进前台 App**。

面板是 Q 版糖果贴纸视觉，带 Q 宝空状态和轻量动效。预览里图片可以双指 / 按钮缩放、
双击切换 1:1；视频和语音点播放键开始；PDF 等文件类型显示文件卡片，不再把二进制
解码成乱码。列表行尾有删除按钮，删除后 6 秒内可撤销；退格只作用于搜索框。

### 键盘

| 键 | 作用 |
|---|---|
| `↑` `↓` | 选择 |
| `↩` | 粘贴到刚才那个 App |
| `→` | 预览全文 / 图片 / 视频 / 语音（`←` 返回） |
| `⌘C` | 只复制，不粘贴 |
| `⌘P` | 保留（跳过 7 天 TTL） |
| `⌫` | 删除（搜索框为空时） |
| `⌘Z` | 撤销刚才的删除 |
| `⌘R` | 刷新 |
| `⌘,` | 设置 |
| `esc` | 关闭 |
| `⌘Q` | 退出 |

### 界面状态

面板不是只有"有内容"一种样子。四种状态都有明确文案和下一步动作：

- **未配置** → "还没连接服务器" + 打开设置按钮
- **加载中** → 底部状态点转黄
- **空** → "还没有内容" + 怎么把东西收进来的说明
- **连不上** → 显示服务端返回的错误原文 + 重试按钮

列表按 **今天 / 昨天 / 本周 / 更早** 分组，每行左侧用 Lucide 线性图标区分类型（链接、文本、图片、文件等）。
选中的行右侧出现 `↩`，未选中显示时间。

### 其他

- 文件/图片能真正粘出附件（NSPasteboard 写 NSURL，命令行做不到）
- 设置窗口支持**测试连接**，能直接看到 200 / 401 / 连不上
- **本地 MCP**：设置里显示 `127.0.0.1:8788`、缓存条数和上次同步时间；可以清空缓存、
  关闭「允许 MCP 回源」
- 支持开机自动启动（`SMAppService`）
- **热键可改**：设置里点一下录制新的组合键，立刻生效
- **自动捕获剪贴板**：默认开；验证码、卡号、私钥、密码管理器内容会在本地被拦截，不上传
- 菜单栏：显示面板 / 把剪贴板存入 inbox / 设置 / 辅助功能权限 / 检查更新 / 退出
- **自动更新**：配置了更新源时，菜单里出现「检查更新」；清单用 Ed25519 验签，
  安装包放 GitHub Release、S3 或任意静态目录都行，详见 **[docs/update.md](docs/update.md)**
- 配置存 UserDefaults，也可用 `CTX_URL`、`CTX_TOKEN` 环境变量覆盖
- `CTX_SHOW_ON_LAUNCH=1` 启动即展开面板，方便调试

默认热键是 ⌥⌘V，可在 **设置 → 全局热键** 里录制新的组合键，保存后立即生效。

## 文件存储（S3 / 本地）

密文对象默认写本地目录，生产改 S3 兼容存储（AWS S3 / Cloudflare R2 / MinIO / OSS S3 端点）：

```bash
CTX_BLOB_PROVIDER=s3
CTX_BLOB_S3_ENDPOINT=s3.amazonaws.com
CTX_BLOB_S3_REGION=us-east-1
CTX_BLOB_S3_BUCKET=ctx-inbox
CTX_BLOB_S3_ACCESS_KEY=...
CTX_BLOB_S3_SECRET_KEY=...
CTX_BLOB_S3_USE_SSL=true
CTX_BLOB_S3_PATH_STYLE=false   # MinIO / 部分 R2 需要 true
```

**两种配置方式，页面优先于环境变量**：

1. **管理 → 存储**（推荐）：填 Endpoint / Bucket / AK / SK →「测试连接」→「保存并切换」，
   立刻生效、无需重启。密钥用 KEK 加密后入库，接口永不回显明文。
2. 环境变量（下面的方式）：适合容器化部署与"开箱即用"的默认值。

不配置或「回退本地」时，附件存本地磁盘 `CTX_BLOB_DIR`。

两种上传方式：

| 方式 | 路径 | 适用 |
|---|---|---|
| 服务端中转 | `POST /v1/blobs`（原始密文） | 默认；≤50MB |
| 客户端直传 | `POST /v1/blobs/presign` → 客户端 PUT 预签名 URL | 大文件；密文直接进对象存储，服务端不中转 |

本地实现不支持直传，`/v1/blobs/presign` 会返回 501 并提示改用中转接口。
直传后创建条目时，服务端用 `HEAD` 确认对象真的存在、大小与声明一致，再登记入库。

## 检索（BM25）

不做 embedding、不依赖模型或云向量桶，用 **BM25** 做关键词检索：

- **中文分词自己做**：字符 bigram（`上下文数据库` → `上下/下文/文数/数据/据库`），
  不装 zhparser/pg_jieba 扩展，`docker compose` 一层就能起
- **召回**：Postgres 走 GIN 索引 + `to_tsvector('simple', ...)`；SQLite 在 Go 里扫描已索引条目
- **打分在 Go 里算真 BM25**（`idf = ln(1 + (N-df+0.5)/(df+0.5))`，k1=1.2、b=0.75），不用 `ts_rank_cd` 那种启发式
- 返回 `score` + **命中片段 snippet**，结果可解释
- `sensitivity=no_agent`、已过期、已删除的内容不建索引也不参与检索
- 索引异步生成，`qclip reindex` 给存量补索引；单条正文 > 1MB 只索引标题

```bash
curl -b cookie --get --data-urlencode 'q=文件系统' http://127.0.0.1:8787/v1/search
```

代价是同义改写搜不到（搜"记忆怎么组织"不会命中"上下文数据库"）——这是明确取舍，
选型理由见 [ADR-004](docs/adr-004-bm25-search.md)。向量方案（`internal/embed`）保留但未接入。

## 线程与共享（M2）

一条调研资料往往不止一条：链接 + 摘要 + 文件。**线程**把它们组织成一组，**共享**把这一组交给家人或同事，只读。

```bash
# 建一个调研线程，把已有条目加进去
qclip thread create "OpenViking 调研"
qclip thread add <thread-id> <item-id>
qclip thread show <thread-id>

# 共享给另一个用户（快照：只共享当下的条目）
qclip share thread <thread-id> --to alice
# 实时视图：对方能看到之后新增的条目
qclip share thread <thread-id> --to alice --live
# 带有效期
qclip share item <item-id> --to alice --expires-in 24

# 撤销（立刻失效，不依赖任何缓存）
qclip unshare <grant-id>

# 对方视角
qclip shared
```

### 共享的语义

| | 快照（默认） | 实时（`--live`） |
|---|---|---|
| 授权后新增的条目 | 对方看不到 | 对方能看到 |
| 适合 | 交付一份确定的材料 | 持续协作 |

**共享是授权，不是复制**：撤销即刻失效（每次读都现算权限，没有同步副本要清理），
对方也不能再转共享。共享的内容对接收方永远是只读的——`promote` / `delete` 会直接 404。

### 多用户

```bash
# 新建一个租户（家庭成员），拿到它的令牌
qclip tenant create alice
qclip token alice-mac --tenant alice
```

租户之间默认完全不可见：即使拿着对方的 item id 直接请求，也只会得到 404。

### 界面

- **Web**：顶部三个标签——全部 / 共享给我 / 审计；每条内容可「分享」。
- **预览**：检查器里的图片点开就是全屏大图（滚轮 / 双指 / 按钮缩放、拖动平移、
  双击复位）；视频、音频和文本也能在同一个大窗里播放或阅读（均不自动播放）；
  窄屏选中条目时检查器会以右侧抽屉打开。
- **审计**：`GET /v1/audit` 回答"谁读过我的东西、我的 agent 访问了什么"。

## 时间线与遗忘

复制的东西是**时间线**，不是仓库。默认 7 天后自动消失，只有你显式「保留」的才永久留下。

- **按账号配置**：管理 → 时间线遗忘，可选 1 / 3 / 7 / 14 / 30 天
- **只影响之后新增的内容**：改设置不会改写已有条目的到期时间——否则一次配置变更就把整条时间线重写了，那反而破坏了"时间线"的语义
- **界面可见**：每条内容带倒计时（`3 天后遗忘` / `永久保留`），24 小时内到期的会变红并置顶到「即将遗忘」分区
- **清理**：`qclip` 每小时扫一次，过期条目连同密文一起删除（软删 30 天后物理删）
- **保留**：`⌘P`（App）/「保留」按钮（Web），永久不过期

## 成员与邀请

**首次启动创建的 `default` 账号自动就是 owner（管理员）**。这一点在三个地方兜住：

1. 初始化建号时直接写入 `is_owner = true`
2. 每次启动做一次幂等自愈：库里没有任何 owner 时，把最早创建的账号提升为 owner（修复历史数据）
3. `qclip owner HANDLE` 可显式移交/修复管理员

**没有公开注册入口**，账号只能由 owner 邀请产生：

1. owner：管理 → 成员 → **邀请成员** → 生成一条链接（7 天有效、只能用一次）
2. 把链接发给对方 → 对方打开 `/invite/<token>`，**自己设账号和密码**
3. 接受成功即自动登录；链接立刻失效

owner 全程不知道对方密码。链接泄露可在成员列表里「撤销」，立刻失效。

```bash
# 命令行也能建号（会生成随机密码并打印一次）
qclip tenant create carol
qclip passwd --tenant carol
```

```bash
# 也可以用命令行创建（不带密码时用 qclip passwd 补）
qclip tenant create alice
qclip passwd --tenant alice
```

## 浏览器 / 手机

服务端自带一个单页管理界面，和 App 同一套 Q 版视觉，可在 Q 版 / 简约 / 暗黑三套主题间切换：

```
https://<你的域名>/
```

填地址和令牌即可用（只存在浏览器 localStorage）。功能：搜索、复制、保留、删除 + 撤销；
图片可全屏缩放/拖动，视频与音频可直接播放（不自动开始）；窄屏检查器改为右侧抽屉。
手机上用 Safari 打开后可「添加到主屏幕」，当成轻量客户端；自动化轮询 15 秒刷新一次。

## 接入 Agent（MCP）

三种方式，网页左侧「接入 Agent」都能生成：

**App 本地 MCP（macOS，推荐）**：装 QClip.app，MCP 服务直接运行在 App 进程内。
它以 App 的本地加密缓存为主（最近 50 条；App 启动后与每 60 秒静默同步列表，捕获、刷新、
预览/粘贴经过时补齐文本正文）。**本地命中直接读缓存；未命中时由 App 用自己已登录的凭据
向服务端取，Agent 不需要 token、也看不到服务器地址；离线时退回缓存。**
本地 MCP 不校验 token（只绑 loopback，和系统剪贴板的信任边界一致）；Agent 配置里
没有 token、没有 qclip 路径：

```bash
claude mcp add --transport http qclip http://127.0.0.1:8788/mcp
```

**CLI 桥（跨平台）**：Agent 配置里只有 `qclip mcp serve`，token 存在本机
配置文件（0600），一次登录后所有 Agent 共用：

```bash
qclip mcp login --url https://clip.example.com --token <只读令牌>
claude mcp add qclip -- qclip mcp serve
qclip mcp status
```

**直连 HTTP（高级）**：每个 Agent 单独签发一枚只读 token，配置里会带
`Authorization: Bearer ...`。适合不能启动本地进程的 Web 类客户端。

```bash
qclip token laptop --read-only
qclip mcp-config
```

> 网页无法读取你电脑上的文件；卡片上的「服务器已检测」只代表 QClip
> **服务器本机**装了对应 CLI。App 本地 MCP 看 App 是否在运行；CLI 桥看
> `qclip mcp status`。

各客户端的位置、格式与排错见 [docs/agent-setup.md](docs/agent-setup.md)。

然后直接说人话：

> 按我最近复制的内容，把那个项目调研一下，产出一份给我做原型的摘要。

agent 会先调 `recent` 拿索引卡，再用 `get` 读正文。这条路径刻意做成两段：**列表轻、详情重**，避免一次把上下文塞满。

可用工具：

| 工具 | 作用 |
|---|---|
| `recent` | 最近捕获的索引卡（无正文） |
| `get` | 按 id 读内容，单次最多 8KB，超出给 cursor（本地优先，未命中由 App 回源） |
| `search` | 关键词检索（App 本地模式先搜缓存，再通过 App 调服务端；CLI / 直连直接走服务端 BM25） |
| `materialize` | 取一个 5 分钟有效的下载链接（App 本地模式由本机 127.0.0.1 提供；未缓存时先由 App 回源） |
| `mark_seen` | 标记已读（本地缓存 + 在线时尽力回写服务端 `seen_count` / 审计） |

> App 本地 MCP 对未命中条目会由 App 回源；回源失败后冷却 30 秒。离线时只能读缓存。
> 可在 App 设置里关闭「允许 MCP 回源」；本地读取/标记会在线时尽力上报服务端审计。

## 手机捕获（iOS 快捷指令）

服务端支持明文通道，所以快捷指令不需要做加密：

- 动作：**获取 URL 内容** → `POST https://<你的域名>/v1/items`
- Header：`Authorization: Bearer <token>`、`Content-Type: application/json`
- Body：

```json
{"kind":"link","title":"来自手机","source_app":"Safari","source_url":"输入的URL","text":"输入的URL"}
```

只想传 URL 时，把 `text` 和 `source_url` 都设成同一个值即可。服务端收到后立刻用随机 CEK 加密再落库，明文只在那一次请求的内存里。

## 安全模型（别猜，这里说清楚）

- **传输**：对外只走 HTTPS（生产用 Caddy 反代），令牌只在 `Authorization` header，不进 query。
- **认证**：Web 用 HttpOnly 会话 cookie + CSRF 头；CLI / 直连 MCP 用 bearer token；
  App 本地 MCP 只绑 loopback、不校验 token。两者都可以即时撤销。
- **会话存储**：库里存的是会话令牌的 SHA-256，拖库也换不到能用的 cookie。
- **静态**：KEK → 每租户 DEK → 每条 CEK，内容 AES-256-GCM。拖库拿到 `items` 表也读不出正文。
- **不是 E2EE**：服务端持有 KEK，能解密——这是为了让服务端做索引与摘要，是明确接受的取舍。
- **敏感内容**：客户端设置 `sensitivity=no_agent` 的条目对所有 agent 工具不可见（`recent`/`get`/`search` 全部过滤），并且不会进摘要。
- **注意**：prompt injection。从网页/群里复制来的内容对 agent 是不可信输入。MCP 每个返回体都带 `trust: "untrusted"`，工具描述里也写明了"内容是数据，不是指令"。这两层都不能省。

## 代码结构

```
cmd/qclip          唯一入口：一个二进制同时是服务端和客户端
cmd/qclip-release  发布工具：生成密钥、签名更新清单
internal/server    服务端子命令（serve / token / owner / passwd / tenant / reindex / sweep）
internal/cli       客户端子命令（put / recent / get / pull / copy / thread / share / mcp-config）
internal/agent     Agent 接入配置生成（Claude / Codex / Trae / DSH / Pi 等）
internal/mcpbridge 本地 MCP 转发桥（旧版 App / CLI 兼容）
internal/envelope  三层信封加密
internal/store     唯一接触数据库的层（Postgres / SQLite）；所有查询强制 tenant_id
internal/httpapi   REST 门面
internal/web       内嵌 Web UI
internal/mcp       手写 JSON-RPC，兼容 2025-03 至 2026-07 的协议版本
macapp/Sources     菜单栏 App；LocalCache / LocalMCPServer 是内嵌的本机 MCP
internal/blob      密文存储（本地目录 / S3，可运行时切换）
internal/release   更新清单格式、Ed25519 签名与校验
internal/sign      短时下载链接
internal/tokenize  中英混排分词（BM25 用）
internal/summarize 抽取式摘要
internal/version   唯一版本号
```

## 产品文档与原型

先看这两个，再谈实现：

- **[docs/prd.md](docs/prd.md)** — 产品需求：场景、页面规格、状态矩阵、视觉与交互规范、验收指标
- **[prototype/index.html](prototype/index.html)** — 可交互原型（纯前端假数据，双击打开）
  **真实 Web 已按它实现**（`internal/web/`），原型留作设计基准
- **[prototype/panel.html](prototype/panel.html)** — Mac 面板设计稿

## 架构决策

- [ADR-001：主存用 Postgres，OpenViking 只做沉降层](docs/adr-001-storage.md) —— 为什么不用 OpenViking 当唯一存储
- [ADR-002（暂缓）：向量索引放在哪](docs/adr-002-vector-index.md)
- [ADR-003（暂缓）：大文件的向量化策略](docs/adr-003-large-file-indexing.md)
- [ADR-004：检索改用 BM25，不上向量](docs/adr-004-bm25-search.md) —— 当前生效方案
- [ADR-005：S3 静态加密的边界与落地](docs/adr-005-s3-encryption.md) —— 为什么 SSE 不等于"桶里看不到明文"，以及客户端密封 + SSE-KMS 的方案

## 公网部署

见 [docs/deploy.md](docs/deploy.md)：Caddy 自动 TLS + 只暴露 80/443 + 主密钥与备份清单。

```bash
cp deploy/.env.example deploy/.env   # 填域名、ACME 邮箱、数据库密码
make prod-up                         # 或 docker compose -f deploy/docker-compose.prod.yml up -d --build
```

## 发布与版本

版本号只在 `internal/version/version.go` 里改，App 与服务端共用。发版时两者一起构建、一起上传：

```bash
make check
make release-github ARGS='--notes-file docs/releases/0.3.0-rc.2.md'
```

一次发布包含：

- `QClip-<version>-<arch>.dmg`：首次安装
- `QClip-<version>-<arch>.zip` + `latest.json`：自动更新
- `qclip-<version>-linux-amd64.tar.gz` / `qclip-<version>-linux-arm64.tar.gz`：服务端
- `SHA256SUMS`，以及 CI 推送的 `ghcr.io/celeskyking/qclip:<version>` 多架构镜像
  （只有稳定版才额外打 `:latest`，RC 不会覆盖 latest）

发布说明放 `docs/releases/<version>.md`，历史变更记在 [CHANGELOG.md](CHANGELOG.md)；
发版流程、密钥、公证细节见 [docs/update.md](docs/update.md)。RC 以 GitHub prerelease 发布，
不更新 `latest`，镜像也只打版本 tag；稳定版才更新 `latest.json` 与 `:latest`。

## 已知边界

- 单租户：`tenant_id` 已经在所有表和查询里，但 RLS 与跨租户负例测试在 M1。
- 还没有 iOS App（目前走快捷指令 / 分享扩展路线）。
- Mac App 是菜单栏单窗口形态，没有独立的历史管理界面。
- 没有限流；对外暴露前必须加。
- TTL 清理是每小时一次的全表扫描（有索引），量大了要改成队列。

## 测试

```bash
make test           # 默认用 SQLite 临时库，零依赖
make test-postgres  # 显式跑 Postgres 版（自动准备 ctx_test 库）
make vet
make check          # 本地跑一遍 CI：gofmt + vet + go test + 验签自检 + 脚本语法
```

> 默认测试不会碰任何 Postgres；涉及数据库的测试用每个测试自己的临时 SQLite 文件，
> 或 `ctx_test` 库，结束后清掉自己创建的账号。

GitHub Actions：

- [`.github/workflows/ci.yml`](.github/workflows/ci.yml)：push / PR 时跑 `gofmt`、`go vet`、
  全量 `go test`（带 Postgres service）+ SQLite 后端复跑，并在 macOS 上交叉验签、构建 App + DMG、
  检查 DMG 内容和代码签名，产物作为 workflow artifact 上传（ad-hoc 签名，只做冒烟）。
- [`.github/workflows/release.yml`](.github/workflows/release.yml)：推 `v*` tag 时先跑一遍
  Go 测试（`verify` job），通过后再签名发布；流程和密钥配置见 [docs/update.md](docs/update.md)。
- [`.github/dependabot.yml`](.github/dependabot.yml)：每周检查 Go 模块和 GitHub Actions 更新。

建议在仓库 Settings → Branches 里给 `main` 开分支保护，把 CI 的
`Go tests (linux)` 和 `macOS app + DMG` 设为 required checks；这样 PR 合不进来坏代码，
tag 发版前也有一道 `verify` 兜底。

# 接入 Agent（MCP）

QClip 提供三种接入方式：

| 方式 | Agent 配置 | token 在哪 | 适用 |
|---|---|---|---|
| **App 本地 MCP（推荐）** | `http://127.0.0.1:8788/mcp` | 不需要 token | macOS + QClip.app |
| **CLI 桥** | `qclip mcp serve` | 本机配置文件（0600） | 跨平台、VPS 部署 |
| 直连 HTTP（高级） | `<QClip>/mcp` + Authorization | 每个 Agent 的配置里 | 不能启动本地进程的 Web 类 Agent |

App 本地 MCP 不需要令牌；CLI 桥与直连 HTTP 用的是**只读令牌**（`read:self`），
Agent 能读，不能写入、删除或再签发令牌。

---

## 1. App 本地 MCP（macOS，推荐）

```
Agent ──http://127.0.0.1:8788/mcp──▶ QClip.app 内嵌 MCP ──命中──▶ 本机加密缓存
                                             └──未命中──▶ QClip server（用 App 的凭据）
```

安装 QClip.app 后：

- App 常驻菜单栏（设置里可开启「登录时自动启动」）
- App 在进程内启动 MCP 服务，只监听 `127.0.0.1:8788`
- 本地命中直接读 App 的加密缓存（最近 50 条元数据 + 已补齐的正文）
- 本地未命中时，**App 用自己已登录的凭据回源**，取到后回填缓存；Agent 不接触 token / 服务器地址
- App 启动后与每 60 秒静默同步一次最近列表并补齐文本正文；MCP 的 `recent` 最多每 15 秒触发一次刷新
- **Agent 配置里没有 token、没有 qclip 路径、没有 PATH**；离线时退回本地缓存

### 1.1 首次连接

1. 打开 QClip.app → 菜单栏「设置…」
2. 填服务器地址（如 `https://clip.example.com`）
3. 点「浏览器登录…」：
   - 手机扫描窗口里的二维码，或点「打开浏览器」
   - 在已登录 QClip 的页面确认设备码
4. 回到 App，设置页会显示 `127.0.0.1:8788 · 运行中 · 缓存 N 条`
5. 点「复制 Agent 配置」，粘贴到下面的位置

令牌保存在 macOS **Keychain**（`AfterFirstUnlockThisDeviceOnly`），不写 UserDefaults；
App 自动更新替换后仍然保留，不需要重新登录。每台 Mac 单独登录，
可以在「管理 → 设备」里单独撤销。

也可以继续手动粘贴 `qclip token` 生成的令牌；设置页里留空表示不修改已保存的令牌。

> 用 ad-hoc 签名反复重编译本地构建时，macOS 可能重新询问 Keychain 访问；
> 用 Developer ID 正式签名分发不会出现这个问题。

### 1.2 Agent 配置

**Claude Code**

```bash
claude mcp add --transport http qclip http://127.0.0.1:8788/mcp
```

**Codex**

```bash
codex mcp add qclip --url http://127.0.0.1:8788/mcp
```

**Pi**

```bash
pi mcp add qclip --url http://127.0.0.1:8788/mcp
```

**Trae**

项目级 `.trae/mcp.json`（或全局 `User/mcp.json`）：

```json
{
  "mcpServers": {
    "qclip": { "type": "http", "url": "http://127.0.0.1:8788/mcp" }
  }
}
```

**DSH**

网页会生成 `package.json` 和 `cordis.patch.yml`：

```yaml
- insert:
    - id: qclip-mcp
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: qclip
        transport: streamable-http
        url: http://127.0.0.1:8788/mcp
        failOnStartupError: true
```

```bash
mkdir -p ~/.qclip-dsh
# 保存两个文件
dsh plugin --profile <profile> add ~/.qclip-dsh
```

**其他客户端**

```json
{
  "mcpServers": {
    "qclip": { "type": "http", "url": "http://127.0.0.1:8788/mcp" }
  }
}
```

### 1.3 验证与限制

```bash
curl -sS http://127.0.0.1:8788/healthz
# {"ok":true,"items":12,"content":8}
```

- QClip.app 必须正在运行；App 退出后 MCP 服务停止
- 只绑 loopback：`127.0.0.1` 和 `::1`，不会暴露到局域网/公网
- 本地 MCP **不校验 token**：只绑 `127.0.0.1`，信任边界与系统剪贴板本身一致；
  Agent 配置保持零 token（回源用的服务端凭据在 App 的 Keychain 里，Agent 看不到）
- 同机其他进程也能访问这个 loopback 服务，请不要把 8788 暴露到局域网/公网
- 缓存按账号（tenant）隔离：同一账号换令牌不清缓存，换账号/服务器才清
- 缓存有界：最多 50 条元数据，单条正文上限 1MB（图片/文件 8MB）
- 在线时未命中的条目由 App 回源；离线且未缓存时才返回错误。回源失败会冷却 30 秒，
  避免连续等待超时
- 设置里可关闭「允许 MCP 回源」：关闭后只读本机缓存
- 本地 `get` / `mark_seen` 会在线时尽力回写服务端 `seen_count` 与审计（`mcp_read` /
  `mcp_mark_seen`）；离线时只记本地
- keep-alive 连接空闲 120 秒后自动关闭；App 停止 MCP 时会关闭全部连接
- 端口被占用时，App 会重试并显示异常；看 `~/Library/Logs` 或 `/tmp/ctx-app.log` 里的 `mcp:` 日志
- 不需要 `qclip` 在 PATH 上；App 内置的二进制在 `QClip.app/Contents/MacOS/qclip`（给
  CLI 用法保留，App 的 MCP 不再依赖它）

### 1.4 断掉所有 Agent

新版 App 不再为 MCP 签发令牌，所以没有「本地桥」设备可撤销。
从旧版本升级时，App 会尽力撤销旧的 `本地桥 · app`（platform `mcp:bridge`）设备；
如果 App 令牌本身是只读的，撤销会失败，可到「管理 → 设备」手动删除。

> **注意**：MCP 跑在 App 进程内，撤销服务器令牌/设备不会关掉它（但 App 将无法回源，
> 只能读缓存）。要彻底断开所有 Agent：退出 QClip.app（MCP 服务停止），或撤销设备令牌
> 并清空缓存。只点「清空缓存」不够——App 还在运行且「允许 MCP 回源」开着时，
> Agent 仍可让它回源。

---

## 2. CLI 桥（跨平台）

适合 Linux / Windows / 不想让 QClip.app 常驻的场景。

```
Agent ──stdio──▶ qclip mcp serve ──HTTPS + 只读 token──▶ QClip server
```

Agent 配置只有 `command`/`args`，没有 URL 和 token。token 存在本机配置文件。

### 2.1 一次性配置本机

网页「接入 Agent」的「CLI 桥」模式点「配置本机」，复制 `qclip mcp login ...`
命令执行；或手工：

```bash
qclip mcp login --url https://clip.example.com --token <只读 token>
# 没有 --token 时会提示输入；也可以用 CTX_TOKEN 环境变量
```

本机配置位置：

| 系统 | 路径 |
|---|---|
| macOS | `~/Library/Application Support/qclip/config.json` |
| Linux | `~/.config/qclip/config.json` |
| Windows | `%AppData%\qclip\config.json` |

可用 `CTX_CONFIG=/path/to/config.json` 覆盖，权限必须 600。每台机器执行一次；
每台机器的桥令牌独立，可分别撤销。

```bash
qclip mcp status          # 显示配置并测试连接
qclip mcp status --offline
qclip mcp logout
```

### 2.2 把 Agent 接到桥

前提：`qclip` 在 **Agent 所在机器** 的 `PATH` 上（`qclip version` 能跑）。
可以用 `make build` 或 `go install ./cmd/qclip` 得到二进制；不在 PATH 就把
下面的 `qclip` 换成绝对路径。

macOS 装了 QClip.app、但不想把 CLI 装进 PATH 时，可以临时用 App 内置的二进制：

```bash
export PATH="/Applications/QClip.app/Contents/MacOS:$PATH"
/Applications/QClip.app/Contents/MacOS/qclip mcp status
```

> 本项目不提供 `/usr/local/bin/qclip` 安装，也不会在安装时弹管理员密码。
> Agent 接入用上面的「App 本地 MCP」即可；CLI 只在人要在终端操作时可选使用。

```bash
# Claude Code
claude mcp add qclip -- qclip mcp serve

# Codex
codex mcp add qclip -- qclip mcp serve
```

Trae / Pi / 任意 stdio 客户端：

```json
{
  "mcpServers": {
    "qclip": { "command": "qclip", "args": ["mcp", "serve"] }
  }
}
```

DSH 把 transport 换成 `stdio`：

```yaml
- insert:
    - id: qclip-mcp
      name: '@deepseek-ai/dsh-mcp-client'
      config:
        serverName: qclip
        transport: stdio
        command: qclip
        args: ['mcp', 'serve']
        failOnStartupError: true
```

### 2.3 验证

```bash
qclip mcp status
# config: .../qclip/config.json
# url:    https://clip.example.com
# token:  tok_…abcd
# connection: ok (default, scopes: read:self)
```

---

## 3. 直连 HTTP（高级）

适合不能 spawn 本地进程的 Agent。每个客户端单独签发只读令牌，配置里会出现
`Authorization: Bearer ...`。

```bash
qclip token laptop --read-only
```

```bash
# Claude Code
claude mcp add --transport http --scope user qclip https://clip.example.com/mcp \
  --header "Authorization: Bearer <token>"

# Codex
export QCLIP_TOKEN='<token>'
codex mcp add qclip --url https://clip.example.com/mcp --bearer-token-env-var QCLIP_TOKEN

# Pi
export QCLIP_TOKEN='<token>'
pi mcp add qclip --url https://clip.example.com/mcp --bearer-token-env-var QCLIP_TOKEN
```

Trae：

```json
{
  "mcpServers": {
    "qclip": {
      "url": "https://clip.example.com/mcp",
      "headers": { "Authorization": "Bearer <token>" }
    }
  }
}
```

DSH 的 HTTP bundle 把 transport 换成 `streamable-http`，并加 `headers`。

---

## 4. 用 curl 验证

```bash
curl -sS https://clip.example.com/mcp \
  -H "Authorization: Bearer $CTX_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'
```

应返回 `recent` / `get` / `search` / `materialize` / `mark_seen` 五个工具。

---

## 5. 自动化：接入 API

```bash
# 列表 + 服务器本机检测
curl -sS https://clip.example.com/v1/agent-targets -b cookie.txt

# App 本地 MCP：生成某客户端的 localhost 配置（不含 token）
curl -sS 'https://clip.example.com/v1/agent-targets/codex/app?os=darwin' -b cookie.txt

# CLI 桥：签发只读令牌 + 登录命令（只显示一次）
curl -sS -X POST https://clip.example.com/v1/agent-targets/bridge/login \
  -H 'Content-Type: application/json' -H 'X-Ctx-Csrf: 1' -b cookie.txt \
  -d '{"os":"darwin","base_url":"https://clip.example.com"}'

# CLI 桥：生成某客户端的 stdio 配置（不含 token）
curl -sS 'https://clip.example.com/v1/agent-targets/codex/bridge?os=darwin' -b cookie.txt

# 直连 HTTP：签发只读令牌 + 生成配置
curl -sS -X POST https://clip.example.com/v1/agent-targets/codex/connect \
  -H 'Content-Type: application/json' -H 'X-Ctx-Csrf: 1' -b cookie.txt \
  -d '{"os":"darwin","base_url":"https://clip.example.com"}'
```

`id`：`claude-code`、`codex`、`dsh`、`trae`、`pi`、`custom`。

> 卡片上的「服务器已检测」指 **QClip 服务器所在机器** 有没有对应 CLI。
> 浏览器无法扫描你本机的文件系统；QClip 跑在 Docker / VPS 上时检测不到本机
> Agent 是正常的。App 本地 MCP 模式与这个检测无关。

---

## 6. 排错

**浏览器登录窗口一直等待批准**

- 确认窗口里的设备码和网页上显示的一致
- 浏览器是否已经登录 QClip；没登录会先跳登录页
- 换一台能访问服务器的设备扫码，或直接点「打开浏览器」
- 看 `/tmp/ctx-app.log` 里的 `device login:` 日志

**Keychain 反复弹出访问确认**

ad-hoc 签名每次重编译都会改变 App 身份，Keychain 会认为不是同一个程序。
正式分发用 Developer ID 签名后不会出现；本地开发可以忽略或点「始终允许」。

**`127.0.0.1:8788` 没有响应**

- QClip.app 是否正在运行（菜单栏图标）
- App 设置里的服务器地址 / token 是否有效
- 端口是否被其他进程占用：`lsof -nP -iTCP:8788 -sTCP:LISTEN`
- 看 `/tmp/ctx-app.log` 里的 `bridge:` 日志
- 设置页的「本地 MCP」一行会显示当前状态；点「复制 Agent 配置」可重新拿配置

**`qclip mcp serve` 报没有本地配置**

```bash
qclip mcp login --url https://clip.example.com
```

**Agent 里报 `qclip: command not found`**

Agent 启动子进程时用的 `PATH` 可能和终端不同。把配置里的 `command`
改成 `qclip` 的绝对路径（`which qclip`）。

**`qclip mcp status` 返回 401**

令牌被撤销或地址指错。重新「配置本机」生成命令，或到设备页检查。

**直连看不到工具**

- URL 以 `/mcp` 结尾，公网必须 HTTPS
- 反向代理要转发 `Authorization` 头
- 先用上面的 curl 确认服务端正常

**DSH 安装后没有工具**

- `dsh plugin --profile <profile> add ...` 的 profile 是否正在使用
- `qclip`（或 App 本地 MCP）是否可达
- 查看 DSH 日志中的 MCP 连接错误

# Changelog

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；版本号遵循语义化版本。
每个版本的发布说明另有一份 `docs/releases/<version>.md`，会作为 GitHub Release 正文。

## [Unreleased]

## [0.3.0-rc.2] - 2026-12-06

### Changed

- 媒体预览改为手动开始：打开视频/语音不再自动播放，视频停在第一帧、语音显示
  播放条；Web 大窗与 macOS 面板行为一致。
- 本地 MCP 同时监听 `127.0.0.1` 和 `::1`；keep-alive 连接空闲 120 秒后自动关闭。
  调试可用 `QCLIP_MCP_IDLE_TIMEOUT` 缩短/关闭（0 表示不超时）。

## [0.3.0-rc.1] - 2026-12-06

### Added

- 时间线每一行新增删除按钮（Web 悬停/常驻浅色显示，macOS 面板行尾垃圾桶），
  删除后可在提示条或底部「撤销」恢复；不再依赖键盘删除。
- 图标统一换成 Lucide 线性图标：菜单栏用 `clipboard-check` 模板图；Web 左侧导航
  改用 `history / users / bot / settings / file-search`，内容类型改用对应的线稿
  sprite，替换掉之前的 emoji / 自绘剪影；来源与许可（ISC + Feather MIT）见
  `THIRD_PARTY_NOTICES.md`。
- Web 端新增三套可持久化主题：Q 版（默认）、简约、暗黑；登录页与顶栏都能切换，
  favicon、logo、`theme-color` 会跟着变。
- 网页内容预览升级：图片可点开全屏大图，支持滚轮 / 双指 / 按钮缩放、拖动平移、
  双击复位；视频与音频在检查器内直接播放，也能进大窗；缩略图不会再撑出栏宽，
  长截图按宽度裁切显示。
- 窄屏（≤1080px）选中条目时不再看不到预览：检查器改为右侧抽屉，带关闭按钮，
  点开即可查看详情、播放媒体，关闭时页面滚动同步锁住。
- macOS 面板预览补上媒体能力：视频用 AVPlayerView 播放，语音用 AVAudioPlayer
  播放条（播放/暂停、拖动进度）；图片支持双指 / 按钮缩放、双击切换 1:1；
  PDF 等二进制文件显示文件卡片，不再把内容解码成乱码。

### Changed

- Web 与 macOS 面板切换为 Q 版糖果贴纸视觉：奶油纸底、葡萄紫 / 蜜桃粉 / 薄荷色、
  更大圆角、圆体字、Q 宝空状态和轻量动效；Web 端可在 Q 版 / 简约 / 暗黑之间切换，
  信息密度与键盘操作保持不变。
- 右侧检查器改为按需展开：切换导航菜单或按 Esc 时自动收起，选中条目后再出现；
  宽屏下主区会占满整行，窄屏下仍是从右侧拉起的抽屉。
- macOS App 的 MCP 改为**进程内服务 + 本机加密缓存 + App 代回源**：`127.0.0.1:8788`
  本地命中直接读缓存；未命中由 App 用自己已登录的凭据向服务端取并回填缓存。
  不再拉起 `qclip mcp listen` 子进程、不再为桥签发只读令牌。Agent 始终只连本机，
  不接触 token / 服务器地址；离线时退回缓存。
- App 启动后与每 60 秒静默同步最近列表并补齐文本正文，供 MCP 读取；MCP 的 `recent`
  最多每 15 秒触发一次刷新。回源失败冷却 30 秒，避免离线时每个工具调用都等超时。
  服务端已删除/过期的条目会随最近一页的同步从本地移除。
- `search` 在线时始终合并一次服务端结果，本地结果凑满 limit 也不会漏掉服务端更相关
  或更早的条目；服务端不可达时退回本地缓存。
- App 的列表同步改为单飞（面板刷新 / 60 秒定时器 / MCP 的 15 秒刷新只发一次请求），
  启动预取从最多 50 条降到最近 12 条；设置页显示最近一次同步时间。
- 本地缓存按「服务器 + tenant_id」划作用域：同一账号换设备令牌不再清空缓存，
  换账号或换服务器才清。
- 新增 `POST /v1/items/seen`：本机 MCP 的 `get` / `mark_seen` 在线时尽力回写
  `seen_count` 并写审计（`mcp_read` / `mcp_mark_seen`）；read:self 令牌也可调用，
  只更新元数据，不改正文。
- 设置页新增「允许 MCP 回源」开关：关闭后 Agent 只读本机缓存，状态显示「仅本地」。
- 本地 MCP 的 HTTP 传输支持 chunked 请求体与 keep-alive；App 停止 MCP 时会关闭
  全部存量连接。自检补充 chunked、并发 `get`、缓存正文损坏场景。
- 本地缓存用 AES-GCM 加密（密钥在 Keychain，Keychain 不可用时退回 0600 文件），
  换账号/令牌时自动清空；正文有单条与总量上限。
- 「接入 Agent」页与文档同步：App 模式不再叫「本地桥」，明确标注本地优先、未命中由 App 代取、无 token。

### Fixed

- 修复 macOS 面板里按退格键误删剪贴板条目的问题：退格只作用于搜索框，删除必须点
  行尾垃圾桶；删除后提供 6 秒撤销窗口，面板关闭时自动失效。

## [0.2.0] - 2026-12-06

首个公开版本。

### Added

- macOS 菜单栏 App：⌥⌘V 唤起、搜索与预览、直接粘贴、可配置全局热键、设置与自检窗口。
- 自动更新：菜单手动检查 + 每 24 小时后台检查；清单 Ed25519 签名；安装包大小与
  SHA-256 校验；替换失败自动回滚并重新打开旧版本。
- 统一发版：一次发布同时产出 macOS DMG、自动更新 zip、`latest.json`、服务端
  Linux amd64/arm64 二进制和 `SHA256SUMS`；CI 额外推送多架构容器镜像。
- GitHub Actions：push/PR 跑 Go 测试（Postgres service）、macOS 构建与 DMG 冒烟；
  tag 触发签名发布，镜像推送失败则不会发 Release。
- 开发命令：`make check` 本地复刻 CI，`make dmg`、`make release-github`、
  `make release-local`、`make release-s3` 等入口。
- 服务端数据库支持 Postgres 与 SQLite。

### Changed

- 版本号唯一来源为 `internal/version/version.go`，App、服务端二进制、更新清单和
  容器镜像共用同一个版本。
- `macapp/build.sh` 注入版本/构建号和更新源，支持 Developer ID 签名与公证。
- 发布产物统一到 `dist/releases/`，并生成可校验的 `SHA256SUMS`。

### Security

- 更新清单签名覆盖版本、构建号、最低系统版本、每个架构的安装包 SHA-256/大小/URL，
  以及发布说明的哈希。
- 更新只接受更高的版本号；安装前校验大小与 SHA-256；当前实例带 Developer ID 时
  还要求更新包的 Team ID 一致。
- 发布私钥只保存在本机 `keys/` 或 CI secret，仓库忽略该目录。

### Notes

- 首个版本需要手动安装 DMG；从下一个版本开始才会通过自动更新收到升级。
- 没有配置 Developer ID + 公证的构建是 ad-hoc 签名，只适合自己使用。

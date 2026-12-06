# Changelog

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)；版本号遵循语义化版本。
每个版本的发布说明另有一份 `docs/releases/<version>.md`，会作为 GitHub Release 正文。

## [Unreleased]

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

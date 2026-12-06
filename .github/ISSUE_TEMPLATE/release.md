---
name: Release checklist
about: 跟踪一次版本发布（macOS App + 服务端）
title: "Release v"
---

## 版本

- 版本号：
- 计划发布日期：
- 发布说明：`docs/releases/` / `CHANGELOG.md`

## 检查清单

- [ ] `internal/version/version.go` 与 tag 一致
- [ ] `docs/releases/<version>.md` 与 `CHANGELOG.md` 已更新
- [ ] `make check` 通过
- [ ] repository secret `UPDATE_SIGNING_KEY` 已配置（首次发布时）
- [ ] 可选：`APPLE_*` secrets 已配置（Developer ID 签名 + 公证）
- [ ] 推 tag 后 `verify` / `image` / `macos` 三个 job 全部通过
- [ ] Release 资产齐全：DMG、zip、`latest.json`、Linux amd64/arm64 包、`SHA256SUMS`
- [ ] `ghcr.io/celeskyking/qclip:<version>` 可以拉取
- [ ] 在干净机器上手动安装 DMG，能检查更新
- [ ] 发下一版验证自动更新闭环（下载 → 校验 → 替换 → 重启）

## 备注

<!-- 已知问题、回滚计划、需要同步的文档 -->

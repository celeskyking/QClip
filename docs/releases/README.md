# 发版记录

每个版本一个 `<version>.md`，内容是 GitHub Release 正文。CI 发布时用
`--notes-file docs/releases/<version>.md` 读取；汇总变更见根目录的
[CHANGELOG.md](../../CHANGELOG.md)。

## 版本目录

| 版本 | 发布日期 | 说明 |
|---|---|---|
| [0.3.0-rc.2](0.3.0-rc.2.md) | 2026-12-06 | 0.3.0 第二候选：MCP 传输收尾、IPv6、媒体预览不自动播放 |
| [0.3.0-rc.1](0.3.0-rc.1.md) | 2026-12-06 | 0.3.0 候选版：本地 MCP、Q 版 UI、主题与媒体预览 |
| [0.2.0](0.2.0.md) | 2026-12-06 | 首个公开发布：自动更新、DMG、服务端统一发版 |

## 新增一个版本

1. 改 `internal/version/version.go`（唯一版本号来源）。
2. 在本目录新建 `<version>.md`，写用户能看懂的变更与安装说明。
3. 在 `CHANGELOG.md` 增加同名条目（`## [x.y.z] - YYYY-MM-DD`）。
4. 跑 `make check`，确认测试与验签自检通过。
5. 提交、打 tag（`v<version>`）并推送；CI 会依次跑测试、推送镜像、构建 App 与服务端、
   发布 GitHub Release。
   - RC（`x.y.z-rc.N`）会自动标成 GitHub prerelease，不抢 `latest`，镜像也不打 `:latest`；
   - 稳定版仍会更新 `latest.json` 的 `latest` 入口。
6. 发布后把 DMG 装到一台干净机器上验证「检查更新」；下一版再验证自动更新闭环。

## 发版清单

- [ ] `internal/version/version.go` 与 tag 一致
- [ ] `docs/releases/<version>.md` 与 `CHANGELOG.md` 已更新
- [ ] `make check` 通过
- [ ] repository secret `UPDATE_SIGNING_KEY` 可用
- [ ] Release 包含 DMG、zip、`latest.json`、Linux 二进制、`SHA256SUMS`
- [ ] `ghcr.io/celeskyking/qclip:<version>` 可拉取
- [ ] 手动安装 DMG 并确认 App 能检查更新

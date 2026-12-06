# 自动更新

QClip 的更新链路是 **静态文件 + 一个签名**，没有更新服务端：
`latest.json`（版本清单）和安装包可以放 GitHub Release、S3 或任意静态目录，
App 只需要一个 HTTPS 地址和一把编译进二进制的 Ed25519 公钥。

```
发版机                                 存储（三选一）                    用户的 QClip
────────                               ─────────────                     ────────────
macapp/build.sh ──▶ QClip-0.3.0.zip ──▶ GitHub Release / S3 / Caddy ──▶ 每 24h 拉 latest.json
qclip-release   ──▶ latest.json（sha256 + 签名）                        验签 → 比版本
                                                                        下载 → 校验 → 替换 → 重启
```

App 端（`macapp/Sources/Updater.swift` + `UpdateCore.swift`）的检查顺序：

1. `latest.json` 必须带有效 Ed25519 签名（公钥在 Info.plist 里）；
2. 版本号 / build 必须比当前新，最低系统版本必须满足；
3. 下载后先校验大小和 SHA-256，再解压；
4. 新 bundle 的 `CFBundleIdentifier` 必须一致；当前实例带 Developer ID 时，新包的 Team ID 也必须一致；
5. 替换失败会自动回滚并重新打开旧版本（安装脚本见 `Updater.install`）。

## 一次性准备

### 1. 生成更新签名密钥

```bash
make keys
```

产出：

- `keys/update-ed25519.key`：私钥（权限 0600），**立刻备份到 1Password / CI secret**
- `keys/update-ed25519.pub`：公钥，构建时注入 App

`keys/` 已在 `.gitignore` 里，不会误提交。

> **丢了私钥会怎样**：已经安装的 App 只认内置的那把公钥，用新私钥签的更新会被拒绝。
> 只能让所有用户手动装一次新版本。私钥也不要轮换得太随意，当前没有做「新旧双公钥」过渡。

构建时注入（`make release` 会自动做，手动构建时这样写）：

```bash
CTX_UPDATE_PUBKEY="$(cat keys/update-ed25519.pub)" \
CTX_UPDATE_FEED="https://qclip.example.com/releases/latest.json" \
  make app
```

两个变量都为空时，App 不会显示「检查更新」，也不会在后台发任何请求——自用构建不配置公钥是正常的。

### 2. 选一个存储位置

| 位置 | feed URL | 发版命令 |
|---|---|---|
| GitHub Release | `https://github.com/celeskyking/QClip/releases/latest/download/latest.json` | `make release ARGS="--publish github"` |
| S3 / R2 / OSS | `https://cdn.example.com/qclip/latest.json` | `make release ARGS="--publish s3://bucket/qclip --base-url https://cdn.example.com/qclip"` |
| 自己的静态目录（Caddy） | `https://qclip.example.com/releases/latest.json` | `make release ARGS="--publish local --base-url https://qclip.example.com/releases"` |

注意：

- `latest.json` 要 `Cache-Control: no-cache`；安装包可以长缓存（URL 带版本号）。
- GitHub 私有仓库的 asset 需要鉴权，更新源必须是公开可读的。
- S3 不需要开 CORS（App 用 URLSession 直接下载），但要允许公网读。

Caddy 托管静态目录示例：

```caddyfile
handle /releases/* {
    root * /srv/qclip/releases
    file_server
    header /releases/latest.json Cache-Control "no-cache"
}
```

## 发版

1. 改 `internal/version/version.go` 里的 `Version`——这是唯一的版本号来源。
   `CFBundleVersion` 由构建脚本按秒级时间戳生成，不需要手改，但**每次发版必须比上一版大**。
2. 写发布说明 `docs/releases/0.3.0.md`（纯文本即可，会作为 GitHub Release 正文），
   并把变更同步到 [CHANGELOG.md](../CHANGELOG.md)。
3. 打包、签名、上传：

```bash
# 常用目标有短命令（底层仍然是 scripts/release.sh）
make release-github ARGS="--notes-file docs/releases/0.3.0.md"
make release-local  BASE_URL=https://qclip.example.com/releases
make release-s3     S3=s3://bucket/qclip BASE_URL=https://cdn.example.com/qclip

# 需要完全控制参数时走透传
make release ARGS="--publish github --notes-file docs/releases/0.3.0.md"
```

产物（同一个 `VERSION`，App 与服务端一起构建）：

```
dist/releases/QClip-0.3.0-arm64.dmg           首次安装
dist/releases/QClip-0.3.0-arm64.zip           自动更新载荷
dist/releases/latest.json                     sha256 + Ed25519 签名
dist/releases/qclip-0.3.0-linux-amd64.tar.gz  服务端（x86_64）
dist/releases/qclip-0.3.0-linux-arm64.tar.gz  服务端（arm64）
dist/releases/SHA256SUMS                      以上文件的校验和
```

脚本最后会自己跑一次 `qclip-release verify` 和 `shasum -c`，签名/校验不对会直接失败。
服务端二进制通过 `-ldflags -X .../internal/version.Version=$VERSION` 注入版本，可以和
App 用 `qclip version` 互相核对。

### 用 CI 发版（tag 触发）

仓库里已经有 [`.github/workflows/release.yml`](../.github/workflows/release.yml)：
在 `v*` tag 或手动触发时，用 macOS runner 构建、签名并发布 GitHub Release。

一次性配置：把私钥内容加进 repository secret（**不要**提交文件）：

```bash
gh secret set UPDATE_SIGNING_KEY < keys/update-ed25519.key
```

然后每次发版只要：

```bash
# 1. 改 internal/version/version.go 并提交
# 2. 写发布说明 docs/releases/0.3.0.md（可选）
git tag v0.3.0 && git push origin v0.3.0
```

workflow 会先跑一遍 Go 测试（`verify` job），然后：

1. `image` job 构建并推送多架构服务端镜像
   `ghcr.io/celeskyking/qclip:<version>`（linux/amd64 + linux/arm64）；稳定版才额外推 `:latest`；
2. `macos` job 校验 tag 与 `version.go` 一致、从私钥推导公钥、构建 DMG + 更新 zip、
   交叉编译服务端 Linux 二进制、生成签名清单和 `SHA256SUMS`；
3. 最后用 `gh release` 一次性上传整包。

`macos` job 依赖 `image`：镜像推送失败就不会发 Release，避免出现「只有 App、没有服务端」的版本。

> 第一次发布后，去 GitHub 的 Packages 页面把 `qclip` 镜像可见性设为 public，
> 否则别人匿名 `docker pull` 会 401。

本地 `make release` 会产出 DMG + 服务端二进制 + 校验和，但**不会推送镜像**；
要完整包含镜像请走 tag/CI 流程。

想发布带 Developer ID 签名 + 公证的版本，再加这些 secret：

| secret | 内容 |
|---|---|
| `APPLE_CERT_P12` | Developer ID Application 证书 `.p12` 的 base64 |
| `APPLE_CERT_PASSWORD` | 证书密码 |
| `KEYCHAIN_PASSWORD` | CI 临时钥匙串密码（随机生成即可） |
| `APPLE_ID` / `APPLE_TEAM_ID` | 公证账号与 Team ID |
| `APPLE_APP_PASSWORD` | Apple ID 的 app-specific password |

一旦设置了 `APPLE_CERT_P12`，其余的证书密码和公证凭据就缺一不可：workflow 会拒绝
"只有证书、没有公证"的半签名发布（那种包会被 Gatekeeper 拦）。完全不设
`APPLE_CERT_P12` 时，CI 发布的是 ad-hoc 包，只适合自用/内测。

> runner 是 arm64，只产出 arm64 包。Intel 包需要在 Intel 机器上用 `--merge` 合并，
> 或者给 workflow 加一个 `macos-15-intel` job（两者共用私钥、版本号和 build 号）。

### 双架构

`build.sh` 只产出本机架构。要同时支持 Apple Silicon 和 Intel：在两台机器上各构建一次，
第二次加 `--merge` 把另一架构的条目继承过来，并重新签名：

```bash
# Intel 机器上，版本号和 build 必须与第一次保持一致
make release ARGS='--publish local --base-url https://.../releases --merge /path/to/arm64/latest.json'
```

### 预发布（RC）

候选版本用 `x.y.z-rc.N` 形式，tag 仍是 `v<version>`。发版脚本会自动把它标成
GitHub prerelease，不更新 `latest`，Docker 镜像也只打版本 tag，不打 `:latest`。
预发布版本的版本比较按语义化版本处理：`0.3.0-rc.1 < 0.3.0`，所以 RC 装好后
可以正常收到正式版 0.3.0 的自动更新；反过来的 0.2.0 不会因为 RC 被推送到
stable `latest.json` 而收到它。

### 版本只升不降

App 只接受「版本号更大，或版本号相同但 build 更大」的清单，否则静默忽略。
版本比较按语义化版本处理预发布后缀（`0.3.0-rc.1 < 0.3.0`），build metadata 忽略。
发布带 bug 的版本后，只能发一个版本号更高的版本修复，不能回滚版本号。

## 首次安装包（DMG）

自动更新用 zip；发给别人第一次安装用 DMG：

```bash
make dmg          # 产出 dist/QClip-<version>-<arch>.dmg
```

脚本会构建（复用 `keys/` 里的公钥，并把 feed 指向 GitHub 最新 release），把 `.app`
和指向 `/Applications` 的快捷方式放进临时目录，用 `hdiutil` 打成压缩 DMG 并校验。
挂载后把 QClip 拖进 Applications 即可。

分发用的签名 / 公证：

```bash
CTX_CODESIGN_IDENTITY="Developer ID Application: Your Name (TEAMID)" \
CTX_NOTARY_PROFILE=qclip-notary \
  make dmg
```

- 有 identity 时先签 App，再签 DMG；
- 有 notary profile 时对 DMG 做 `notarytool submit` + `stapler staple` + `spctl` 校验；
- `SKIP_BUILD=1 make dmg` 复用 `dist/QClip.app`（例如已经手动公证过的构建）。

DMG 只负责第一次安装；之后的更新仍然下载 `release.sh` 产出的 zip。两者要用同一套
签名身份，否则更新后辅助功能授权会重置。

## 本地全链路测试

不需要真实域名，也不要动线上 release：

```bash
# 1. 当前版本（比如 0.2.0）构建并装进 /Applications，作为"旧版本"
CTX_UPDATE_PUBKEY="$(cat keys/update-ed25519.pub)" make install

# 2. 把 version.go 改成 0.2.1，发布到本地目录
make release ARGS="--publish local --base-url http://127.0.0.1:8788"

# 3. 起一个静态服务（App 只对 127.0.0.1/localhost 放行 http）
python3 -m http.server 8788 --directory dist/releases

# 4. 让旧版 App 指向这个 feed（环境变量优先于 Info.plist）
QCLIP_UPDATE_FEED="http://127.0.0.1:8788/latest.json" \
  "/Applications/QClip.app/Contents/MacOS/ContextInbox"

# 5. 菜单栏 → 检查更新…
```

排查用的两个日志：

- `/tmp/qclip-update.log`：安装脚本（替换 bundle、回滚、重启）
- `/tmp/ctx-app.log`：App 自身事件，包括 `update: ...` 开头的行

不想启动 App 时，可以只跑签名交叉自检：

```bash
make update-selftest   # Go 端签名 → Swift 端验签；篡改清单/安装包必须失败
```

## 签名：两套，不要混

### A. 更新清单签名（必须，已经接入）

Ed25519，和 Apple 账号无关。签名覆盖：

```
product / version / build / minOS
每个架构的 sha256 / 大小 / 下载地址
```

规范化文本的格式定义在 `internal/release/manifest.go` 的 `Payload()`，Swift 端
`UpdateCore.payload(for:)` 逐字节复刻；`make update-selftest` 会验证两边一致。

私钥在发版机上，`qclip-release manifest` 用它签名；App 只持有公钥。CI 里把私钥写进文件再指过去：

```bash
export CTX_UPDATE_KEY_FILE=/run/secrets/qclip-update.key
export CTX_UPDATE_PUBKEY_FILE=/run/secrets/qclip-update.pub
make release ARGS="--publish github"
```

### B. Apple 代码签名 + 公证（分发给别人时需要）

当前默认是 **ad-hoc 签名**（`codesign --sign -`）。两个后果：

- 别人从网上下载，Gatekeeper 会拦：「无法验证开发者」或「已损坏」；
- **每次构建签名身份都会变**。辅助功能（自动 ⌘V）的授权是按签名身份记录的，
  所以自动更新后大概率要重新授权一次。

只给自己用可以不做；要发给别人，必须按下面走一遍。

#### 1. 准备证书

1. 加入 Apple Developer Program（个人/公司 99 美元/年）。
2. 在 Xcode → Settings → Accounts 或 developer.apple.com 创建 **Developer ID Application** 证书
   （需要先在本机钥匙串生成 CSR）。
3. 确认本机可用：

```bash
security find-identity -v -p codesigning
# 应该看到 "Developer ID Application: Your Name (TEAMID)"
```

#### 2. 用证书构建

```bash
export CTX_CODESIGN_IDENTITY="Developer ID Application: Your Name (TEAMID)"
make release ARGS="--publish local --base-url https://qclip.example.com/releases"
```

`build.sh` 会先签嵌套的 `Contents/MacOS/qclip`，再签整个 `.app`，带
`--options runtime --timestamp`。证书方式下签名失败会让构建直接失败，避免产出半签名包。

#### 3. 公证（notarize）+ 装订（staple）

Apple 的公证服务扫描二进制、生成票据；票据要 staple 进 app，用户离线也能通过 Gatekeeper。
先存一次公证凭据（用 Apple ID 的 app-specific password，或 App Store Connect API Key）：

```bash
xcrun notarytool store-credentials qclip-notary \
  --apple-id "you@example.com" \
  --team-id "TEAMID" \
  --password "abcd-efgh-ijkl-mnop"   # app-specific password
```

然后让 `release.sh` 在打包前自动公证（设置 `CTX_NOTARY_PROFILE` 即可）：

```bash
export CTX_NOTARY_PROFILE=qclip-notary
make release ARGS="--publish github --notes-file docs/releases/0.3.0.md"
```

等价的手工步骤：

```bash
ditto -c -k --sequesterRsrc --keepParent dist/QClip.app /tmp/QClip-notarize.zip
xcrun notarytool submit /tmp/QClip-notarize.zip --keychain-profile qclip-notary --wait
xcrun stapler staple dist/QClip.app
spctl -a -vvv -t exec dist/QClip.app     # 期望 accepted / source=Notarized Developer ID
```

> 顺序很重要：**先公证 + staple，再打最终更新包**。`release.sh` 已经按这个顺序执行，
> 手工操作时不要反过来。

#### 4. 检查

```bash
codesign -dv --verbose=4 dist/QClip.app            # Authority=Developer ID Application...
codesign --verify --deep --strict dist/QClip.app
spctl -a -vvv -t exec dist/QClip.app
```

## 安全边界

- App 只信任内置公钥签过的清单；更新源（GitHub/S3）被攻破也换不掉安装包，因为没有私钥。
- 清单里的下载地址、哈希、版本号都在签名范围内，改任何一项都会验签失败。
- 安装包必须匹配大小和 SHA-256；解压后再校验 bundle ID 和（有证书时）Team ID。
- 只升不降：重放旧清单不会触发降级。
- 没有做差分更新和灰度渠道；每次都是完整 zip（当前约 5 MB）。
- 更新源必须是 https，只有 `127.0.0.1` / `localhost` 允许 http，方便本地测试。
- 发布说明（`notes`）的 SHA-256 也在签名范围内：更新源被攻破时，不能在"可信"的
  更新弹窗里塞钓鱼文案。

## 代码地图

| 位置 | 作用 |
|---|---|
| `internal/release/manifest.go` | 清单结构、规范化签名文本、签名/验签、合并架构 |
| `cmd/qclip-release/main.go` | `keygen` / `manifest` / `verify` 三个命令 |
| `scripts/release.sh` | 构建 → 打包 → 签名 → 公证 → 上传 |
| `.github/workflows/release.yml` | 推 `v*` tag 自动构建、签名、发布 GitHub Release |
| `macapp/Sources/UpdateCore.swift` | Swift 端验签、SHA-256、版本比较（无 UI 依赖） |
| `macapp/Sources/Updater.swift` | 检查、下载、解包校验、替换重启、菜单栏 UI |
| `macapp/tests/UpdateCoreCheck.swift` | 与 Go 端交叉验证的验签自检 |

## 常见问题

**更新后辅助功能失效 / 需要重新授权**
签名身份变了。用固定的 Developer ID 证书签名后，更新会保留授权；ad-hoc 每次构建都会变。

**提示「已损坏，无法打开」**
没有公证或没有 staple。按上面第 3 步处理；确认用户下载的是公证过的包。

**点「检查更新」没反应**
这个构建没有内置 `CtxUpdateFeedURL` / `CtxUpdatePublicKey`。用 `make release` 构建，
或手动设置环境变量后启动。

**提示签名校验失败**
清单被手工改过，或发版机和 App 内置的公钥不是一对。用 `qclip-release verify` 检查，
并确认构建时注入的是同一把公钥。

**更新完版本号没变**
`macapp/build.sh` 会从 `internal/version/version.go` 注入版本；直接改 Info.plist 没用，
重新构建会覆盖回去。

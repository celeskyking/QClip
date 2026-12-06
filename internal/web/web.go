// Package web 内嵌管理界面。
//
// 拆成 html / css / js 三个文件而不是全部内联，是为了让 CSP 能真正收紧到
// script-src 'self'：只要页面里还有内联脚本，'unsafe-inline' 就省不掉。
// 服务端 `go build` 出来就是完整产品，不需要额外的静态资源托管。
package web

import _ "embed"

// Index 是页面骨架。
//
//go:embed index.html
var Index []byte

// CSS 是全部样式。
//
//go:embed app.css
var CSS []byte

// JS 是全部前端逻辑。
//
//go:embed app.js
var JS []byte

// Logo 是 favicon 与页头标识，与 App 图标同一套造型。
//
//go:embed logo.svg
var Logo []byte

// ThemeBoot 在样式表之前恢复上次选择的主题，避免刷新时闪一下。
//
//go:embed theme.js
var ThemeBoot []byte

// LogoMinimal 是「简约」主题使用的无吉祥物版本标识。
//
//go:embed logo-minimal.svg
var LogoMinimal []byte

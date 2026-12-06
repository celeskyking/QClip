// Package version 保存唯一的版本号，服务端与客户端共用。
package version

// Version 是产品版本。发版时只改这一处。
//
// 用 var 而不是 const：Docker 构建时可以用 -ldflags "-X ..." 注入版本，
// 镜像因此能带上构建来源，而不用每次发版改源码。
var Version = "0.3.0-rc.1"

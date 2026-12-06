// Command qclip 是 QClip 的唯一入口。
//
// 一个二进制同时承担服务端与客户端：
//
//	qclip serve                     启动服务端
//	qclip put / recent / get / pull  客户端
//
// 这样安装只有一个文件，也不会出现"服务器上装了 qclipd、笔记本上装了 ctx"这种分裂。
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/sky/cloud-clipdaboard/internal/cli"
	"github.com/sky/cloud-clipdaboard/internal/server"
	"github.com/sky/cloud-clipdaboard/internal/version"
)

const usage = `qclip — 跨设备粘贴板 + MCP 上下文入口

服务端:
  qclip serve                        启动 HTTP 服务
  qclip token NAME [--tenant HANDLE] [--read-only] 签发设备令牌
  qclip owner HANDLE                 指定唯一 owner（管理员）
  qclip passwd [--tenant HANDLE]     设置登录密码
  qclip tenant create HANDLE         创建成员账号（随机初始密码）
  qclip reindex                      为存量内容重建检索索引
  qclip sweep                        立即清理过期内容

客户端:
  qclip put [flags] [FILE|-]         加密并上传一条内容
  qclip recent [-n N]                最近捕获
  qclip get ID                       打印内容
  qclip pull ID [-o PATH]            下载到文件
  qclip copy ID [-clear-after N]     放回系统剪贴板
  qclip promote ID                   永久保留
  qclip delete ID                    删除
  qclip thread ...                   线程管理
  qclip share / unshare / shared     共享管理
  qclip mcp serve                    本地 stdio 桥（Agent 启动它，配置里无 token）
  qclip mcp listen [--addr H:P]      本地 HTTP 桥（QClip.app 内置使用）
  qclip mcp login [--url U] [--token T]  保存本地桥配置
  qclip mcp status | logout          查看 / 删除本地桥配置
  qclip mcp-config                   打印直连 HTTP 的 MCP 配置

其他:
  qclip version

服务端环境变量:
  CTX_DATABASE_URL   postgres DSN（必需）
  CTX_KEK            32 字节主密钥，hex 或 base64（与 CTX_KEK_FILE 二选一）
  CTX_KEK_FILE       主密钥文件路径（CTX_KEK 为空时读取）
  CTX_KEK_AUTOGEN    首次启动时自动生成 CTX_KEK_FILE（1/true）
  CTX_ADDR           监听地址，默认 127.0.0.1:8787
  CTX_BLOB_DIR       本地密文目录
  CTX_PUBLIC_URL     对外地址（拼签名链接）
  CTX_TTL_HOURS      transient 保留小时数，默认 168

客户端环境变量:
  CTX_URL            服务端地址，默认 http://127.0.0.1:8787
  CTX_TOKEN          bearer token（qclip mcp login 之后可省略）
  CTX_CONFIG         本地桥配置路径覆盖

数据库里的账号、令牌、存储等配置优先于环境变量；初始化请打开网页。
`

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Print(usage)
		os.Exit(2)
	}

	switch args[0] {
	case "-h", "--help", "help":
		fmt.Print(usage)
		return
	case "version":
		fmt.Println("qclip", version.Version)
		return
	case "serve", "token", "owner", "passwd", "tenant", "reindex", "sweep":
		if err := server.Run(args); err != nil {
			fatal(err)
		}
		return
	}

	if err := cli.Run(args); err != nil {
		if errors.Is(err, cli.ErrUsage) {
			fmt.Print(cli.Usage())
			return
		}
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "qclip:", err)
	os.Exit(1)
}

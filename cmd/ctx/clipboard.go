package main

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

// 这个文件处理"把内容放回系统剪贴板"。
//
// 服务端不参与这件事：剪贴板是客户端的能力。
// 各平台差异很大，所以按 GOOS 分支，失败时给出人能看懂的提示而不是 exec 错误。

func setClipboardText(data []byte) error {
	switch runtime.GOOS {
	case "darwin":
		return run("pbcopy", nil, data)
	case "linux":
		// Wayland 优先，X11 兜底。
		if err := run("wl-copy", nil, data); err == nil {
			return nil
		}
		return run("xclip", []string{"-selection", "clipboard"}, data)
	case "windows":
		return run("clip", nil, data)
	default:
		return fmt.Errorf("clipboard is not supported on %s", runtime.GOOS)
	}
}

// 关于"把文件本身放到剪贴板"（Cmd+V 直接粘出附件）：
// macOS 上只能通过 NSPasteboard 写 NSURL/NSFilePromise，命令行没有可靠路径。
// 实测 osascript 的几种写法会静默产生一个空剪贴板，比失败更糟，所以不采用。
// 这部分能力留给 M1.5 的托盘 App，CLI 这里退化成"复制文件路径"。

// clearClipboard 把剪贴板清空，用于 -clear-after。
// 有些平台清空会失败（比如没有图形会话），失败不致命。
func clearClipboard() error {
	return setClipboardText(nil)
}

func run(name string, args []string, stdin []byte) error {
	cmd := exec.Command(name, args...)
	if stdin != nil {
		cmd.Stdin = strings.NewReader(string(stdin))
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		if len(out) > 0 {
			return fmt.Errorf("%s: %v: %s", name, err, strings.TrimSpace(string(out)))
		}
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

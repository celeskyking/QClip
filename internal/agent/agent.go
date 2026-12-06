// Package agent 描述 QClip 支持的 MCP 客户端，并为每个客户端生成接入配置。
//
// 这些文案和格式集中在这里，而不是散落在网页与 CLI 里：
//   - 不同客户端的配置位置、格式、鉴权方式都不一样；
//   - 写错一个字段用户会以为是服务端坏了；
//   - 将来加 `qclip mcp setup` 时可以直接复用同一份生成逻辑。
package agent

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// LocalBridgePort 是 QClip.app 内置本地 MCP 的固定端口。
const LocalBridgePort = "8788"

// 支持的目标 ID。custom 不绑定具体客户端，给用户自己粘贴。
const (
	TargetClaude = "claude-code"
	TargetCodex  = "codex"
	TargetDSH    = "dsh"
	TargetTrae   = "trae"
	TargetPi     = "pi"
	TargetCustom = "custom"
)

// Target 是网页上的一张接入卡片。
type Target struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Summary   string `json:"summary"`
	Transport string `json:"transport"`
	Kind      string `json:"kind"` // command / file / bundle / custom
	EnvToken  bool   `json:"env_token"`
	// Paths 是各平台上配置文件的位置，网页按用户当前系统展示。
	Paths map[string]string `json:"paths,omitempty"`

	// 以下字段由服务端在列出时补全。
	Detected   bool   `json:"detected_on_server"`
	Connected  bool   `json:"connected"`
	DeviceID   string `json:"device_id,omitempty"`
	DeviceName string `json:"device_name,omitempty"`
}

// Step 是一段可复制的接入步骤。
type Step struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Language    string `json:"language"` // shell / json / toml / yaml
	Code        string `json:"code"`
}

// File 是需要在客户端机器上落盘的内容（DSH bundle 用）。
type File struct {
	Path     string `json:"path"`
	Language string `json:"language"`
	Content  string `json:"content"`
}

// Connection 是给某个客户端生成的完整接入材料。
type Connection struct {
	TargetID string   `json:"target_id"`
	Name     string   `json:"name"`
	Mode     string   `json:"mode"` // direct | bridge
	URL      string   `json:"url"`
	Token    string   `json:"token"`
	Snippet  string   `json:"snippet"`
	Steps    []Step   `json:"steps"`
	Files    []File   `json:"files,omitempty"`
	Notes    []string `json:"notes,omitempty"`
}

var catalog = []Target{
	{
		ID:        TargetClaude,
		Name:      "Claude Code",
		Summary:   "Anthropic 官方 CLI / IDE 插件，原生支持 Streamable HTTP。",
		Transport: "streamable-http",
		Kind:      "command",
		Paths: map[string]string{
			"darwin":  "~/.claude.json",
			"linux":   "~/.claude.json",
			"windows": "%USERPROFILE%\\.claude.json",
		},
	},
	{
		ID:        TargetCodex,
		Name:      "Codex",
		Summary:   "OpenAI Codex CLI，用 bearer token 环境变量连接 HTTP MCP。",
		Transport: "streamable-http",
		Kind:      "command",
		EnvToken:  true,
		Paths: map[string]string{
			"darwin":  "~/.codex/config.toml",
			"linux":   "~/.codex/config.toml",
			"windows": "%USERPROFILE%\\.codex\\config.toml",
		},
	},
	{
		ID:        TargetDSH,
		Name:      "DSH",
		Summary:   "DeepSeek Harness，通过配置型 bundle 注册 MCP client。",
		Transport: "streamable-http",
		Kind:      "bundle",
		EnvToken:  true,
		Paths: map[string]string{
			"darwin":  "~/.dsh/profiles/<profile>",
			"linux":   "~/.dsh/profiles/<profile>",
			"windows": "%USERPROFILE%\\.dsh\\profiles\\<profile>",
		},
	},
	{
		ID:        TargetTrae,
		Name:      "Trae",
		Summary:   "Trae IDE 的 MCP 配置（HTTP + headers）。",
		Transport: "streamable-http",
		Kind:      "file",
		Paths: map[string]string{
			"darwin":  "~/Library/Application Support/Trae CN/User/mcp.json",
			"linux":   "~/.config/Trae CN/User/mcp.json",
			"windows": "%APPDATA%\\Trae CN\\User\\mcp.json",
		},
	},
	{
		ID:        TargetPi,
		Name:      "Pi",
		Summary:   "pi coding agent，支持 url + bearer token 环境变量。",
		Transport: "streamable-http",
		Kind:      "command",
		EnvToken:  true,
		Paths: map[string]string{
			"darwin":  "~/.pi/agent/mcp.json",
			"linux":   "~/.pi/agent/mcp.json",
			"windows": "%USERPROFILE%\\.pi\\agent\\mcp.json",
		},
	},
	{
		ID:        TargetCustom,
		Name:      "自定义 JSON",
		Summary:   "任何支持 mcpServers 的客户端：自己复制或下载这段 JSON。",
		Transport: "streamable-http",
		Kind:      "custom",
	},
}

// Catalog 返回全部支持的客户端（未做检测）。
func Catalog() []Target {
	out := make([]Target, len(catalog))
	copy(out, catalog)
	return out
}

// Lookup 返回一个目标；不存在时 ok=false。
func Lookup(id string) (Target, bool) {
	for _, t := range catalog {
		if t.ID == id {
			return t, true
		}
	}
	return Target{}, false
}

// Detected 检查某个客户端的 CLI 或配置文件是否在 QClip 服务器本机存在。
//
// 注意：网页用户可能在自己的笔记本上访问远程 QClip，浏览器无法读取本机
// 文件系统。这里检测的是服务器所在机器，UI 必须如实标注，不能假装"已安装"。
func Detected(id string) bool {
	switch id {
	case TargetClaude:
		return lookPath("claude") || pathExists("~/.claude.json")
	case TargetCodex:
		return lookPath("codex") || pathExists("~/.codex/config.toml")
	case TargetDSH:
		return lookPath("dsh") || pathExists("~/.dsh")
	case TargetTrae:
		return pathExists("~/Library/Application Support/Trae CN/User/mcp.json") ||
			pathExists("~/Library/Application Support/Trae/User/mcp.json") ||
			pathExists("~/.config/Trae CN/User/mcp.json")
	case TargetPi:
		return lookPath("pi") || pathExists("~/.pi")
	}
	return false
}

// ValidateBaseURL 校验用户填写的 QClip 服务地址，返回去掉末尾斜杠的规范形式。
func ValidateBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty URL")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("URL must not contain control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("URL must start with http:// or https://")
	}
	if u.Host == "" {
		return "", fmt.Errorf("URL is missing a host")
	}
	if u.User != nil {
		return "", fmt.Errorf("URL must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("URL must not contain a query or fragment")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// Build 生成某个客户端的接入材料。
//
// goos 是用户所在系统（网页从浏览器的 platform 推断），而不是服务器系统：
// 配置文件路径必须按用户机器来。
func Build(id, baseURL, token, goos string) (Connection, bool) {
	t, ok := Lookup(id)
	if !ok {
		return Connection{}, false
	}
	if goos != "darwin" && goos != "linux" && goos != "windows" {
		goos = runtime.GOOS
	}
	baseURL = normalizeBase(baseURL)
	mcpURL := baseURL + "/mcp"

	conn := Connection{TargetID: id, Name: t.Name, Mode: "direct", URL: mcpURL, Token: token}

	// 所有客户端都共用一个只读 token；这句提示统一加，避免用户以为是全权令牌。
	noteToken := "令牌已按只读权限签发，只显示这一次；可在「管理 → 设备」随时撤销。"

	switch id {
	case TargetClaude:
		cfgPath := t.Paths[goos]
		cfg := map[string]any{
			"mcpServers": map[string]any{
				"qclip": map[string]any{
					"type": "http",
					"url":  mcpURL,
					"headers": map[string]string{
						"Authorization": "Bearer " + token,
					},
				},
			},
		}
		conn.Snippet = prettyJSON(cfg)
		conn.Steps = []Step{
			{
				Title:       "方式一：Claude Code CLI（推荐）",
				Description: "--scope user 让所有项目都能用；去掉它则只对当前项目生效。",
				Language:    "shell",
				Code: fmt.Sprintf(
					"claude mcp add --transport http --scope user qclip %q --header %q",
					mcpURL, "Authorization: Bearer "+token),
			},
			{
				Title:       "方式二：手动编辑 " + cfgPath,
				Description: "把下面这段合并进 mcpServers；已有其它 server 时不要整段覆盖。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}
		conn.Notes = []string{noteToken, "Claude Code 会把 token 写进配置文件，注意该文件的权限。"}

	case TargetCodex:
		cfgPath := t.Paths[goos]
		conn.Snippet = fmt.Sprintf("[mcp_servers.qclip]\nurl = %q\nbearer_token_env_var = %q\n", mcpURL, "QCLIP_TOKEN")
		conn.Steps = []Step{
			{
				Title:       "第一步：设置环境变量",
				Description: "把下面一行写进 ~/.zshrc、~/.bashrc 或 Windows 的用户环境变量；Codex 启动时读取。",
				Language:    "shell",
				Code:        fmt.Sprintf("export QCLIP_TOKEN='%s'", token),
			},
			{
				Title:       "第二步：注册 MCP server",
				Description: "由 Codex 自己写入配置，不需要手改 TOML。",
				Language:    "shell",
				Code: fmt.Sprintf(
					"codex mcp add qclip --url %q --bearer-token-env-var QCLIP_TOKEN", mcpURL),
			},
			{
				Title:       "等价的 TOML（手动配置时用）",
				Description: "位置：" + cfgPath,
				Language:    "toml",
				Code:        conn.Snippet,
			},
		}
		conn.Notes = []string{noteToken, "token 只放在环境变量里，不写进 config.toml。"}

	case TargetDSH:
		conn.Snippet = dshYAML(mcpURL)
		conn.Files = []File{
			{Path: "package.json", Language: "json", Content: dshPackageJSON()},
			{Path: "cordis.patch.yml", Language: "yaml", Content: conn.Snippet},
		}
		conn.Steps = []Step{
			{
				Title:       "第一步：准备 bundle",
				Description: "新建一个目录（例如 ~/.qclip-dsh），把下面两个文件按文件名保存进去。",
				Language:    "shell",
				Code:        "mkdir -p ~/.qclip-dsh",
			},
			{
				Title:       "第二步：安装到 DSH profile",
				Description: "把 <profile> 换成 desktop / web / tui 等实际 profile，然后重启 DSH。",
				Language:    "shell",
				Code:        "dsh plugin --profile <profile> add ~/.qclip-dsh",
			},
			{
				Title:       "第三步：提供 token 环境变量",
				Description: "DSH 通过 process.env 读取，token 不落盘；写进 shell 配置更省事。",
				Language:    "shell",
				Code:        fmt.Sprintf("export QCLIP_TOKEN='%s'", token),
			},
		}
		conn.Notes = []string{noteToken, "DSH 的 MCP 配置必须走配置型 bundle，不能只改一个通用 mcp.json。"}

	case TargetTrae:
		cfg := map[string]any{
			"mcpServers": map[string]any{
				"qclip": map[string]any{
					"url": mcpURL,
					"headers": map[string]string{
						"Authorization": "Bearer " + token,
					},
				},
			},
		}
		conn.Snippet = prettyJSON(cfg)
		conn.Steps = []Step{
			{
				Title:       "项目级：写入 .trae/mcp.json",
				Description: "在项目根目录放这个文件；然后在 设置 → MCP 里打开「启用项目级 MCP」。",
				Language:    "json",
				Code:        conn.Snippet,
			},
			{
				Title:       "全局：写入 " + t.Paths[goos],
				Description: "对所有项目生效。国际版 Trae 的目录名可能是 Trae 而不是 Trae CN。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}
		conn.Notes = []string{noteToken, "Trae 的 mcp.json 是明文，建议 chmod 600，并使用这个专用只读令牌。"}

	case TargetPi:
		cfg := map[string]any{
			"mcpServers": map[string]any{
				"qclip": map[string]any{
					"url": mcpURL,
					"headers": map[string]string{
						"Authorization": "Bearer ${QCLIP_TOKEN}",
					},
				},
			},
		}
		conn.Snippet = prettyJSON(cfg)
		conn.Steps = []Step{
			{
				Title:       "第一步：设置环境变量",
				Description: "Pi 启动时读取；写进 shell 配置更省事。",
				Language:    "shell",
				Code:        fmt.Sprintf("export QCLIP_TOKEN='%s'", token),
			},
			{
				Title:       "第二步：注册 MCP server",
				Description: "Pi 会写入自己的 mcp.json，token 不落盘。",
				Language:    "shell",
				Code: fmt.Sprintf(
					"pi mcp add qclip --url %q --bearer-token-env-var QCLIP_TOKEN", mcpURL),
			},
			{
				Title:       "等价的 mcp.json（手动配置时用）",
				Description: "用户级：" + t.Paths[goos] + "；项目级：.pi/mcp.json。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}
		conn.Notes = []string{noteToken, "Pi 通过 ${QCLIP_TOKEN} 读取 token，不写进 mcp.json。"}

	case TargetCustom:
		cfg := map[string]any{
			"mcpServers": map[string]any{
				"qclip": map[string]any{
					"type": "http",
					"url":  mcpURL,
					"headers": map[string]string{
						"Authorization": "Bearer " + token,
					},
				},
			},
		}
		conn.Snippet = prettyJSON(cfg)
		conn.Steps = []Step{
			{
				Title:       "复制到任意支持 MCP 的客户端",
				Description: "标准 mcpServers 结构；如果客户端要求 Streamable HTTP，传输类型选 http 即可。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}
		conn.Notes = []string{noteToken}
	}

	return conn, true
}

// BuildBridge 生成"本地 stdio 桥"的 Agent 配置：Agent 只启动 qclip mcp serve，
// token 由本机 localconfig 提供，不出现在 Agent 配置里。
func BuildBridge(id, baseURL, goos string) (Connection, bool) {
	t, ok := Lookup(id)
	if !ok {
		return Connection{}, false
	}
	if goos != "darwin" && goos != "linux" && goos != "windows" {
		goos = runtime.GOOS
	}
	conn := Connection{TargetID: id, Name: t.Name, Mode: "bridge", URL: normalizeBase(baseURL)}

	switch id {
	case TargetClaude:
		cfgPath := t.Paths[goos]
		conn.Snippet = bridgeJSON()
		conn.Steps = []Step{
			{
				Title:       "方式一：Claude Code CLI（推荐）",
				Description: "注册一个本地 stdio server，不需要 URL 或 token。",
				Language:    "shell",
				Code:        "claude mcp add qclip -- qclip mcp serve",
			},
			{
				Title:       "方式二：手动编辑 " + cfgPath,
				Description: "把下面这段合并进 mcpServers。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}

	case TargetCodex:
		conn.Snippet = "[mcp_servers.qclip]\ncommand = \"qclip\"\nargs = [\"mcp\", \"serve\"]\n"
		conn.Steps = []Step{
			{
				Title:       "注册本地 stdio server",
				Description: "Codex 会启动 qclip，qclip 再去连 QClip 服务端。",
				Language:    "shell",
				Code:        "codex mcp add qclip -- qclip mcp serve",
			},
			{
				Title:       "等价的 TOML（手动配置时用）",
				Description: "位置：" + t.Paths[goos],
				Language:    "toml",
				Code:        conn.Snippet,
			},
		}

	case TargetDSH:
		conn.Snippet = dshBridgeYAML()
		conn.Files = []File{
			{Path: "package.json", Language: "json", Content: dshPackageJSON()},
			{Path: "cordis.patch.yml", Language: "yaml", Content: conn.Snippet},
		}
		conn.Steps = []Step{
			{
				Title:       "第一步：准备 bundle",
				Description: "新建目录（例如 ~/.qclip-dsh），把下面两个文件保存进去。",
				Language:    "shell",
				Code:        "mkdir -p ~/.qclip-dsh",
			},
			{
				Title:       "第二步：安装到 DSH profile",
				Description: "把 <profile> 换成 desktop / web / tui 等实际 profile，然后重启 DSH。",
				Language:    "shell",
				Code:        "dsh plugin --profile <profile> add ~/.qclip-dsh",
			},
		}

	case TargetTrae:
		conn.Snippet = bridgeJSON()
		conn.Steps = []Step{
			{
				Title:       "项目级：写入 .trae/mcp.json",
				Description: "然后在 设置 → MCP → 本地 打开「启用项目级 MCP」。",
				Language:    "json",
				Code:        conn.Snippet,
			},
			{
				Title:       "全局：写入 " + t.Paths[goos],
				Description: "对所有项目生效。国际版目录名可能是 Trae 而不是 Trae CN。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}

	case TargetPi:
		conn.Snippet = bridgeJSON()
		conn.Steps = []Step{
			{
				Title:       "写入 " + t.Paths[goos],
				Description: "项目级也可以写到 .pi/mcp.json。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}

	case TargetCustom:
		conn.Snippet = bridgeJSON()
		conn.Steps = []Step{
			{
				Title:       "本地 stdio 配置",
				Description: "任何支持 stdio MCP 的客户端都可以用；不需要 url 和 token。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}
	}

	conn.Notes = []string{
		"Agent 配置里没有 token：先在这台机器上运行一次 `qclip mcp login`（网页上的「配置本机」会生成命令）。",
		"要求 qclip 在 PATH 上；不在 PATH 时把 command 改成 qclip 的绝对路径。",
	}
	return conn, true
}

func normalizeBase(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	// 允许用户直接粘贴完整的 .../mcp 地址，避免生成 .../mcp/mcp。
	return strings.TrimSuffix(raw, "/mcp")
}

func bridgeJSON() string {
	return prettyJSON(map[string]any{
		"mcpServers": map[string]any{
			"qclip": map[string]any{
				"command": "qclip",
				"args":    []string{"mcp", "serve"},
			},
		},
	})
}

func dshBridgeYAML() string {
	return "- insert:\n" +
		"    - id: qclip-mcp\n" +
		"      name: '@deepseek-ai/dsh-mcp-client'\n" +
		"      config:\n" +
		"        serverName: qclip\n" +
		"        transport: stdio\n" +
		"        command: qclip\n" +
		"        args: ['mcp', 'serve']\n" +
		"        failOnStartupError: true\n"
}

func dshYAML(mcpURL string) string {
	return "- insert:\n" +
		"    - id: qclip-mcp\n" +
		"      name: '@deepseek-ai/dsh-mcp-client'\n" +
		"      config:\n" +
		"        serverName: qclip\n" +
		"        transport: streamable-http\n" +
		"        url: " + mcpURL + "\n" +
		"        headers:\n" +
		"          Authorization: !!js '`Bearer ${process.env.QCLIP_TOKEN}`'\n" +
		"        failOnStartupError: true\n"
}

func dshPackageJSON() string {
	return `{
  "name": "@local/qclip-mcp",
  "version": "1.0.0",
  "private": true,
  "type": "module",
  "files": ["cordis.patch.yml"],
  "dsh": { "bundle": { "patch": "./cordis.patch.yml" } }
}
`
}

func prettyJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func lookPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func pathExists(p string) bool {
	p = expandPath(p)
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// expandPath 只处理 ~ 和 $VAR；%VAR%（Windows）交给上层按需替换。
func expandPath(p string) string {
	if p == "" {
		return ""
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return os.ExpandEnv(p)
}

// ConfigPaths 是各系统上 qclip 本地配置文件的默认位置，供页面提示用户。
func ConfigPaths() map[string]string {
	return map[string]string{
		"darwin":  "~/Library/Application Support/qclip/config.json",
		"linux":   "~/.config/qclip/config.json",
		"windows": "%AppData%\\qclip\\config.json",
	}
}

// BuildLocal 生成"QClip.app 本地 MCP"的配置：App 在 127.0.0.1:8788 上直接读
// 本机加密缓存，不访问 server；Agent 只连这个 loopback URL，配置里没有 token。
func BuildLocal(id, port, goos string) (Connection, bool) {
	t, ok := Lookup(id)
	if !ok {
		return Connection{}, false
	}
	if goos != "darwin" && goos != "linux" && goos != "windows" {
		goos = runtime.GOOS
	}
	localURL := "http://127.0.0.1:" + port + "/mcp"
	conn := Connection{TargetID: id, Name: t.Name, Mode: "app", URL: localURL}

	switch id {
	case TargetClaude:
		conn.Snippet = localHTTPJSON(localURL)
		conn.Steps = []Step{
			{
				Title:       "方式一：Claude Code CLI（推荐）",
				Description: "不需要 header；只要 QClip.app 在运行，读的就是本机缓存。",
				Language:    "shell",
				Code:        "claude mcp add --transport http qclip " + localURL,
			},
			{
				Title:       "方式二：手动编辑 " + t.Paths[goos],
				Description: "把下面这段合并进 mcpServers。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}

	case TargetCodex:
		conn.Snippet = "[mcp_servers.qclip]\nurl = " + quoteTOML(localURL) + "\n"
		conn.Steps = []Step{
			{
				Title:       "注册本地 HTTP server",
				Description: "不需要 bearer token；QClip.app 直接读本机缓存。",
				Language:    "shell",
				Code:        "codex mcp add qclip --url " + localURL,
			},
			{
				Title:       "等价的 TOML（手动配置时用）",
				Description: "位置：" + t.Paths[goos],
				Language:    "toml",
				Code:        conn.Snippet,
			},
		}

	case TargetDSH:
		conn.Snippet = dshLocalYAML(localURL)
		conn.Files = []File{
			{Path: "package.json", Language: "json", Content: dshPackageJSON()},
			{Path: "cordis.patch.yml", Language: "yaml", Content: conn.Snippet},
		}
		conn.Steps = []Step{
			{
				Title:       "第一步：准备 bundle",
				Description: "新建目录（例如 ~/.qclip-dsh），把下面两个文件保存进去。",
				Language:    "shell",
				Code:        "mkdir -p ~/.qclip-dsh",
			},
			{
				Title:       "第二步：安装到 DSH profile",
				Description: "把 <profile> 换成 desktop / web / tui 等实际 profile，然后重启 DSH。",
				Language:    "shell",
				Code:        "dsh plugin --profile <profile> add ~/.qclip-dsh",
			},
		}

	case TargetTrae:
		// Trae 的文档只要求 url + headers，不保证认识 type 字段。
		conn.Snippet = prettyJSON(map[string]any{
			"mcpServers": map[string]any{
				"qclip": map[string]any{"url": localURL},
			},
		})
		conn.Steps = []Step{
			{
				Title:       "项目级：写入 .trae/mcp.json",
				Description: "然后在 设置 → MCP → 本地 打开「启用项目级 MCP」。",
				Language:    "json",
				Code:        conn.Snippet,
			},
			{
				Title:       "全局：写入 " + t.Paths[goos],
				Description: "对所有项目生效。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}

	case TargetPi:
		conn.Snippet = localHTTPJSON(localURL)
		conn.Steps = []Step{
			{
				Title:       "注册本地 HTTP server",
				Description: "不需要 token；QClip.app 直接读本机缓存。",
				Language:    "shell",
				Code:        "pi mcp add qclip --url " + localURL,
			},
			{
				Title:       "等价的 mcp.json",
				Description: "用户级：" + t.Paths[goos] + "；项目级：.pi/mcp.json。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}

	case TargetCustom:
		conn.Snippet = localHTTPJSON(localURL)
		conn.Steps = []Step{
			{
				Title:       "本地 HTTP 配置",
				Description: "任何支持 Streamable HTTP 的客户端都可以用；不需要 header。",
				Language:    "json",
				Code:        conn.Snippet,
			},
		}
	}

	conn.Notes = []string{
		"需要 QClip.app 正在运行（登录自启时自动可用）；App 退出后 MCP 服务停止。",
		"MCP 本地优先：命中直接读 App 的本地加密缓存（最近 50 条，正文按需补齐）；" +
			"未命中由 App 用已登录凭据回源，Agent 不接触 token；离线时退回缓存。",
		"只监听 127.0.0.1:8788，不会暴露到局域网或公网。",
	}
	return conn, true
}

func localHTTPJSON(localURL string) string {
	return prettyJSON(map[string]any{
		"mcpServers": map[string]any{
			"qclip": map[string]any{
				"type": "http",
				"url":  localURL,
			},
		},
	})
}

func dshLocalYAML(localURL string) string {
	return "- insert:\n" +
		"    - id: qclip-mcp\n" +
		"      name: '@deepseek-ai/dsh-mcp-client'\n" +
		"      config:\n" +
		"        serverName: qclip\n" +
		"        transport: streamable-http\n" +
		"        url: " + localURL + "\n" +
		"        failOnStartupError: true\n"
}

func quoteTOML(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Command ctx 是 QClip 的客户端。
//
// 它做两件在服务端做不了的事：
//  1. 在内容离开本机之前就完成加密（服务端只接收密文 + CEK）；
//  2. 把 agent 的 materialize 链接落成磁盘上的真实文件。
package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
	"github.com/sky/cloud-clipdaboard/internal/id"
	"github.com/sky/cloud-clipdaboard/internal/version"
)

const (
	maxInline = 256 << 10 // 与 ctxd 的默认 CTX_MAX_INLINE_KB 对齐
	appName   = "qclip"
)

// ErrUsage 表示调用方没有给出具体命令，dispatcher 会打印帮助。
var ErrUsage = errors.New("usage")

// Run 执行客户端子命令。
func Run(args []string) error {
	if len(args) == 0 {
		return ErrUsage
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "put":
		return cmdPut(rest)
	case "recent":
		return cmdRecent(rest)
	case "get":
		return cmdGet(rest)
	case "pull":
		return cmdPull(rest)
	case "copy":
		return cmdCopy(rest)
	case "promote":
		return cmdPromote(rest)
	case "delete":
		return cmdDelete(rest)
	case "thread":
		return cmdThread(rest)
	case "share":
		return cmdShare(rest)
	case "unshare":
		return cmdUnshare(rest)
	case "shared":
		return cmdShared(rest)
	case "mcp":
		return cmdMCP(rest)
	case "mcp-config":
		return cmdMCPConfig(rest)
	case "version":
		fmt.Println(appName, version.Version)
		return nil
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}

// Usage 返回客户端帮助文本。
func Usage() string { return usage }

const usage = `qclip — QClip client

usage:
  qclip put [flags] [FILE|-]     encrypt and capture a file or stdin
  qclip recent [-n N]            list recent captures
  qclip get ID                   print an item's content
  qclip pull ID [-o PATH]        download an item's content to a file
  qclip copy ID [-clear-after N] put an item on the system clipboard
  qclip promote ID               keep an item forever (skip TTL)
  qclip delete ID                soft-delete an item
  qclip thread list|create|add|show  group captures into a research thread
  qclip share <item|thread> ID --to HANDLE [--live]   share read-only
  qclip unshare GRANT_ID         revoke a share
  qclip shared                   list what others shared with me
  qclip mcp serve                run the local stdio MCP bridge (agents spawn this)
  qclip mcp listen [--addr H:P]  run a loopback HTTP MCP bridge (QClip.app uses this)
  qclip mcp login [--url U] [--token T]   save local bridge config
  qclip mcp status | logout      inspect / remove the local bridge config
  qclip mcp-config               print a direct HTTP MCP config snippet

environment:
  CTX_URL    server base URL (default http://127.0.0.1:8787)
  CTX_TOKEN  bearer token (required unless qclip mcp login was used)
  CTX_CONFIG local bridge config path override

put flags:
  -title TEXT        display title
  -kind KIND         text|link|file|image|note (default: guessed)
  -source-app NAME   where it came from, e.g. WeChat
  -source-url URL    original URL for link items
  -sensitivity VAL   normal|no_agent (no_agent hides it from every agent tool)
`

// ---------------- client ----------------

type client struct {
	base  string
	token string
	http  *http.Client
}

func newClient() (*client, error) {
	base := strings.TrimRight(os.Getenv("CTX_URL"), "/")
	if base == "" {
		base = "http://127.0.0.1:8787"
	}
	token := os.Getenv("CTX_TOKEN")
	if token == "" {
		return nil, errors.New("CTX_TOKEN is not set (run: export CTX_TOKEN=$(qclip token))")
	}
	return &client{
		base:  base,
		token: token,
		http:  &http.Client{Timeout: 120 * time.Second},
	}, nil
}

func (c *client) do(method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	return resp, nil
}

// decodeOrError 把非 2xx 响应变成带服务端消息的 error，
// 否则 CLI 只会吐出 "unexpected status"，排障时非常难受。
func decodeOrError(resp *http.Response, dst any) error {
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			return fmt.Errorf("%s: %s", resp.Status, e.Error)
		}
		return fmt.Errorf("%s: %s", resp.Status, strings.TrimSpace(string(body)))
	}
	if dst == nil {
		return nil
	}
	return json.Unmarshal(body, dst)
}

// ---------------- put ----------------

func cmdPut(args []string) error {
	fs := flag.NewFlagSet("put", flag.ExitOnError)
	title := fs.String("title", "", "display title")
	kind := fs.String("kind", "", "text|link|file|image|note")
	sourceApp := fs.String("source-app", "", "source application")
	sourceURL := fs.String("source-url", "", "original URL")
	sensitivity := fs.String("sensitivity", "", "normal|no_agent")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}

	var (
		data []byte
		name string
	)
	if len(pos) == 0 || pos[0] == "-" {
		data, err = io.ReadAll(os.Stdin)
		name = ""
	} else {
		path := pos[0]
		data, err = os.ReadFile(path)
		name = filepath.Base(path)
	}
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("refusing to capture empty content")
	}

	itemID := id.New()
	cek, err := envelope.NewKey()
	if err != nil {
		return err
	}
	// AAD 绑定 item id：密文被挪到另一条记录上就解不开。
	ct, err := envelope.Seal(cek, data, []byte(itemID))
	if err != nil {
		return err
	}

	k := *kind
	if k == "" {
		k = guessKind(name, data)
	}
	t := *title
	if t == "" {
		t = guessTitle(name, data, k)
	}

	c, err := newClient()
	if err != nil {
		return err
	}

	payload := map[string]any{
		"id":          itemID,
		"kind":        k,
		"title":       t,
		"mime":        guessMime(name, data),
		"source_app":  *sourceApp,
		"source_url":  *sourceURL,
		"cek":         base64.StdEncoding.EncodeToString(cek),
		"sha256":      envelope.SHA256Hex(ct),
		"bytes":       len(ct),
		"sensitivity": *sensitivity,
	}

	if len(ct) <= maxInline {
		payload["content_ct"] = base64.StdEncoding.EncodeToString(ct)
	} else {
		key, err := uploadBlob(c, ct)
		if err != nil {
			return err
		}
		payload["blob_key"] = key
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodPost, "/v1/items", bytes.NewReader(body), "application/json")
	if err != nil {
		return err
	}
	var out struct {
		Item struct {
			ID    string `json:"id"`
			Bytes int64  `json:"bytes"`
		} `json:"item"`
	}
	if err := decodeOrError(resp, &out); err != nil {
		return err
	}

	fmt.Printf("%s  %s  %d bytes\n", out.Item.ID, k, len(data))
	return nil
}

func uploadBlob(c *client, ct []byte) (string, error) {
	resp, err := c.do(http.MethodPost, "/v1/blobs", bytes.NewReader(ct), "application/octet-stream")
	if err != nil {
		return "", err
	}
	var out struct {
		Key string `json:"blob_key"`
	}
	if err := decodeOrError(resp, &out); err != nil {
		return "", err
	}
	return out.Key, nil
}

// ---------------- read ----------------

type itemView struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Title      string    `json:"title"`
	Mime       string    `json:"mime"`
	Bytes      int64     `json:"bytes"`
	SourceApp  string    `json:"source_app"`
	CapturedAt time.Time `json:"captured_at"`
	State      string    `json:"state"`
}

func cmdRecent(args []string) error {
	fs := flag.NewFlagSet("recent", flag.ExitOnError)
	n := fs.Int("n", 10, "how many items")
	_ = fs.Parse(args)

	c, err := newClient()
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodGet, fmt.Sprintf("/v1/items?limit=%d", *n), nil, "")
	if err != nil {
		return err
	}
	var out struct {
		Items []itemView `json:"items"`
	}
	if err := decodeOrError(resp, &out); err != nil {
		return err
	}
	if len(out.Items) == 0 {
		fmt.Println("(empty)")
		return nil
	}
	for _, it := range out.Items {
		// 完整 id：截断后没法直接喂给 `qclip get`
		fmt.Printf("%s  %-5s  %7d  %s  %s\n",
			it.CapturedAt.Local().Format("01-02 15:04"),
			it.Kind,
			it.Bytes,
			truncate(displayTitle(it), 24),
			it.ID,
		)
	}
	return nil
}

func cmdGet(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: qclip get ID")
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodGet, "/v1/items/"+args[0]+"/content", nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}
	_, err = io.Copy(os.Stdout, resp.Body)
	return err
}

func cmdPull(args []string) error {
	fs := flag.NewFlagSet("pull", flag.ExitOnError)
	out := fs.String("o", "", "output path")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: qclip pull ID [-o PATH]")
	}
	itemID := pos[0]

	c, err := newClient()
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodGet, "/v1/items/"+itemID+"/content", nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s", resp.Status)
	}

	path := *out
	if path == "" {
		path = itemID
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	n, err := io.Copy(f, resp.Body)
	if err != nil {
		return err
	}
	fmt.Printf("%s  %d bytes\n", path, n)
	return nil
}

// cmdCopy 把一条内容放回系统剪贴板。
//
// 这是"捕获 → agent 读"之外的另一条腿：inbox 是记忆，剪贴板是手。
// 文本直接进 pbcopy；文件放到缓存目录后以文件形式进剪贴板，
// 效果等同于在 Finder 里 Cmd+C，粘到聊天窗就是附件。
func cmdCopy(args []string) error {
	fs := flag.NewFlagSet("copy", flag.ExitOnError)
	clearAfter := fs.Int("clear-after", 0, "clear the clipboard after N seconds")
	pos, err := parseArgs(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 {
		return errors.New("usage: qclip copy ID [-clear-after N]")
	}
	itemID := pos[0]

	c, err := newClient()
	if err != nil {
		return err
	}

	metaResp, err := c.do(http.MethodGet, "/v1/items/"+itemID, nil, "")
	if err != nil {
		return err
	}
	var meta struct {
		Item itemView `json:"item"`
	}
	if err := decodeOrError(metaResp, &meta); err != nil {
		return err
	}

	contentResp, err := c.do(http.MethodGet, "/v1/items/"+itemID+"/content", nil, "")
	if err != nil {
		return err
	}
	body, err := readAllLimit(contentResp, 64<<20)
	if err != nil {
		return err
	}

	it := meta.Item
	switch it.Kind {
	case "file", "image":
		// 文件本身进剪贴板需要 NSPasteboard，命令行做不可靠，
		// 所以退化成"把落盘路径放到剪贴板"，并明确告诉用户文件在哪。
		path, err := writeCacheFile(itemID, it, body)
		if err != nil {
			return fmt.Errorf("cannot cache file: %w", err)
		}
		if err := setClipboardText([]byte(path)); err != nil {
			return fmt.Errorf("cannot write clipboard: %w", err)
		}
		fmt.Printf("file saved → %s\nclipboard holds the path (附件粘贴需要托盘 App，见 docs/spec-v1.md §8)\n", path)
	default:
		if err := setClipboardText(body); err != nil {
			return fmt.Errorf("cannot write clipboard: %w", err)
		}
		fmt.Printf("copied %d bytes → clipboard\n", len(body))
	}

	if *clearAfter > 0 {
		fmt.Printf("clipboard will be cleared in %ds\n", *clearAfter)
		time.Sleep(time.Duration(*clearAfter) * time.Second)
		if err := clearClipboard(); err != nil {
			return fmt.Errorf("cannot clear clipboard: %w", err)
		}
		fmt.Println("clipboard cleared")
	}
	return nil
}

// writeCacheFile 把内容落成带扩展名的缓存文件，供文件剪贴板使用。
func writeCacheFile(itemID string, it itemView, body []byte) (string, error) {
	dir := os.Getenv("CTX_CACHE_DIR")
	if dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			base = os.TempDir()
		}
		dir = filepath.Join(base, "ctx")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}

	ext := filepath.Ext(it.Title)
	if ext == "" {
		if exts, err := mime.ExtensionsByType(it.Mime); err == nil && len(exts) > 0 {
			ext = exts[0]
		}
	}
	name := itemID
	if it.Title != "" {
		safe := strings.NewReplacer("/", "_", "\\", "_", " ", "_").Replace(it.Title)
		name = strings.TrimSuffix(safe, filepath.Ext(safe))
	}
	path := filepath.Join(dir, name+ext)

	if err := os.WriteFile(path, body, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func readAllLimit(resp *http.Response, limit int64) ([]byte, error) {
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func cmdPromote(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: qclip promote ID")
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodPost, "/v1/items/"+args[0]+"/promote", nil, "")
	if err != nil {
		return err
	}
	if err := decodeOrError(resp, nil); err != nil {
		return err
	}
	fmt.Println("promoted — this item no longer expires")
	return nil
}

func cmdDelete(args []string) error {
	if len(args) < 1 {
		return errors.New("usage: qclip delete ID")
	}
	c, err := newClient()
	if err != nil {
		return err
	}
	resp, err := c.do(http.MethodDelete, "/v1/items/"+args[0], nil, "")
	if err != nil {
		return err
	}
	return decodeOrError(resp, nil)
}

// ---------------- mcp ----------------

func cmdMCPConfig(args []string) error {
	c, err := newClient()
	if err != nil {
		return err
	}
	server := map[string]any{
		"type": "http",
		"url":  c.base + "/mcp",
		"headers": map[string]string{
			"Authorization": "Bearer " + c.token,
		},
	}
	cfg := map[string]any{"mcpServers": map[string]any{"qclip": server}}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	sb, _ := json.Marshal(server)
	fmt.Println(string(b))
	fmt.Fprintf(os.Stderr, "\n# Claude Code:\n#   claude mcp add-json qclip '%s'\n# 其他客户端见 docs/agent-setup.md，或网页「接入 Agent」。\n", sb)
	return nil
}

// ---------------- helpers ----------------

// parseArgs 允许 flag 出现在位置参数之后。
// Go 的 flag 包遇到第一个非 flag 参数就停止解析，而 `ctx put file -title x`
// 这种写法对人来说很自然，所以这里自己做一次重排。
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "-") && a != "-":
			flags = append(flags, a)
			if !strings.Contains(a, "=") && !isBoolFlag(fs, strings.TrimLeft(a, "-")) && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		default:
			positional = append(positional, a)
		}
	}
	if err := fs.Parse(flags); err != nil {
		return nil, err
	}
	return positional, nil
}

func isBoolFlag(fs *flag.FlagSet, name string) bool {
	f := fs.Lookup(name)
	if f == nil {
		return false
	}
	if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok {
		return bf.IsBoolFlag()
	}
	return false
}

func guessKind(name string, data []byte) string {
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".heic", ".svg":
		return "image"
	case ".txt", ".md", ".json", ".yaml", ".yml", ".toml", ".csv", ".log", ".go", ".py", ".ts", ".js", ".rs", ".sh":
		return "text"
	}
	if name == "" && utf8.Valid(data) {
		return "text"
	}
	if strings.HasPrefix(string(data), "http://") || strings.HasPrefix(string(data), "https://") {
		return "link"
	}
	if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
		return "text"
	}
	return "file"
}

func guessTitle(name string, data []byte, kind string) string {
	if kind == "link" {
		if line := firstLine(data); line != "" {
			return truncate(line, 200)
		}
	}
	if name != "" && kind == "file" {
		return name
	}
	if kind == "image" && name != "" {
		return name
	}
	if line := firstLine(data); line != "" {
		return truncate(line, 120)
	}
	if name != "" {
		return name
	}
	return "untitled"
}

func guessMime(name string, data []byte) string {
	if name != "" {
		if m := mime.TypeByExtension(filepath.Ext(name)); m != "" {
			return m
		}
	}
	if utf8.Valid(data) && !bytes.ContainsRune(data, 0) {
		return "text/plain; charset=utf-8"
	}
	return "application/octet-stream"
}

func firstLine(data []byte) string {
	s := string(data)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func displayTitle(it itemView) string {
	if it.Title != "" {
		return it.Title
	}
	return it.ID
}

func shortID(s string) string {
	if len(s) >= 8 {
		return s[:8]
	}
	return s
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

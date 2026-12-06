package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/localconfig"
	"github.com/sky/cloud-clipdaboard/internal/mcpbridge"
)

const mcpUsage = `qclip mcp — 本地 MCP 桥（CLI）

usage:
  qclip mcp serve                     run the stdio bridge (used by MCP clients)
  qclip mcp listen [--addr HOST:PORT] run a loopback HTTP bridge (default 127.0.0.1:8788)
  qclip mcp login [--url URL] [--token TOKEN] [--no-verify]
                                      save server URL + device token locally
  qclip mcp status [--offline]        show local config and test the connection
  qclip mcp logout                    remove the local config

Agent 配置（CLI 桥）里只写：{"command":"qclip","args":["mcp","serve"]}
token 保存在本机配置文件中（0600），不会出现在每个 Agent 的配置里。
新版 QClip.app 的 MCP 已内嵌在 App 里，只读本机缓存；qclip mcp listen 仅供旧版 App 使用。
`

func cmdMCP(args []string) error {
	if len(args) == 0 {
		fmt.Print(mcpUsage)
		return nil
	}
	switch args[0] {
	case "serve":
		return cmdMCPServe(args[1:])
	case "listen":
		return cmdMCPListen(args[1:])
	case "login":
		return cmdMCPLogin(args[1:])
	case "logout":
		return cmdMCPLogout(args[1:])
	case "status":
		return cmdMCPStatus(args[1:])
	case "help", "-h", "--help":
		fmt.Print(mcpUsage)
		return nil
	default:
		return fmt.Errorf("unknown mcp command %q\n\n%s", args[0], mcpUsage)
	}
}

func cmdMCPServe(args []string) error {
	if len(args) > 0 {
		return errors.New("usage: qclip mcp serve")
	}
	cfg, err := bridgeConfig()
	if err != nil {
		return err
	}
	return mcpbridge.Serve(os.Stdin, os.Stdout, mcpbridge.Config{URL: cfg.URL, Token: cfg.Token})
}

// cmdMCPListen 在本机 loopback 上跑一个 HTTP MCP 反向代理。
//
// 新版 QClip.app 已改为进程内 MCP（直接读本机缓存），不再调用这个命令；
// 保留它只是为了不打断旧版 App / 自定义脚本。
func cmdMCPListen(args []string) error {
	fs := flag.NewFlagSet("mcp listen", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8788", "listen address (loopback only)")
	exitOnEOF := fs.Bool("exit-on-stdin-eof", false, "exit when stdin closes (parent process died)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := validateLoopbackAddr(*addr); err != nil {
		return err
	}
	cfg, err := bridgeConfig()
	if err != nil {
		return err
	}
	proxy, err := mcpbridge.NewLocalProxy(mcpbridge.Config{URL: cfg.URL, Token: cfg.Token})
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.Handle("/mcp", proxy)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		// 不只检查本地进程：顺手验证上游可达且令牌有效，
		// App 设置页的「运行中」才有意义。
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, cfg.URL+"/v1/me", nil)
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+cfg.Token)
			client := &http.Client{Timeout: 2 * time.Second}
			if resp, derr := client.Do(req); derr == nil {
				resp.Body.Close()
				err = nil
				if resp.StatusCode != http.StatusOK {
					err = fmt.Errorf("upstream status %d", resp.StatusCode)
				}
			} else {
				err = derr
			}
		}
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			payload, _ := json.Marshal(map[string]any{"ok": false, "error": err.Error()})
			_, _ = w.Write(payload)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// App 被强杀时，父进程写端关闭 → 桥自动退出，避免孤儿进程占着端口。
	if *exitOnEOF {
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}

	fmt.Fprintf(os.Stderr, "qclip mcp listen on http://%s/mcp → %s\n", *addr, cfg.URL)
	errCh := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func validateLoopbackAddr(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	if port == "" {
		return fmt.Errorf("listen address %q is missing a port", addr)
	}
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return nil
	default:
		return fmt.Errorf("refusing to listen on %q: the local MCP bridge must bind to loopback (127.0.0.1)", addr)
	}
}

func cmdMCPLogin(args []string) error {
	fs := flag.NewFlagSet("mcp login", flag.ContinueOnError)
	urlFlag := fs.String("url", "", "QClip server URL")
	tokenFlag := fs.String("token", "", "device token (a read-only token is recommended)")
	noVerify := fs.Bool("no-verify", false, "save without checking the connection")
	if err := fs.Parse(args); err != nil {
		return err
	}

	rawURL := firstNonEmpty(*urlFlag, os.Getenv("CTX_URL"), "http://127.0.0.1:8787")
	base, err := mcpbridge.NormalizeBaseURL(rawURL)
	if err != nil {
		return err
	}

	token := strings.TrimSpace(firstNonEmpty(*tokenFlag, os.Getenv("CTX_TOKEN")))
	if token == "" {
		token, err = readHidden("Token（输入不回显）: ")
		if err != nil {
			return err
		}
	}
	if token == "" {
		return errors.New("no token provided")
	}

	if !*noVerify {
		me, err := fetchMe(base, token)
		if err != nil {
			return fmt.Errorf("connect check failed: %w（确认地址和 token；或用 --no-verify 跳过）", err)
		}
		fmt.Printf("connected as %s\n", me.Handle)
		if hasScope(me.Scopes, "write:self") {
			fmt.Println("注意：这是读写令牌。给 Agent 用的桥建议改用 `qclip token NAME --read-only`。")
		}
	}

	path, err := localconfig.Save(localconfig.Config{URL: base, Token: token})
	if err != nil {
		return err
	}
	fmt.Printf("saved %s\n", path)
	fmt.Println(`Agent 配置：{"command":"qclip","args":["mcp","serve"]}`)
	return nil
}

func cmdMCPLogout(args []string) error {
	if len(args) > 0 {
		return errors.New("usage: qclip mcp logout")
	}
	path, err := localconfig.Remove()
	if err != nil {
		return err
	}
	fmt.Printf("removed %s\n", path)
	return nil
}

func cmdMCPStatus(args []string) error {
	fs := flag.NewFlagSet("mcp status", flag.ContinueOnError)
	offline := fs.Bool("offline", false, "do not test the connection")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := localconfig.Load()
	if errors.Is(err, localconfig.ErrNotConfigured) {
		path, _ := localconfig.Path()
		fmt.Printf("not configured (%s)\nrun: qclip mcp login --url <QClip URL>\n", path)
		return nil
	}
	if err != nil {
		return err
	}
	path, _ := localconfig.Path()
	fmt.Printf("config: %s\nurl:    %s\ntoken:  %s\n", path, cfg.URL, redactToken(cfg.Token))
	if *offline {
		return nil
	}
	me, err := fetchMe(cfg.URL, cfg.Token)
	if err != nil {
		fmt.Printf("connection: failed: %v\n", err)
		return err
	}
	fmt.Printf("connection: ok (%s, scopes: %s)\n", me.Handle, strings.Join(me.Scopes, ","))
	return nil
}

// bridgeConfig 解析桥的连接配置：环境变量覆盖本地文件，便于临时切换实例。
func bridgeConfig() (localconfig.Config, error) {
	cfg, err := localconfig.Load()
	if errors.Is(err, localconfig.ErrNotConfigured) {
		cfg = localconfig.Config{}
	} else if err != nil {
		return localconfig.Config{}, err
	}
	if v := strings.TrimSpace(os.Getenv("CTX_URL")); v != "" {
		cfg.URL = v
	}
	if v := strings.TrimSpace(os.Getenv("CTX_TOKEN")); v != "" {
		cfg.Token = v
	}
	if cfg.URL == "" || cfg.Token == "" {
		return localconfig.Config{}, errors.New(
			"没有本地配置：先运行 qclip mcp login --url <QClip URL>，或设置 CTX_URL / CTX_TOKEN")
	}
	return cfg, nil
}

type meResponse struct {
	Handle string   `json:"handle"`
	Scopes []string `json:"scopes"`
}

func fetchMe(base, token string) (meResponse, error) {
	req, err := http.NewRequest(http.MethodGet, base+"/v1/me", nil)
	if err != nil {
		return meResponse{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return meResponse{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		msg := strings.TrimSpace(string(body))
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			msg = e.Error
		}
		return meResponse{}, fmt.Errorf("%s: %s", resp.Status, msg)
	}
	var me meResponse
	if err := json.Unmarshal(body, &me); err != nil {
		return meResponse{}, fmt.Errorf("invalid response: %w", err)
	}
	return me, nil
}

func hasScope(scopes []string, want string) bool {
	for _, s := range scopes {
		if s == want {
			return true
		}
	}
	return false
}

func redactToken(token string) string {
	if len(token) <= 8 {
		return "****"
	}
	return token[:4] + "…" + token[len(token)-4:]
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// readHidden 读一行输入；终端上尽量关掉回显。Windows 没有 stty 时退回明文输入。
func readHidden(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	terminal := false
	if fi, err := os.Stdin.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		terminal = true
	}
	if terminal {
		if err := exec.Command("stty", "-echo").Run(); err == nil {
			defer func() {
				_ = exec.Command("stty", "echo").Run()
				fmt.Fprintln(os.Stderr)
			}()
		}
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}

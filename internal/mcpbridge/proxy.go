package mcpbridge

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

// LocalProxy 是监听在本机 loopback 上的 MCP 反向代理。
//
// 它和 stdio 桥共用同一份上游配置，但面向"不能启动子进程、只能连 URL"的客户端：
//
//	Agent ──http://127.0.0.1:8788/mcp──▶ LocalProxy ──HTTPS+Bearer──▶ QClip /mcp
//
// 代理本身不做客户端认证：它只绑定 127.0.0.1，信任本机用户边界。
type LocalProxy struct {
	Endpoint string
	Token    string
	Client   *http.Client
}

// NewLocalProxy 校验配置并构造代理。
func NewLocalProxy(cfg Config) (*LocalProxy, error) {
	base, err := NormalizeBaseURL(cfg.URL)
	if err != nil {
		return nil, err
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return nil, errors.New("mcpbridge: token is empty (run: qclip mcp login)")
	}
	return &LocalProxy{
		Endpoint: base + "/mcp",
		Token:    token,
		Client:   &http.Client{Timeout: 120 * time.Second},
	}, nil
}

func (p *LocalProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "mcp: POST only", http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxMessage))
	if err != nil {
		http.Error(w, "qclip bridge: request too large", http.StatusRequestEntityTooLarge)
		return
	}

	req, err := http.NewRequest(http.MethodPost, p.Endpoint, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "qclip bridge: cannot build upstream request", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Authorization", "Bearer "+p.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	resp, err := p.Client.Do(req)
	if err != nil {
		http.Error(w, "qclip bridge: cannot reach QClip: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	// 透传状态码与正文：401/403 要让客户端看到服务端的真实错误，
	// 不要在这里改写成 200，否则 Agent 会以为调用成功。
	if ct := resp.Header.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, io.LimitReader(resp.Body, maxMessage))
}

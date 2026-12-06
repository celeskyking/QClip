// Package mcpbridge 把 MCP stdio 客户端接到远端 QClip 的 Streamable HTTP 端点。
//
// 这是"Agent 只连本地"的实现核心：
//
//	Agent ──stdio(JSON-RPC, 换行分隔)──▶ qclip mcp serve ──HTTPS+Bearer──▶ QClip /mcp
//
// Agent 配置里只有 command/args，没有任何 token；token 存在本机
// localconfig（0600），由 `qclip mcp login` 写入一次。
package mcpbridge

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	// maxMessage 与 server 的 MCP body 上限一致（4MB），留一倍余量。
	maxMessage = 8 << 20
	// maxErrorBody 控制错误消息里回显服务端正文的长度。
	maxErrorBody = 240
)

// Config 是桥连接 QClip 所需的最小配置。
type Config struct {
	URL   string
	Token string
}

// NormalizeBaseURL 校验并规范化 QClip 地址：去掉末尾斜杠和误粘贴的 /mcp。
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("mcpbridge: empty URL")
	}
	for _, r := range raw {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("mcpbridge: URL must not contain control characters")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("mcpbridge: invalid URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("mcpbridge: URL must start with http:// or https://")
	}
	if u.Host == "" {
		return "", errors.New("mcpbridge: URL is missing a host")
	}
	if u.User != nil {
		return "", errors.New("mcpbridge: URL must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("mcpbridge: URL must not contain a query or fragment")
	}
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/mcp")
	return strings.TrimRight(u.String(), "/"), nil
}

// Serve 从 in 逐行读取 JSON-RPC，转发到 QClip，并把响应逐行写回 out。
func Serve(in io.Reader, out io.Writer, cfg Config) error {
	client := &http.Client{Timeout: 120 * time.Second}
	return ServeWithClient(in, out, cfg, client)
}

// ServeWithClient 允许测试注入 HTTP client。
func ServeWithClient(in io.Reader, out io.Writer, cfg Config, client *http.Client) error {
	base, err := NormalizeBaseURL(cfg.URL)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		return errors.New("mcpbridge: token is empty (run: qclip mcp login)")
	}
	if client == nil {
		client = &http.Client{Timeout: 120 * time.Second}
	}
	endpoint := base + "/mcp"

	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64<<10), maxMessage)

	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		// Scanner 复用底层数组；请求会同步完成，但先拷贝一份更稳妥。
		msg := append([]byte(nil), line...)
		id, hasID := requestID(msg)

		body, status, err := post(client, endpoint, token, msg)
		if err != nil {
			if hasID {
				if werr := writeError(out, id, -32000, "qclip bridge: "+err.Error()); werr != nil {
					return werr
				}
			}
			continue
		}
		if status < 200 || status >= 300 {
			if hasID {
				if werr := writeError(out, id, -32000, httpErrorMessage(status, body)); werr != nil {
					return werr
				}
			}
			continue
		}
		if len(body) == 0 {
			if hasID {
				if werr := writeError(out, id, -32000, "qclip bridge: empty response from server"); werr != nil {
					return werr
				}
			}
			continue
		}
		compact, cerr := compactJSON(body)
		if cerr != nil {
			if hasID {
				if werr := writeError(out, id, -32700, "qclip bridge: server returned invalid JSON"); werr != nil {
					return werr
				}
			}
			continue
		}
		if _, err := out.Write(append(compact, '\n')); err != nil {
			return fmt.Errorf("mcpbridge: write stdout: %w", err)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("mcpbridge: read stdin: %w", err)
	}
	return nil
}

func post(client *http.Client, endpoint, token string, msg []byte) ([]byte, int, error) {
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(msg))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMessage))
	if err != nil {
		return nil, 0, err
	}
	return body, resp.StatusCode, nil
}

func requestID(msg []byte) (json.RawMessage, bool) {
	var head struct {
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(msg, &head); err != nil {
		return nil, false
	}
	return head.ID, len(head.ID) > 0
}

func compactJSON(body []byte) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, body); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeError(out io.Writer, id json.RawMessage, code int, message string) error {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	resp := struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{JSONRPC: "2.0", ID: id}
	resp.Error.Code = code
	resp.Error.Message = message
	b, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	if _, err := out.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("mcpbridge: write stdout: %w", err)
	}
	return nil
}

func httpErrorMessage(status int, body []byte) string {
	msg := ""
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) == nil && e.Error != "" {
		msg = e.Error
	} else {
		msg = strings.TrimSpace(string(body))
	}
	msg = strings.ReplaceAll(msg, "\n", " ")
	if len(msg) > maxErrorBody {
		msg = msg[:maxErrorBody] + "…"
	}
	out := fmt.Sprintf("qclip bridge: HTTP %d", status)
	if msg != "" {
		out += ": " + msg
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		out += " (token invalid or revoked; run: qclip mcp login)"
	}
	return out
}

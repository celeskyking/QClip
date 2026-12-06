package httpapi

import (
	"encoding/json"
	"net/http"
	"runtime"
	"strings"

	"github.com/sky/cloud-clipdaboard/internal/agent"
)

// registerAgentRoutes 挂载「接入 Agent」页需要的接口。
//
// 一条只读的 GET 列出支持的客户端与检测结果；POST 才签发 token 并生成配置。
// token 只在 POST 的响应里出现一次，页面关掉就没了。
func (s *Server) registerAgentRoutes(mux *http.ServeMux) {
	mux.Handle("GET /v1/agent-targets", s.requireAuth(s.handleAgentTargets))
	mux.Handle("POST /v1/agent-targets/{id}/connect", s.requireAuth(s.handleAgentConnect))
	// 本地桥：一次登录，之后所有 Agent 共用；Agent 配置里没有 token。
	mux.Handle("POST /v1/agent-targets/bridge/login", s.requireAuth(s.handleAgentBridgeLogin))
	mux.Handle("GET /v1/agent-targets/{id}/bridge", s.requireAuth(s.handleAgentBridgeConfig))
	mux.Handle("GET /v1/agent-targets/{id}/app", s.requireAuth(s.handleAgentAppConfig))
}

func (s *Server) handleAgentTargets(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	osName := normalizeAgentOS(r.URL.Query().Get("os"))

	devices, err := s.store.ListDevices(r.Context(), p.TenantID)
	if err != nil {
		s.logError("list devices for agents", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list agents")
		return
	}
	// 一个客户端可能接过多次（旧 token 没撤销），列表里取最新的一条。
	connected := map[string]string{}
	connectedID := map[string]string{}
	for _, d := range devices {
		if d.RevokedAt != nil || !strings.HasPrefix(d.Platform, "mcp:") {
			continue
		}
		id := strings.TrimPrefix(d.Platform, "mcp:")
		if _, seen := connected[id]; !seen {
			connected[id] = d.Name
			connectedID[id] = d.ID
		}
	}

	targets := agent.Catalog()
	for i := range targets {
		targets[i].Detected = agent.Detected(targets[i].ID)
		if name, ok := connected[targets[i].ID]; ok {
			targets[i].Connected = true
			targets[i].DeviceName = name
			targets[i].DeviceID = connectedID[targets[i].ID]
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, http.StatusOK, map[string]any{
		"os":         osName,
		"server_os":  runtime.GOOS,
		"public_url": s.publicURL,
		"targets":    targets,
	})
}

func (s *Server) handleAgentConnect(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	id := r.PathValue("id")
	target, ok := agent.Lookup(id)
	if !ok {
		s.writeError(w, http.StatusNotFound, "unknown agent")
		return
	}

	var req struct {
		Name    string `json:"name"`
		OS      string `json:"os"`
		BaseURL string `json:"base_url"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req, 64<<10); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	base := s.publicURL
	if strings.TrimSpace(req.BaseURL) != "" {
		parsed, err := agent.ValidateBaseURL(req.BaseURL)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid base_url: "+err.Error())
			return
		}
		base = parsed
	}
	if _, err := agent.ValidateBaseURL(base); err != nil {
		s.logError("invalid public url", err)
		s.writeError(w, http.StatusInternalServerError, "server public URL is not configured")
		return
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = target.Name
	}
	if len(name) > 60 {
		name = name[:60]
	}

	// Agent 只读：MCP 工具本身全是只读的，token 层面也收紧，
	// 这样即使 token 泄漏也不能删库或再签发 token。
	device, token, err := s.store.CreateDeviceNamedScoped(
		r.Context(), p.TenantID, name, "mcp:"+id, []string{"read:self"})
	if err != nil {
		s.logError("create agent token", err)
		s.writeError(w, http.StatusInternalServerError, "cannot create token")
		return
	}

	conn, ok := agent.Build(id, base, token, normalizeAgentOS(req.OS))
	if !ok {
		s.writeError(w, http.StatusNotFound, "unknown agent")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "agent_connect", id)

	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, http.StatusCreated, map[string]any{
		"connection": conn,
		"device":     device,
		"token":      token,
	})
}

func normalizeAgentOS(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "darwin", "mac", "macos", "macosx":
		return "darwin"
	case "windows", "win", "win32":
		return "windows"
	case "linux":
		return "linux"
	}
	return runtime.GOOS
}

// handleAgentAppConfig 返回 QClip.app 内置本地 MCP 的配置；读本机缓存，不签发 token。
func (s *Server) handleAgentAppConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	conn, ok := agent.BuildLocal(id, agent.LocalBridgePort, normalizeAgentOS(r.URL.Query().Get("os")))
	if !ok {
		s.writeError(w, http.StatusNotFound, "unknown agent")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"connection": conn})
}

// handleAgentBridgeLogin 给 CLI 桥签发唯一的一枚只读 token，并生成登录命令。
// 页面只显示一次；之后所有 Agent 通过 qclip mcp serve 复用它。
func (s *Server) handleAgentBridgeLogin(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	var req struct {
		BaseURL string `json:"base_url"`
		OS      string `json:"os"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSON(w, r, &req, 64<<10); err != nil {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	base := s.publicURL
	if strings.TrimSpace(req.BaseURL) != "" {
		parsed, err := agent.ValidateBaseURL(req.BaseURL)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid base_url: "+err.Error())
			return
		}
		base = parsed
	}
	if _, err := agent.ValidateBaseURL(base); err != nil {
		s.logError("invalid public url", err)
		s.writeError(w, http.StatusInternalServerError, "server public URL is not configured")
		return
	}

	device, token, err := s.store.CreateDeviceNamedScoped(
		r.Context(), p.TenantID, "本地桥 · web", "mcp:bridge", []string{"read:self"})
	if err != nil {
		s.logError("create bridge token", err)
		s.writeError(w, http.StatusInternalServerError, "cannot create token")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "agent_bridge_login", device.ID)

	config := "{\n  \"url\": " + jsonString(base) + ",\n  \"token\": " + jsonString(token) + "\n}\n"
	command := "qclip mcp login --url " + shellQuote(base) + " --token " + shellQuote(token)

	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, http.StatusCreated, map[string]any{
		"url":     base,
		"token":   token,
		"command": command,
		"config":  config,
		"paths":   agent.ConfigPaths(),
		"device":  device,
		"os":      normalizeAgentOS(req.OS),
	})
}

// handleAgentBridgeConfig 生成某个客户端的 stdio 配置；不签发任何 token。
func (s *Server) handleAgentBridgeConfig(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	conn, ok := agent.BuildBridge(id, s.publicURL, normalizeAgentOS(r.URL.Query().Get("os")))
	if !ok {
		s.writeError(w, http.StatusNotFound, "unknown agent")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"connection": conn})
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

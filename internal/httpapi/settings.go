package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/sky/cloud-clipdaboard/internal/auth"
)

// 设置与成员管理。
//
// 成员创建只开放给 owner（最早创建的那个账号）：公网部署时
// "任何登录用户都能开新账号"就等于没有准入控制。

func (s *Server) registerSettingsRoutes(mux *http.ServeMux) {
	mux.Handle("GET /v1/settings", s.requireAuth(s.handleGetSettings))
	mux.Handle("PUT /v1/settings", s.requireAuth(s.handlePutSettings))
	mux.Handle("GET /v1/tenants", s.requireAuth(s.handleListTenants))
	mux.Handle("POST /v1/tenants", s.requireAuth(s.handleCreateTenant))
	mux.Handle("GET /v1/search", s.requireAuth(s.handleSearch))
	mux.Handle("GET /v1/share-targets", s.requireAuth(s.handleShareTargets))
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	ttl, owner, err := s.store.TenantSettings(r.Context(), p.TenantID)
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "cannot load settings")
		return
	}
	handle, _ := s.store.TenantHandle(r.Context(), p.TenantID)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"handle":        handle,
		"ttl_hours":     ttl,
		"is_owner":      owner,
		"max_upload_mb": s.maxUpload / (1024 * 1024),
		"version":       s.version,
	})
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	var req struct {
		TTLHours *int `json:"ttl_hours"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.TTLHours == nil {
		s.writeError(w, http.StatusBadRequest, "没有要改的设置")
		return
	}
	hours := *req.TTLHours
	if hours < 1 || hours > 24*90 {
		s.writeError(w, http.StatusBadRequest, "保留时长需在 1 小时到 90 天之间")
		return
	}
	if err := s.store.SetTTL(r.Context(), p.TenantID, hours); err != nil {
		s.logError("set ttl", err)
		s.writeError(w, http.StatusInternalServerError, "cannot save settings")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "settings_ttl", itoa(hours))
	s.writeJSON(w, http.StatusOK, map[string]any{"ttl_hours": hours})
}

func (s *Server) handleListTenants(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	_, owner, err := s.store.TenantSettings(r.Context(), p.TenantID)
	if err != nil || !owner {
		s.writeError(w, http.StatusForbidden, "只有 owner 能查看成员")
		return
	}
	members, err := s.store.ListTenants(r.Context())
	if err != nil {
		s.logError("list tenants", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list members")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"members": members})
}

func (s *Server) handleCreateTenant(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	_, owner, err := s.store.TenantSettings(r.Context(), p.TenantID)
	if err != nil || !owner {
		s.writeError(w, http.StatusForbidden, "只有 owner 能创建成员")
		return
	}

	var req struct {
		Handle   string `json:"handle"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	handle := strings.TrimSpace(req.Handle)
	if handle == "" {
		s.writeError(w, http.StatusBadRequest, "账号不能为空")
		return
	}
	// 只允许字母数字下划线连字符：handle 会出现在共享和 audit 里。
	for _, c := range handle {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			s.writeError(w, http.StatusBadRequest, "账号只能包含字母、数字、下划线、连字符")
			return
		}
	}
	if _, _, err := s.store.PasswordByHandle(r.Context(), handle); err == nil {
		s.writeError(w, http.StatusConflict, "这个账号已存在")
		return
	}

	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	member, err := s.store.CreateMember(r.Context(), handle, hash)
	if err != nil {
		s.logError("create member", err)
		s.writeError(w, http.StatusInternalServerError, "cannot create member")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "member_create", handle)
	s.writeJSON(w, http.StatusCreated, map[string]any{"member": member})
}

// handleSearch 是混合检索：关键词精确命中 + 向量相似度。
// 返回 score 与 match，让前端能展示"为什么这条被搜出来"。
func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		s.writeJSON(w, http.StatusOK, map[string]any{"hits": []any{}, "query": ""})
		return
	}
	limit := 12
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 50 {
			limit = n
		}
	}
	mode := r.URL.Query().Get("mode") // hybrid（默认）| keyword
	if mode == "" {
		mode = "hybrid"
	}

	hits, err := s.store.Search(r.Context(), p.TenantID, q, limit)
	if err != nil {
		s.logError("search", err)
		s.writeError(w, http.StatusInternalServerError, "cannot search")
		return
	}
	if mode == "keyword" {
		filtered := hits[:0]
		for _, h := range hits {
			if h.Match == "keyword" || h.Match == "both" {
				filtered = append(filtered, h)
			}
		}
		hits = filtered
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "search", q)
	s.writeJSON(w, http.StatusOK, map[string]any{"hits": hits, "query": q, "mode": mode})
}

// handleShareTargets 给共享弹层用：可以发给哪些人。
func (s *Server) handleShareTargets(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	handles, err := s.store.ShareTargets(r.Context(), p.TenantID)
	if err != nil {
		s.logError("share targets", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list targets")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"handles": handles})
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

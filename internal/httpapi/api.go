// Package httpapi 是 ctxd 的 HTTP 门面。
//
// 这里只做三件事：认证、参数校验、把请求翻译成 store 调用。
// 业务规则（TTL、加密、租户过滤）都在 store 里，避免同一套规则散落两处。
package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/blob"
	"github.com/sky/cloud-clipdaboard/internal/envelope"
	"github.com/sky/cloud-clipdaboard/internal/id"
	"github.com/sky/cloud-clipdaboard/internal/mcp"
	"github.com/sky/cloud-clipdaboard/internal/model"
	"github.com/sky/cloud-clipdaboard/internal/sign"
	"github.com/sky/cloud-clipdaboard/internal/store"
	"github.com/sky/cloud-clipdaboard/internal/web"
)

// Options 是组装一个 API 服务端所需的全部依赖。
type Options struct {
	Store     *store.Store
	Blobs     *blob.Switcher
	Signer    *sign.Signer
	PublicURL string
	MaxInline int64
	MaxUpload int64
	TTL       time.Duration
	Logger    *slog.Logger
	Version   string
}

// Server 实现 http.Handler。
type Server struct {
	store        *store.Store
	blobs        *blob.Switcher
	signer       *sign.Signer
	publicURL    string
	maxInline    int64
	maxUpload    int64
	ttl          time.Duration
	version      string
	log          *slog.Logger
	loginLimiter *loginLimiter
	mcp          *mcp.Server
}

// New 组装路由。
func New(o Options) *Server {
	s := &Server{
		store:        o.Store,
		blobs:        o.Blobs,
		signer:       o.Signer,
		publicURL:    strings.TrimRight(o.PublicURL, "/"),
		maxInline:    o.MaxInline,
		maxUpload:    o.MaxUpload,
		ttl:          o.TTL,
		version:      o.Version,
		log:          o.Logger,
		loginLimiter: newLoginLimiter(),
	}
	s.mcp = &mcp.Server{
		Backend: storeBackend{o.Store},
		Version: o.Version,
		ContentURL: func(tenantID, itemID string) string {
			return s.signer.URL(s.publicURL, contentPath(itemID), 5*time.Minute)
		},
	}
	return s
}

// Handler 返回带日志与安全头的完整 handler。
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /", s.handleWebApp)
	mux.HandleFunc("GET /logo.svg", s.handleWebAsset(web.Logo, "image/svg+xml"))
	mux.HandleFunc("GET /logo-minimal.svg", s.handleWebAsset(web.LogoMinimal, "image/svg+xml"))
	mux.HandleFunc("GET /theme.js", s.handleWebAsset(web.ThemeBoot, "application/javascript; charset=utf-8"))
	mux.HandleFunc("GET /app.css", s.handleWebAsset(web.CSS, "text/css; charset=utf-8"))
	mux.HandleFunc("GET /app.js", s.handleWebAsset(web.JS, "application/javascript; charset=utf-8"))

	mux.Handle("GET /v1/me", s.requireAuth(s.handleMe))
	mux.Handle("POST /v1/items", s.requireAuth(s.handleCreateItem))
	mux.Handle("GET /v1/items", s.requireAuth(s.handleListItems))
	mux.Handle("GET /v1/items/{id}", s.requireAuth(s.handleGetItem))
	mux.Handle("POST /v1/items/{id}/promote", s.requireAuth(s.handlePromote))
	mux.Handle("DELETE /v1/items/{id}", s.requireAuth(s.handleDelete))
	mux.Handle("POST /v1/items/{id}/restore", s.requireAuth(s.handleRestore))
	// 本机 MCP 读到/标记条目后上报：只更新 last_seen/seen_count 和审计，
	// 不做内容写操作，所以 read:self 令牌也可以调用。
	mux.Handle("POST /v1/items/seen", s.requireAuth(s.handleItemsSeen))
	mux.Handle("POST /v1/blobs", s.requireAuth(s.handleUploadBlob))

	// 内容下载同时接受 bearer 与短时签名：CLI 用前者，agent 的
	// materialize 拿到的是后者，避免把长期令牌塞进 URL。
	mux.HandleFunc("GET /v1/items/{id}/content", s.handleContent)

	// 必须带方法：不带方法的 "/mcp" 会和 "GET /" 构成"路径更具体但方法更宽"的
	// 歧义模式，net/http 的 ServeMux 会直接 panic。
	mux.Handle("POST /mcp", s.requireAuth(s.mcp.ServeHTTP))

	s.registerSharingRoutes(mux)
	s.registerAdminRoutes(mux)
	s.registerAuthRoutes(mux)
	s.registerSettingsRoutes(mux)
	s.registerInviteRoutes(mux)
	s.registerStorageRoutes(mux)
	s.registerSetupRoutes(mux)
	s.registerAgentRoutes(mux)
	s.registerDeviceRoutes(mux)

	return s.withCommon(s.withLogging(mux))
}

// ---- 中间件 ----

type ctxPrincipal struct{}

func (s *Server) requireAuth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		res, err := s.authenticateRequest(r)
		if err != nil {
			s.writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}

		// cookie 认证的写操作需要额外带一个自定义头：
		// 跨站脚本无法在不触发 CORS 预检的情况下添加它。
		if res.viaCookie {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if r.Header.Get(csrfHeader) != "1" {
					s.writeError(w, http.StatusForbidden, "missing CSRF header")
					return
				}
			}
		}

		// 只读令牌（MCP / agent 专用）只能读。除 GET/HEAD/OPTIONS 外一律要求
		// write:self；/mcp 是 POST 但只暴露只读工具，单独放行。
		if !readOnlyRequest(r) && !res.principal.CanWrite() {
			s.writeError(w, http.StatusForbidden, "read-only token: write scope required")
			return
		}

		via := "token"
		if res.viaCookie {
			via = "session"
		}
		ctx := context.WithValue(r.Context(), ctxPrincipal{}, res.principal)
		ctx = context.WithValue(ctx, authViaKey{}, via)
		next.ServeHTTP(w, r.WithContext(mcp.WithPrincipal(ctx, res.principal)))
	})
}

// handleItemsSeen 记录 agent 在本地读到 / 标记了哪些条目。
// action=read 表示读到了正文；action=mark_seen 表示显式标记已读。
func (s *Server) handleItemsSeen(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	var req struct {
		IDs    []string `json:"ids"`
		Action string   `json:"action"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(req.IDs) == 0 {
		s.writeError(w, http.StatusBadRequest, "ids is required")
		return
	}
	if len(req.IDs) > 50 {
		req.IDs = req.IDs[:50]
	}
	if err := s.store.TouchSeen(r.Context(), p.TenantID, req.IDs); err != nil {
		s.logError("touch seen", err)
		s.writeError(w, http.StatusInternalServerError, "cannot record seen")
		return
	}
	action := "mcp_read"
	if req.Action == "mark_seen" {
		action = "mcp_mark_seen"
	}
	s.store.Audit(r.Context(), p.TenantID, "agent", p.DeviceID, action,
		truncate(strings.Join(req.IDs, ","), 500))
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(req.IDs)})
}

func principalOf(r *http.Request) model.Principal {
	p, _ := r.Context().Value(ctxPrincipal{}).(model.Principal)
	return p
}

// readOnlyRequest 判断一个需要认证的请求是否只读。
// /mcp 虽然是 POST，但暴露的工具全是只读的，不能让 agent 令牌在这里被拒。
func readOnlyRequest(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	switch r.URL.Path {
	case "/mcp", "/v1/auth/logout", "/v1/items/seen":
		return true
	}
	return false
}

func (s *Server) withCommon(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		// 页面只有同源脚本与样式，没有任何内联代码，所以可以收紧 CSP。
		h.Set("Content-Security-Policy",
			"default-src 'none'; script-src 'self'; style-src 'self'; "+
				"img-src 'self' data:; media-src 'self'; connect-src 'self'; base-uri 'none'; "+
				"form-action 'none'; frame-ancestors 'none'")
		h.Set("X-Frame-Options", "DENY")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if s.log != nil {
			s.log.Info("http",
				"method", r.Method,
				"path", r.URL.Path, // 只记路径，不记 query：query 里可能带签名
				"status", sw.status,
				"dur_ms", time.Since(start).Milliseconds(),
			)
		}
	})
}

// ---- handlers ----

// handleWebApp 只服务根路径；其他未知路径仍然 404，
// 免得把 /v1/xxx 打错的情况变成一个 200 的 HTML。
func (s *Server) handleWebApp(w http.ResponseWriter, r *http.Request) {
	// 邀请链接直接指向 /invite/<token>，同样交给前端渲染接受页。
	if r.URL.Path != "/" &&
		!strings.HasPrefix(r.URL.Path, "/invite/") &&
		r.URL.Path != "/device" && r.URL.Path != "/device/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(web.Index)
}

// handleWebAsset 服务静态资源。允许短时缓存，但仍是同源。
func (s *Server) handleWebAsset(body []byte, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		// 开发期资源改动频繁：允许缓存，但每次必须回源校验。
		// 之前用 max-age=300，浏览器会把一次 404/空响应缓存住，表现为"页面裸奔"。
		w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		s.writeError(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	handle, _ := s.store.TenantHandle(r.Context(), p.TenantID)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"tenant_id": p.TenantID,
		"handle":    handle,
		"device_id": p.DeviceID,
		"scopes":    p.Scopes,
	})
}

type createItemRequest struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Title       string `json:"title"`
	Mime        string `json:"mime"`
	SourceApp   string `json:"source_app"`
	SourceURL   string `json:"source_url"`
	Sensitivity string `json:"sensitivity"`
	CEK         string `json:"cek"`
	Sha256      string `json:"sha256"`
	Bytes       int64  `json:"bytes"`
	ContentCT   string `json:"content_ct"`
	BlobKey     string `json:"blob_key"`
	// Text / ContentB64 是"明文上传"通道，给没法做客户端加密的调用方用
	// （iOS 快捷指令、curl、浏览器书签）。
	// 传输仍由 TLS 保护，服务端收到后立刻用自己的随机 CEK 加密再落库，
	// 静态加密的保证不变，只是解密窗口从客户端挪到了服务端。
	Text       string `json:"text"`
	ContentB64 string `json:"content_b64"`
}

func (s *Server) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)

	var req createItemRequest
	if err := decodeJSON(w, r, &req, 2<<20); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	itemID := req.ID
	if itemID == "" {
		itemID = id.New()
	} else if !id.Valid(itemID) {
		s.writeError(w, http.StatusBadRequest, "id must be a uuid")
		return
	}

	kind := model.Kind(req.Kind)
	if kind == "" {
		kind = model.KindText
	}
	if !model.ValidKind(kind) {
		s.writeError(w, http.StatusBadRequest, "unknown kind")
		return
	}

	// 内容只能有一个来源。允许四选一，是为了让不同客户端都能用同一张表：
	//   content_ct  — 客户端已加密（CLI）
	//   blob_key    — 大文件先传到 /v1/blobs（CLI）
	//   text        — 明文文本（iOS 快捷指令 / curl）
	//   content_b64 — 明文二进制（浏览器扩展等）
	sources := 0
	for _, v := range []string{req.ContentCT, req.BlobKey, req.Text, req.ContentB64} {
		if v != "" {
			sources++
		}
	}
	if sources != 1 {
		s.writeError(w, http.StatusBadRequest, "provide exactly one of content_ct, blob_key, text, content_b64")
		return
	}

	// 保留时长按租户设置走；没有设置就退回全局默认。
	ttl := s.ttl
	if hours, _, err := s.store.TenantSettings(r.Context(), p.TenantID); err == nil && hours > 0 {
		ttl = time.Duration(hours) * time.Hour
	}

	in := store.CreateItemInput{
		ID:          itemID,
		Kind:        string(kind),
		Title:       truncate(strings.TrimSpace(req.Title), 500),
		Mime:        defaultString(req.Mime, "text/plain"),
		SourceApp:   truncate(req.SourceApp, 100),
		SourceURL:   truncate(req.SourceURL, 2000),
		Sensitivity: req.Sensitivity,
		TTL:         ttl,
	}

	switch {
	case req.Text != "" || req.ContentB64 != "":
		// 明文通道：服务端现场生成 CEK 并加密，明文只在这次请求的内存里存在。
		plain := []byte(req.Text)
		if req.ContentB64 != "" {
			b, err := base64.StdEncoding.DecodeString(req.ContentB64)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, "content_b64 is not valid base64")
				return
			}
			plain = b
		}
		if int64(len(plain)) > s.maxInline {
			s.writeError(w, http.StatusBadRequest, "inline content too large; use /v1/blobs")
			return
		}
		cek, err := envelope.NewKey()
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, "cannot generate key")
			return
		}
		ct, err := envelope.Seal(cek, plain, []byte(itemID))
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, "cannot encrypt content")
			return
		}
		in.CEK = cek
		in.ContentCT = ct
		in.Bytes = int64(len(ct))
		in.Sha256 = envelope.SHA256Hex(ct)

	case req.ContentCT != "":
		cek, err := base64.StdEncoding.DecodeString(req.CEK)
		if err != nil || len(cek) != 32 {
			s.writeError(w, http.StatusBadRequest, "cek must be base64 of 32 bytes")
			return
		}
		ct, err := base64.StdEncoding.DecodeString(req.ContentCT)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "content_ct is not valid base64")
			return
		}
		if int64(len(ct)) > s.maxInline {
			s.writeError(w, http.StatusBadRequest, "inline content too large; use /v1/blobs")
			return
		}
		sum := envelope.SHA256Hex(ct)
		if req.Sha256 != "" && !strings.EqualFold(req.Sha256, sum) {
			s.writeError(w, http.StatusBadRequest, "sha256 does not match content_ct")
			return
		}
		in.CEK = cek
		in.ContentCT = ct
		in.Bytes = int64(len(ct))
		in.Sha256 = sum

	case req.BlobKey != "":
		cek, err := base64.StdEncoding.DecodeString(req.CEK)
		if err != nil || len(cek) != 32 {
			s.writeError(w, http.StatusBadRequest, "cek must be base64 of 32 bytes")
			return
		}
		size, sum, err := s.store.BlobInfo(r.Context(), p.TenantID, req.BlobKey)
		if err != nil {
			// 客户端直传的场景：服务端没登记过这个对象，用 HEAD 确认它真的存在。
			n, headErr := s.blobs.Head(r.Context(), req.BlobKey)
			if headErr != nil {
				s.writeError(w, http.StatusBadRequest, "unknown blob_key")
				return
			}
			if req.Bytes != 0 && req.Bytes != n {
				s.writeError(w, http.StatusBadRequest, "对象大小与声明不一致")
				return
			}
			if req.Sha256 == "" {
				s.writeError(w, http.StatusBadRequest, "直传对象必须提供 sha256")
				return
			}
			if err := s.store.RecordBlob(r.Context(), p.TenantID, req.BlobKey, n, req.Sha256); err != nil {
				s.logError("record presigned blob", err)
				s.writeError(w, http.StatusInternalServerError, "cannot record blob")
				return
			}
			size, sum = n, req.Sha256
		}
		if req.Sha256 != "" && !strings.EqualFold(req.Sha256, sum) {
			s.writeError(w, http.StatusBadRequest, "sha256 does not match blob")
			return
		}
		in.CEK = cek
		in.BlobKey = req.BlobKey
		in.Bytes = size
		in.Sha256 = sum
	}

	item, err := s.store.CreateItem(r.Context(), p.TenantID, in)
	if errors.Is(err, store.ErrConflict) {
		s.writeError(w, http.StatusConflict, "item already exists")
		return
	}
	if err != nil {
		s.logError("create item", err)
		s.writeError(w, http.StatusInternalServerError, "cannot create item")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "agent", p.DeviceID, "create", item.ID)
	// 异步算向量与摘要：远端 embedding 抖动不该拖慢入库。
	s.store.EnqueueIndex(p.TenantID, item.ID)
	s.writeJSON(w, http.StatusCreated, map[string]any{"item": item})
}

func (s *Server) handleListItems(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	q := r.URL.Query()

	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))

	// ?q= 走关键词检索（title / source_url），其余参数走列表。
	// 分成两条路径而不是揉进 ListOptions：检索的排序与过滤规则不同，
	// 混在一起以后加向量检索会很难改。
	if keyword := strings.TrimSpace(q.Get("q")); keyword != "" {
		hits, err := s.store.Search(r.Context(), p.TenantID, keyword, limit)
		if err != nil {
			s.logError("search items", err)
			s.writeError(w, http.StatusInternalServerError, "cannot search items")
			return
		}
		s.store.Audit(r.Context(), p.TenantID, "agent", p.DeviceID, "search", keyword)
		// 同时返回 items 与 hits：老前端（列表接口）只认 items，
		// 新接口 /v1/search 用 hits 拿分数与片段。避免一次改动把现有页面打断。
		items := make([]model.Item, 0, len(hits))
		for _, h := range hits {
			items = append(items, h.Item)
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"items": items, "hits": hits, "next_offset": 0})
		return
	}

	opts := store.ListOptions{
		Limit:  limit,
		Offset: offset,
		Kind:   q.Get("kind"),
	}
	if since := q.Get("since"); since != "" {
		t, err := time.Parse(time.RFC3339, since)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "since must be RFC3339")
			return
		}
		opts.Since = &t
	}

	items, err := s.store.ListItems(r.Context(), p.TenantID, opts)
	if err != nil {
		s.logError("list items", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list items")
		return
	}

	next := 0
	if len(items) == opts.Limit {
		next = opts.Offset + len(items)
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_offset": next})
}

func (s *Server) handleGetItem(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	itemID := r.PathValue("id")

	// ItemFor 同时处理"自己的"和"别人共享给我的"，并告诉调用方是哪种。
	item, shared, err := s.store.ItemFor(r.Context(), p.TenantID, itemID)
	if err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "agent", p.DeviceID, "read", itemID)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"item":        item,
		"shared":      shared,
		"content_url": s.signer.URL(s.publicURL, contentPath(item.ID), 5*time.Minute),
	})
}

// handleContent 同时服务两种调用方：
//   - CLI / 人：带 bearer token；
//   - agent 的 materialize：带短时签名。
func (s *Server) handleContent(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("id")

	var (
		p      model.Principal
		signed bool
	)
	cookie, _ := r.Cookie(sessionCookieName)
	if r.Header.Get("Authorization") != "" || (cookie != nil && cookie.Value != "") {
		res, err := s.authenticateRequest(r)
		if err != nil {
			s.writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		p = res.principal
	} else {
		if err := s.signer.Verify(contentPath(itemID), r.URL.Query()); err != nil {
			s.writeError(w, http.StatusUnauthorized, "invalid or expired link")
			return
		}
		signed = true
		// 签名只覆盖 item id，所以这里必须用 id 反查租户。
		// 这是全仓唯一一处跨租户查询，且只在签名校验通过后执行。
		tenantID, err := s.store.TenantForItem(r.Context(), itemID)
		if err != nil {
			s.writeError(w, http.StatusNotFound, "not found")
			return
		}
		p = model.Principal{TenantID: tenantID, Scopes: []string{"read:self"}}
	}

	item, _, err := s.store.ItemFor(r.Context(), p.TenantID, itemID)
	if err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}

	plain, err := s.store.ContentFor(r.Context(), p.TenantID, itemID)
	if err != nil {
		s.logError("decrypt content", err)
		s.writeError(w, http.StatusInternalServerError, "cannot decrypt content")
		return
	}

	w.Header().Set("Content-Type", item.Mime)
	// 视频/音频靠 <video>/<audio> 的元素请求读内容；给附件头会让 Safari
	// 直接拒绝播放，所以媒体类型保持 inline，其他文件仍然强制下载。
	if item.Kind == string(model.KindFile) && !inlineMediaMime(item.Mime) {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeName(item)))
	}
	// 用 ServeContent 处理 Range：播放器拖进度条会发 206 请求，
	// 只写整块 body 时 Safari 干脆不播。
	http.ServeContent(w, r, safeName(item), item.CapturedAt, bytes.NewReader(plain))
	if !signed {
		s.store.Audit(r.Context(), p.TenantID, "agent", p.DeviceID, "read_content", itemID)
	}
}

func (s *Server) handlePromote(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	itemID := r.PathValue("id")
	if err := s.store.Promote(r.Context(), p.TenantID, itemID); err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "promote", itemID)
	s.store.EnqueueIndex(p.TenantID, itemID)
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	itemID := r.PathValue("id")
	if err := s.store.SoftDelete(r.Context(), p.TenantID, itemID); err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "delete", itemID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	itemID := r.PathValue("id")
	if err := s.store.Restore(r.Context(), p.TenantID, itemID); err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "restore", itemID)
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUploadBlob(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)

	limited := http.MaxBytesReader(w, r.Body, s.maxUpload)
	key, size, sum, err := s.blobs.Put(r.Context(), p.TenantID, limited, s.maxUpload)
	if errors.Is(err, blob.ErrTooLarge) {
		s.writeError(w, http.StatusRequestEntityTooLarge, "payload too large")
		return
	}
	if err != nil {
		s.logError("upload blob", err)
		s.writeError(w, http.StatusInternalServerError, "cannot store blob")
		return
	}
	if err := s.store.RecordBlob(r.Context(), p.TenantID, key, size, sum); err != nil {
		s.logError("record blob", err)
		s.writeError(w, http.StatusInternalServerError, "cannot record blob")
		return
	}
	s.writeJSON(w, http.StatusCreated, map[string]any{
		"blob_key": key,
		"bytes":    size,
		"sha256":   sum,
	})
}

// ---- 工具 ----

func contentPath(itemID string) string {
	return "/v1/items/" + url.PathEscape(itemID) + "/content"
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, max int64) error {
	r.Body = http.MaxBytesReader(w, r.Body, max)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON body: %w", err)
	}
	return nil
}

func (s *Server) writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) writeError(w http.ResponseWriter, code int, msg string) {
	s.writeJSON(w, code, map[string]any{"error": msg})
}

func (s *Server) logError(msg string, err error) {
	if s.log != nil {
		s.log.Error(msg, "err", err)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func defaultString(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func safeName(it model.Item) string {
	name := it.Title
	if name == "" {
		name = it.ID
	}
	name = strings.NewReplacer(`"`, "", "\n", " ", "\r", " ").Replace(name)
	return truncate(name, 120)
}

// inlineMediaMime 判断附件是否应该內联播放。
// 只看 audio/ 与 video/ 两种前缀；其余类型仍按下载处理。
func inlineMediaMime(mime string) bool {
	m := strings.ToLower(strings.TrimSpace(strings.SplitN(mime, ";", 2)[0]))
	return strings.HasPrefix(m, "audio/") || strings.HasPrefix(m, "video/")
}

// storeBackend 把 *store.Store 适配成 mcp.Backend。
type storeBackend struct{ s *store.Store }

func (b storeBackend) Recent(ctx context.Context, tenantID string, limit int, since *time.Time, kind string) ([]model.Item, error) {
	return b.s.ListItems(ctx, tenantID, store.ListOptions{
		Limit: limit, Since: since, Kind: kind, ExcludeNoAgent: true,
	})
}

func (b storeBackend) Search(ctx context.Context, tenantID, query string, limit int) ([]model.Item, error) {
	hits, err := b.s.Search(ctx, tenantID, query, limit)
	if err != nil {
		return nil, err
	}
	items := make([]model.Item, 0, len(hits))
	for _, h := range hits {
		items = append(items, h.Item)
	}
	return items, nil
}

func (b storeBackend) Get(ctx context.Context, tenantID, itemID string) (model.Item, error) {
	return b.s.GetItem(ctx, tenantID, itemID)
}

func (b storeBackend) Content(ctx context.Context, tenantID, itemID string) ([]byte, error) {
	return b.s.Content(ctx, tenantID, itemID)
}

func (b storeBackend) TouchSeen(ctx context.Context, tenantID string, ids []string) error {
	return b.s.TouchSeen(ctx, tenantID, ids)
}

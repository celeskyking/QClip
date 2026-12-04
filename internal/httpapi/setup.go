package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/auth"
	"github.com/sky/cloud-clipdaboard/internal/store"
)

// 首次初始化：库里没有账号时，网页直接让用户创建管理员。
//
// 这比"启动时生成随机密码打到日志里"合理得多——那个人本来就在浏览器前面，
// 让他自己设账号密码，也不会出现"密码在日志里、用户找不到"的情况。

func (s *Server) registerSetupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/setup/status", s.handleSetupStatus)
	mux.HandleFunc("POST /v1/setup", s.handleSetup)
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.CountTenants(r.Context())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "cannot check setup state")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"needs_setup": n == 0,
		"version":     s.version,
	})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	key := "setup:" + clientIP(r)
	if blocked, wait := s.loginLimiter.blocked(key); blocked {
		s.writeError(w, http.StatusTooManyRequests,
			"尝试次数过多，请 "+wait.Round(time.Second).String()+" 后再试")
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
	if !validHandle(handle) {
		s.writeError(w, http.StatusBadRequest, "账号只能包含字母、数字、下划线、连字符（3-32 位）")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	tenantID, err := s.store.CreateFirstOwner(r.Context(), handle, hash)
	if errors.Is(err, store.ErrConflict) {
		s.writeError(w, http.StatusConflict, "实例已经初始化过了，请直接登录")
		return
	}
	if err != nil {
		s.logError("first setup", err)
		s.writeError(w, http.StatusInternalServerError, "初始化失败")
		return
	}

	// 建完直接登录，省一次输入。
	token, idHash, err := auth.NewSessionToken()
	if err == nil {
		if expires, serr := s.store.CreateSession(r.Context(), tenantID, idHash,
			r.UserAgent(), clientIP(r), sessionTTL); serr == nil {
			s.setSessionCookie(w, r, token, expires)
		}
	}
	s.store.Audit(r.Context(), tenantID, "human", handle, "setup_owner", clientIP(r))
	s.writeJSON(w, http.StatusCreated, map[string]any{"handle": handle, "is_owner": true})
}

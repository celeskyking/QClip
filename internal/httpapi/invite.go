package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/auth"
	"github.com/sky/cloud-clipdaboard/internal/store"
)

// 邀请制：owner 发链接，被邀请人自己设账号密码。
//
// 和"owner 直接建号并告知密码"相比，邀请制让 owner 永远不知道对方密码，
// 也让账号创建这件事有明确的、一次性的凭据。

const inviteTTL = 7 * 24 * time.Hour

func (s *Server) registerInviteRoutes(mux *http.ServeMux) {
	mux.Handle("POST /v1/invites", s.requireAuth(s.handleCreateInvite))
	mux.Handle("GET /v1/invites", s.requireAuth(s.handleListInvites))
	mux.Handle("DELETE /v1/invites/{id}", s.requireAuth(s.handleRevokeInvite))

	// 公开端点：被邀请人还没账号，不能要求登录。
	mux.HandleFunc("GET /v1/invite/{token}", s.handleInvitePreview)
	mux.HandleFunc("POST /v1/invite/{token}", s.handleAcceptInvite)
}

func (s *Server) isOwner(r *http.Request, tenantID string) bool {
	_, owner, err := s.store.TenantSettings(r.Context(), tenantID)
	return err == nil && owner
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	if !s.isOwner(r, p.TenantID) {
		s.writeError(w, http.StatusForbidden, "只有 owner 能邀请成员")
		return
	}
	var req struct {
		Note string `json:"note"`
	}
	// note 可省略，所以解码失败不直接拒绝——空 body 视为无备注。
	_ = decodeJSON(w, r, &req, 32<<10)

	invite, token, err := s.store.CreateInvite(r.Context(), p.TenantID, strings.TrimSpace(req.Note), inviteTTL)
	if err != nil {
		s.logError("create invite", err)
		s.writeError(w, http.StatusInternalServerError, "cannot create invite")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "invite_create", invite.ID)
	// 链接里的 token 是凭据，只在这一次返回。
	s.writeJSON(w, http.StatusCreated, map[string]any{
		"invite": invite,
		"url":    s.publicURL + "/invite/" + token,
	})
}

func (s *Server) handleListInvites(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	if !s.isOwner(r, p.TenantID) {
		s.writeError(w, http.StatusForbidden, "只有 owner 能查看邀请")
		return
	}
	invites, err := s.store.ListInvites(r.Context(), p.TenantID)
	if err != nil {
		s.logError("list invites", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list invites")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"invites": invites})
}

func (s *Server) handleRevokeInvite(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	if !s.isOwner(r, p.TenantID) {
		s.writeError(w, http.StatusForbidden, "只有 owner 能撤销邀请")
		return
	}
	if err := s.store.RevokeInvite(r.Context(), p.TenantID, r.PathValue("id")); err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "invite_revoke", r.PathValue("id"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleInvitePreview(w http.ResponseWriter, r *http.Request) {
	key := "invite:" + clientIP(r)
	if blocked, wait := s.loginLimiter.blocked(key); blocked {
		s.writeError(w, http.StatusTooManyRequests, "尝试次数过多，请 "+wait.Round(time.Second).String()+" 后再试")
		return
	}

	inviter, expires, err := s.store.InvitePreview(r.Context(), r.PathValue("token"))
	if err != nil {
		s.loginLimiter.fail(key)
		s.writeError(w, http.StatusNotFound, "邀请无效或已过期")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"inviter": inviter, "expires_at": expires})
}

func (s *Server) handleAcceptInvite(w http.ResponseWriter, r *http.Request) {
	key := "invite:" + clientIP(r)
	if blocked, wait := s.loginLimiter.blocked(key); blocked {
		s.writeError(w, http.StatusTooManyRequests, "尝试次数过多，请 "+wait.Round(time.Second).String()+" 后再试")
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

	tenantID, err := s.store.AcceptInvite(r.Context(), r.PathValue("token"), handle, hash)
	if errors.Is(err, store.ErrNotFound) {
		s.loginLimiter.fail(key)
		s.writeError(w, http.StatusNotFound, "邀请无效、已使用或已过期")
		return
	}
	if errors.Is(err, store.ErrConflict) {
		s.writeError(w, http.StatusConflict, "这个账号已被占用，换一个")
		return
	}
	if err != nil {
		s.logError("accept invite", err)
		s.writeError(w, http.StatusInternalServerError, "cannot accept invite")
		return
	}

	// 接受后直接登录，省一次输入。
	token, idHash, err := auth.NewSessionToken()
	if err == nil {
		if expires, serr := s.store.CreateSession(r.Context(), tenantID, idHash, r.UserAgent(), clientIP(r), sessionTTL); serr == nil {
			s.setSessionCookie(w, r, token, expires)
		}
	}
	s.store.Audit(r.Context(), tenantID, "human", handle, "invite_accept", clientIP(r))
	s.writeJSON(w, http.StatusCreated, map[string]any{"handle": handle})
}

func validHandle(h string) bool {
	if len(h) < 3 || len(h) > 32 {
		return false
	}
	for _, c := range h {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

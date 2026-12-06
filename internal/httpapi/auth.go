package httpapi

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/auth"
	"github.com/sky/cloud-clipdaboard/internal/model"
	"github.com/sky/cloud-clipdaboard/internal/store"
)

const (
	sessionCookieName = "ctx_session"
	sessionTTL        = 7 * 24 * time.Hour
	csrfHeader        = "X-Ctx-Csrf"
	// 会话令牌放在 HttpOnly + SameSite=Lax 的 cookie 里；
	// 写操作额外要求一个自定义头，跨站表单/脚本没法伪造（会先被 CORS 预检拦下）。
)

// ---------------- 登录限流 ----------------

// loginLimiter 按 (IP, handle) 计数失败次数，超过阈值后指数退避。
//
// 放在内存里：单实例足够，重启清零也可以接受——它的目标是把在线爆破
// 从"每秒几千次"压到"几乎不可行"，不是审计级防护。
type loginLimiter struct {
	mu      sync.Mutex
	buckets map[string]*loginBucket
}

type loginBucket struct {
	fails    int
	blockedT time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{buckets: map[string]*loginBucket{}}
}

func (l *loginLimiter) blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		return false, 0
	}
	if time.Now().Before(b.blockedT) {
		return true, time.Until(b.blockedT)
	}
	return false, 0
}

func (l *loginLimiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.buckets[key]
	if !ok {
		b = &loginBucket{}
		l.buckets[key] = b
	}
	b.fails++
	if b.fails >= 5 {
		// 5 次之后：30s 起，每次翻倍，最多 15 分钟。
		backoff := 30 * time.Second * time.Duration(1<<min(b.fails-5, 5))
		if backoff > 15*time.Minute {
			backoff = 15 * time.Minute
		}
		b.blockedT = time.Now().Add(backoff)
	}
}

func (l *loginLimiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.buckets, key)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ---------------- 路由 ----------------

func (s *Server) registerAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/auth/login", s.handleLogin)
	mux.Handle("POST /v1/auth/logout", s.requireAuth(s.handleLogout))
	mux.Handle("GET /v1/auth/session", s.requireAuth(s.handleSession))
}

// ---------------- 处理 ----------------

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Handle   string `json:"handle"`
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	handle := strings.TrimSpace(req.Handle)
	if handle == "" || req.Password == "" {
		s.writeError(w, http.StatusBadRequest, "账号和密码都要填")
		return
	}

	key := clientIP(r) + "|" + handle
	if blocked, wait := s.loginLimiter.blocked(key); blocked {
		s.writeError(w, http.StatusTooManyRequests,
			"尝试次数过多，请 "+wait.Round(time.Second).String()+" 后再试")
		return
	}

	tenantID, encoded, err := s.store.PasswordByHandle(r.Context(), handle)
	// 账号不存在、没设密码、密码错——对外一律同一个错误，避免枚举账号。
	if err != nil || encoded == "" || !auth.VerifyPassword(encoded, req.Password) {
		s.loginLimiter.fail(key)
		s.store.Audit(r.Context(), tenantID, "human", handle, "login_failed", "")
		s.writeError(w, http.StatusUnauthorized, "账号或密码不正确")
		return
	}

	token, idHash, err := auth.NewSessionToken()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "cannot create session")
		return
	}
	expires, err := s.store.CreateSession(r.Context(), tenantID, idHash,
		r.UserAgent(), clientIP(r), sessionTTL)
	if err != nil {
		s.logError("create session", err)
		s.writeError(w, http.StatusInternalServerError, "cannot create session")
		return
	}

	s.loginLimiter.reset(key)
	s.setSessionCookie(w, r, token, expires)
	s.store.Audit(r.Context(), tenantID, "human", handle, "login", clientIP(r))
	s.writeJSON(w, http.StatusOK, map[string]any{
		"handle":     handle,
		"expires_at": expires,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		_ = s.store.RevokeSession(r.Context(), auth.HashSession(cookie.Value))
	}
	s.clearSessionCookie(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	handle, _ := s.store.TenantHandle(r.Context(), p.TenantID)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"handle":    handle,
		"via":       authMethod(r),
		"device_id": p.DeviceID,
	})
}

// ---------------- cookie ----------------

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int(time.Until(expires).Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
}

func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// ---------------- 认证入口 ----------------

type authViaKey struct{}

type principalResult struct {
	principal model.Principal
	viaCookie bool
}

func principalForSession(tenantID, sessionHash string) model.Principal {
	return model.Principal{
		TenantID:  tenantID,
		SessionID: sessionHash,
		Scopes:    []string{"read:self", "write:self"},
	}
}

func authMethod(r *http.Request) string {
	if v, ok := r.Context().Value(authViaKey{}).(string); ok {
		return v
	}
	return "token"
}

// authenticateRequest 支持两种凭据：
//   - Web：HttpOnly session cookie
//   - CLI / App / MCP：Bearer token
//
// 返回 viaCookie 用于决定是否需要 CSRF 校验。
func (s *Server) authenticateRequest(r *http.Request) (p principalResult, err error) {
	if cookie, cerr := r.Cookie(sessionCookieName); cerr == nil && cookie.Value != "" {
		tenantID, _, serr := s.store.SessionByHash(r.Context(), auth.HashSession(cookie.Value))
		if serr == nil {
			return principalResult{
				principal: principalForSession(tenantID, auth.HashSession(cookie.Value)),
				viaCookie: true,
			}, nil
		}
		if !errors.Is(serr, store.ErrNotFound) {
			return principalResult{}, serr
		}
	}

	header := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return principalResult{}, errUnauthorized
	}
	token := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	pp, err := s.store.Authenticate(r.Context(), token)
	if err != nil {
		return principalResult{}, errUnauthorized
	}
	return principalResult{principal: pp}, nil
}

var errUnauthorized = errors.New("unauthorized")

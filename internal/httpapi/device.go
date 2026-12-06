package httpapi

import (
	"crypto/rand"
	"errors"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/envelope"
	"github.com/sky/cloud-clipdaboard/internal/store"
)

const (
	deviceGrantTTL     = 10 * time.Minute
	devicePollInterval = 5 // seconds
)

// 去掉 I/O/0/1，避免用户把设备码读错。
const userCodeAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

func (s *Server) registerDeviceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/device/start", s.handleDeviceStart)
	mux.HandleFunc("POST /v1/device/token", s.handleDeviceToken)
	mux.Handle("POST /v1/device/approve", s.requireAuth(s.handleDeviceApprove))
}

func (s *Server) handleDeviceStart(w http.ResponseWriter, r *http.Request) {
	if blocked, wait := s.loginLimiter.blocked("device-start:" + clientIP(r)); blocked {
		s.writeError(w, http.StatusTooManyRequests,
			"尝试次数过多，请 "+wait.Round(time.Second).String()+" 后再试")
		return
	}

	var req struct {
		Name     string `json:"name"`
		Platform string `json:"platform"`
	}
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "QClip device"
	}
	if len(name) > 60 {
		name = name[:60]
	}
	platform := strings.TrimSpace(req.Platform)
	if platform == "" {
		platform = "app"
	}
	if len(platform) > 40 {
		platform = platform[:40]
	}

	deviceCode, err := envelope.NewToken()
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "cannot start device login")
		return
	}

	var userCode string
	for attempt := 0; attempt < 5; attempt++ {
		code, cerr := newUserCode()
		if cerr != nil {
			s.writeError(w, http.StatusInternalServerError, "cannot start device login")
			return
		}
		err = s.store.CreateDeviceGrant(r.Context(), name, platform, code,
			envelope.HashToken(deviceCode), time.Now().Add(deviceGrantTTL))
		if err == nil {
			userCode = code
			break
		}
		if !errors.Is(err, store.ErrConflict) {
			s.logError("create device grant", err)
			s.writeError(w, http.StatusInternalServerError, "cannot start device login")
			return
		}
	}
	if userCode == "" {
		s.writeError(w, http.StatusInternalServerError, "cannot allocate device code")
		return
	}

	verification := strings.TrimRight(s.publicURL, "/") + "/device?code=" + url.QueryEscape(formatUserCode(userCode))
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, http.StatusCreated, map[string]any{
		"device_code":      deviceCode,
		"user_code":        formatUserCode(userCode),
		"verification_uri": verification,
		"interval":         devicePollInterval,
		"expires_in":       int(deviceGrantTTL.Seconds()),
	})
}

func (s *Server) handleDeviceToken(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DeviceCode string `json:"device_code"`
	}
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	deviceCode := strings.TrimSpace(req.DeviceCode)
	if len(deviceCode) < 20 {
		s.writeError(w, http.StatusBadRequest, "invalid_grant")
		return
	}

	claimed, err := s.store.ClaimDeviceGrant(r.Context(), envelope.HashToken(deviceCode))
	switch {
	case errors.Is(err, store.ErrGrantPending):
		s.writeError(w, http.StatusBadRequest, "authorization_pending")
		return
	case errors.Is(err, store.ErrGrantExpired):
		s.writeError(w, http.StatusBadRequest, "expired_token")
		return
	case errors.Is(err, store.ErrGrantUsed), errors.Is(err, store.ErrNotFound):
		s.writeError(w, http.StatusBadRequest, "invalid_grant")
		return
	case err != nil:
		s.logError("claim device grant", err)
		s.writeError(w, http.StatusInternalServerError, "cannot complete device login")
		return
	}

	handle, _ := s.store.TenantHandle(r.Context(), claimed.TenantID)
	s.store.Audit(r.Context(), claimed.TenantID, "device", claimed.Device.ID, "device_login", claimed.Device.Platform)
	w.Header().Set("Cache-Control", "no-store")
	s.writeJSON(w, http.StatusOK, map[string]any{
		"token":  claimed.Token,
		"device": claimed.Device,
		"handle": handle,
	})
}

func (s *Server) handleDeviceApprove(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	var req struct {
		UserCode string `json:"user_code"`
	}
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	code := normalizeUserCode(req.UserCode)
	if len(code) != 8 {
		s.writeError(w, http.StatusBadRequest, "设备码格式不对")
		return
	}

	key := "device-approve:" + clientIP(r)
	if blocked, wait := s.loginLimiter.blocked(key); blocked {
		s.writeError(w, http.StatusTooManyRequests,
			"尝试次数过多，请 "+wait.Round(time.Second).String()+" 后再试")
		return
	}

	name, err := s.store.ApproveDeviceGrant(r.Context(), p.TenantID, code)
	if errors.Is(err, store.ErrNotFound) {
		s.loginLimiter.fail(key)
		s.writeError(w, http.StatusBadRequest, "设备码无效或已过期")
		return
	}
	if err != nil {
		s.logError("approve device grant", err)
		s.writeError(w, http.StatusInternalServerError, "cannot approve device")
		return
	}
	s.loginLimiter.reset(key)
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "device_approve", code)
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "device_name": name})
}

func newUserCode() (string, error) {
	b := make([]byte, 8)
	max := big.NewInt(int64(len(userCodeAlphabet)))
	for i := range b {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = userCodeAlphabet[v.Int64()]
	}
	return string(b), nil
}

func normalizeUserCode(s string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(s)) {
		if (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func formatUserCode(code string) string {
	if len(code) == 8 {
		return code[:4] + "-" + code[4:]
	}
	return code
}

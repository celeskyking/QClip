package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/blob"
	"github.com/sky/cloud-clipdaboard/internal/id"
)

// 管理接口：给 Web 管理页用的汇总、设备与令牌管理。
//
// 这些接口和内容接口共用同一枚 bearer token——M2 还没有独立的
// 管理员角色，先保证"同一个用户能管自己的东西"。

func (s *Server) registerAdminRoutes(mux *http.ServeMux) {
	mux.Handle("GET /v1/stats", s.requireAuth(s.handleStats))
	mux.Handle("GET /v1/devices", s.requireAuth(s.handleListDevices))
	mux.Handle("POST /v1/devices", s.requireAuth(s.handleCreateDevice))
	mux.Handle("DELETE /v1/devices/{id}", s.requireAuth(s.handleRevokeDevice))
	mux.Handle("POST /v1/blobs/presign", s.requireAuth(s.handlePresignBlob))
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	stats, err := s.store.Stats(r.Context(), p.TenantID)
	if err != nil {
		s.logError("stats", err)
		s.writeError(w, http.StatusInternalServerError, "cannot load stats")
		return
	}
	handle, _ := s.store.TenantHandle(r.Context(), p.TenantID)
	s.writeJSON(w, http.StatusOK, map[string]any{
		"stats":      stats,
		"handle":     handle,
		"version":    s.version,
		"public_url": s.publicURL,
	})
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	devices, err := s.store.ListDevices(r.Context(), p.TenantID)
	if err != nil {
		s.logError("list devices", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list devices")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"devices":           devices,
		"current_device_id": p.DeviceID,
	})
}

func (s *Server) handleCreateDevice(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	var req struct {
		Name     string `json:"name"`
		Platform string `json:"platform"`
		ReadOnly bool   `json:"read_only"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "device"
	}
	platform := strings.TrimSpace(req.Platform)
	if platform == "" {
		platform = "cli"
	}
	if len(name) > 60 {
		name = name[:60]
	}

	var scopes []string
	if req.ReadOnly {
		scopes = []string{"read:self"}
	}
	device, token, err := s.store.CreateDeviceNamedScoped(r.Context(), p.TenantID, name, platform, scopes)
	if err != nil {
		s.logError("create device", err)
		s.writeError(w, http.StatusInternalServerError, "cannot create device")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "device_create", device.ID)
	// 明文令牌只在这里返回一次，之后库里只有哈希。
	s.writeJSON(w, http.StatusCreated, map[string]any{"device": device, "token": token})
}

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	deviceID := r.PathValue("id")
	if err := s.store.RevokeDevice(r.Context(), p.TenantID, deviceID); err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "device_revoke", deviceID)
	w.WriteHeader(http.StatusNoContent)
}

// handlePresignBlob 给客户端一个直传地址：密文直接从客户端进对象存储，
// 服务端不中转大文件。本地存储不支持，返回 501 并提示改用 /v1/blobs。
func (s *Server) handlePresignBlob(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	var req struct {
		Bytes  int64  `json:"bytes"`
		Sha256 string `json:"sha256"`
	}
	if err := decodeJSON(w, r, &req, 32<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Bytes <= 0 || req.Bytes > s.maxUpload {
		s.writeError(w, http.StatusBadRequest, "对象大小超出限制")
		return
	}
	if req.Sha256 == "" {
		s.writeError(w, http.StatusBadRequest, "缺少 sha256")
		return
	}

	key := fmt.Sprintf("tenants/%s/%s", p.TenantID, id.New())
	url, err := s.blobs.PresignPut(r.Context(), key, 10*time.Minute)
	if errors.Is(err, blob.ErrPresignUnsupported) {
		s.writeError(w, http.StatusNotImplemented, "当前存储不支持直传，请改用 POST /v1/blobs")
		return
	}
	if err != nil {
		s.logError("presign", err)
		s.writeError(w, http.StatusInternalServerError, "cannot presign")
		return
	}
	s.writeJSON(w, http.StatusCreated, map[string]any{
		"upload_url": url,
		"blob_key":   key,
		"expires_in": 600,
	})
}

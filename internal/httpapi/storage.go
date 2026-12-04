package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/sky/cloud-clipdaboard/internal/blob"
	"github.com/sky/cloud-clipdaboard/internal/store"
)

// 对象存储的运行时配置。只有 owner 能改——它是实例级设置，会影响所有账号。

func (s *Server) registerStorageRoutes(mux *http.ServeMux) {
	mux.Handle("GET /v1/storage-config", s.requireAuth(s.handleGetStorage))
	mux.Handle("PUT /v1/storage-config", s.requireAuth(s.handlePutStorage))
	mux.Handle("DELETE /v1/storage-config", s.requireAuth(s.handleDeleteStorage))
	mux.Handle("POST /v1/storage-config/test", s.requireAuth(s.handleTestStorage))
}

func (s *Server) handleGetStorage(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	if !s.isOwner(r, p.TenantID) {
		s.writeError(w, http.StatusForbidden, "只有 owner 能查看存储配置")
		return
	}
	cfg, _, err := s.store.GetStorageConfig(r.Context())
	if err != nil {
		s.logError("get storage config", err)
		s.writeError(w, http.StatusInternalServerError, "cannot load storage config")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"config":  cfg,
		"active":  s.blobs.Kind(),
		"allowed": []string{"local", "s3"},
	})
}

type storagePayload struct {
	Provider  string `json:"provider"`
	Endpoint  string `json:"endpoint"`
	Region    string `json:"region"`
	Bucket    string `json:"bucket"`
	AccessKey string `json:"access_key"`
	SecretKey string `json:"secret_key"`
	UseSSL    *bool  `json:"use_ssl"`
	PathStyle *bool  `json:"path_style"`
}

func (in storagePayload) toStorageConfig() store.StorageConfig {
	cfg := store.StorageConfig{
		Provider:  strings.ToLower(strings.TrimSpace(in.Provider)),
		Endpoint:  strings.TrimSpace(in.Endpoint),
		Region:    strings.TrimSpace(in.Region),
		Bucket:    strings.TrimSpace(in.Bucket),
		UseSSL:    true,
		PathStyle: false,
	}
	if in.UseSSL != nil {
		cfg.UseSSL = *in.UseSSL
	}
	if in.PathStyle != nil {
		cfg.PathStyle = *in.PathStyle
	}
	return cfg
}

// buildStorage 按配置构造实现并探活，成功才返回。
func (s *Server) buildStorage(r *http.Request, cfg store.StorageConfig, secrets store.StorageSecrets) (blob.Storage, error) {
	if cfg.Provider != "s3" {
		return nil, errors.New("目前只支持切换到 s3，回退本地请用 DELETE")
	}
	s3, err := blob.NewS3(blob.S3Config{
		Endpoint:  cfg.Endpoint,
		Region:    cfg.Region,
		Bucket:    cfg.Bucket,
		AccessKey: secrets.AccessKey,
		SecretKey: secrets.SecretKey,
		UseSSL:    cfg.UseSSL,
		PathStyle: cfg.PathStyle,
	})
	if err != nil {
		return nil, err
	}
	if err := s3.HealthCheck(r.Context()); err != nil {
		return nil, err
	}
	return s3, nil
}

func (s *Server) handleTestStorage(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	if !s.isOwner(r, p.TenantID) {
		s.writeError(w, http.StatusForbidden, "只有 owner")
		return
	}
	var payload storagePayload
	if err := decodeJSON(w, r, &payload, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := payload.toStorageConfig()

	// 密钥可以留空：表示沿用已保存的那份。
	_, saved, err := s.store.GetStorageConfig(r.Context())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "cannot load config")
		return
	}
	secrets := store.StorageSecrets{AccessKey: payload.AccessKey, SecretKey: payload.SecretKey}
	if secrets.AccessKey == "" {
		secrets.AccessKey = saved.AccessKey
	}
	if secrets.SecretKey == "" {
		secrets.SecretKey = saved.SecretKey
	}

	impl, err := s.buildStorage(r, cfg, secrets)
	if err != nil {
		s.writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": impl.Kind()})
}

func (s *Server) handlePutStorage(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	if !s.isOwner(r, p.TenantID) {
		s.writeError(w, http.StatusForbidden, "只有 owner")
		return
	}
	var payload storagePayload
	if err := decodeJSON(w, r, &payload, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	cfg := payload.toStorageConfig()
	if cfg.Provider == "" {
		cfg.Provider = "s3"
	}

	_, saved, err := s.store.GetStorageConfig(r.Context())
	if err != nil {
		s.writeError(w, http.StatusInternalServerError, "cannot load config")
		return
	}
	secrets := store.StorageSecrets{AccessKey: payload.AccessKey, SecretKey: payload.SecretKey}
	if secrets.AccessKey == "" {
		secrets.AccessKey = saved.AccessKey
	}
	if secrets.SecretKey == "" {
		secrets.SecretKey = saved.SecretKey
	}

	// 先探活：能连上才切换，避免配置写坏导致上传立刻全挂。
	impl, buildErr := s.buildStorage(r, cfg, secrets)

	saveCfg := cfg
	saveCfg.HasAccessKey = secrets.AccessKey != ""
	saveCfg.HasSecretKey = secrets.SecretKey != ""
	if err := s.store.SaveStorageConfig(r.Context(), saveCfg, secrets); err != nil {
		s.logError("save storage config", err)
		s.writeError(w, http.StatusInternalServerError, "cannot save storage config")
		return
	}

	if buildErr != nil {
		// 配置已保存，但当前仍用旧实现——用户可以修好后再试。
		s.writeJSON(w, http.StatusOK, map[string]any{
			"ok": false, "saved": true, "active": s.blobs.Kind(),
			"error": buildErr.Error(),
		})
		return
	}

	s.blobs.Set(impl)
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "storage_switch", impl.Kind())
	s.writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "saved": true, "active": impl.Kind(),
	})
}

func (s *Server) handleDeleteStorage(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	if !s.isOwner(r, p.TenantID) {
		s.writeError(w, http.StatusForbidden, "只有 owner")
		return
	}
	if err := s.store.ClearStorageConfig(r.Context()); err != nil {
		s.writeError(w, http.StatusInternalServerError, "cannot reset storage config")
		return
	}
	active := s.blobs.Reset()
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "storage_switch", active.Kind())
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": active.Kind()})
}

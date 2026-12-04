package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/sky/cloud-clipdaboard/internal/store"
)

// 共享相关的 HTTP 接口。
//
// 设计取向：能表达出"我共享了什么、谁共享给我、以及怎么撤销"，
// 而不做权限继承（被共享方不能再转共享），避免出现无法回收的链路。

func (s *Server) registerSharingRoutes(mux *http.ServeMux) {
	mux.Handle("GET /v1/threads", s.requireAuth(s.handleListThreads))
	mux.Handle("POST /v1/threads", s.requireAuth(s.handleCreateThread))
	mux.Handle("GET /v1/threads/{id}", s.requireAuth(s.handleGetThread))
	mux.Handle("POST /v1/threads/{id}/items", s.requireAuth(s.handleAddThreadItem))
	mux.Handle("DELETE /v1/threads/{id}/items/{itemID}", s.requireAuth(s.handleRemoveThreadItem))

	mux.Handle("GET /v1/grants", s.requireAuth(s.handleListGrants))
	mux.Handle("POST /v1/grants", s.requireAuth(s.handleCreateGrant))
	mux.Handle("DELETE /v1/grants/{id}", s.requireAuth(s.handleRevokeGrant))

	mux.Handle("GET /v1/shared", s.requireAuth(s.handleSharedWithMe))
	mux.Handle("GET /v1/audit", s.requireAuth(s.handleAudit))
}

// ---------------- 线程 ----------------

func (s *Server) handleListThreads(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	threads, err := s.store.ListThreads(r.Context(), p.TenantID)
	if err != nil {
		s.logError("list threads", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list threads")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"threads": threads})
}

func (s *Server) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	var req struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	thread, err := s.store.CreateThread(r.Context(), p.TenantID, req.Title)
	if err != nil {
		s.logError("create thread", err)
		s.writeError(w, http.StatusInternalServerError, "cannot create thread")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "thread_create", thread.ID)
	s.writeJSON(w, http.StatusCreated, map[string]any{"thread": thread})
}

func (s *Server) handleGetThread(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	threadID := r.PathValue("id")

	// 先按拥有者读；读不到再看是不是共享给我的。
	thread, err := s.store.GetThread(r.Context(), p.TenantID, threadID)
	if err != nil {
		shared, items, sharedErr := s.store.ThreadForReader(r.Context(), p.TenantID, threadID)
		if sharedErr != nil {
			s.writeError(w, http.StatusNotFound, "not found")
			return
		}
		s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "read_shared_thread", threadID)
		s.writeJSON(w, http.StatusOK, map[string]any{
			"thread": shared, "items": items, "shared": true,
		})
		return
	}

	items, err := s.store.ThreadItems(r.Context(), thread.ID)
	if err != nil {
		s.logError("thread items", err)
		s.writeError(w, http.StatusInternalServerError, "cannot load thread items")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"thread": thread, "items": items, "shared": false})
}

func (s *Server) handleAddThreadItem(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	threadID := r.PathValue("id")

	var req struct {
		ItemID string `json:"item_id"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.AddThreadItem(r.Context(), p.TenantID, threadID, req.ItemID); err != nil {
		s.writeError(w, http.StatusNotFound, "cannot add item")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleRemoveThreadItem(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	if err := s.store.RemoveThreadItem(r.Context(), p.TenantID,
		r.PathValue("id"), r.PathValue("itemID")); err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------- 授权 ----------------

func (s *Server) handleCreateGrant(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	var req struct {
		ResourceType   string `json:"resource_type"`
		ResourceID     string `json:"resource_id"`
		GranteeHandle  string `json:"grantee_handle"`
		Live           bool   `json:"live"`
		ExpiresInHours int    `json:"expires_in_hours"`
	}
	if err := decodeJSON(w, r, &req, 64<<10); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	in := store.CreateGrantInput{
		ResourceType:  req.ResourceType,
		ResourceID:    req.ResourceID,
		GranteeHandle: req.GranteeHandle,
		Live:          req.Live,
	}
	if req.ExpiresInHours > 0 {
		t := time.Now().Add(time.Duration(req.ExpiresInHours) * time.Hour)
		in.ExpiresAt = &t
	}

	grant, err := s.store.CreateGrant(r.Context(), p.TenantID, in)
	if errors.Is(err, store.ErrNotFound) {
		s.writeError(w, http.StatusNotFound, "要共享的内容不存在，或不属于你")
		return
	}
	if err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "share", grant.ResourceID)
	s.writeJSON(w, http.StatusCreated, map[string]any{"grant": grant})
}

func (s *Server) handleListGrants(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	grants, err := s.store.ListGrants(r.Context(), p.TenantID)
	if err != nil {
		s.logError("list grants", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list grants")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"grants": grants})
}

func (s *Server) handleRevokeGrant(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	grantID := r.PathValue("id")
	if err := s.store.RevokeGrant(r.Context(), p.TenantID, grantID); err != nil {
		s.writeError(w, http.StatusNotFound, "not found")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "revoke", grantID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	events, err := s.store.ListAudit(r.Context(), p.TenantID, limit)
	if err != nil {
		s.logError("list audit", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list audit")
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

func (s *Server) handleSharedWithMe(w http.ResponseWriter, r *http.Request) {
	p := principalOf(r)
	items, err := s.store.SharedWithMe(r.Context(), p.TenantID)
	if err != nil {
		s.logError("shared with me", err)
		s.writeError(w, http.StatusInternalServerError, "cannot list shared items")
		return
	}
	s.store.Audit(r.Context(), p.TenantID, "human", p.DeviceID, "read_shared_list", "")
	s.writeJSON(w, http.StatusOK, map[string]any{"shared": items})
}

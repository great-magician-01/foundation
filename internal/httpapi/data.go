package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/store"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.Store.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "not_ready"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "ready"})
}

func (s *Server) handleListFollowUps(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 100, 1, 200)
	items, err := s.Store.ListFollowTasks(r.Context(), limit)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 60, 1, 200)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(q)) > 200 {
		q = string([]rune(q)[:200])
	}
	items, err := s.Store.ListSources(r.Context(), limit, q)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetSource(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := uuid.Parse(id); err != nil {
		s.writeError(w, r, http.StatusBadRequest, "invalid_id", "来源 ID 无效")
		return
	}
	item, err := s.Store.GetSource(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		s.writeError(w, r, http.StatusNotFound, "source_not_found", "来源不存在")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item})
}

func (s *Server) handleGetSync(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 50, 1, 100)
	stats, err := s.Store.SyncStats(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	msgs, err := s.Store.ListSyncMessages(r.Context(), limit)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	views := make([]syncMessageView, 0, len(msgs))
	for _, m := range msgs {
		views = append(views, toSyncView(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"stats": stats, "items": views, "configured": s.Cloud.Enabled()})
}

func (s *Server) handleRetrySync(w http.ResponseWriter, r *http.Request) {
	reset, err := s.Outbox.RetryFailed(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"reset": reset})
}

func toSyncView(m model.OutboxMessage) syncMessageView {
	v := syncMessageView{
		ID: m.ID, Kind: m.Kind, Status: m.Status, Attempts: m.Attempts, LastError: m.LastError,
		NextAttemptAt: m.NextAttemptAt.Format(time.RFC3339), CreatedAt: m.CreatedAt.Format(time.RFC3339), UpdatedAt: m.UpdatedAt.Format(time.RFC3339),
	}
	if m.SentAt != nil {
		v.SentAt = m.SentAt.Format(time.RFC3339)
	}
	return v
}

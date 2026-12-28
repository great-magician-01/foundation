package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/service"
	"github.com/great-magician-01/foundation/internal/store"
)

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 30, 1, 100)
	runs, err := s.Store.ListRuns(r.Context(), limit)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": runs})
}

type runSectionView struct {
	SectionKey    string        `json:"section_key"`
	Kind          string        `json:"kind"`
	FollowRunID   string        `json:"follow_run_id,omitempty"`
	Status        string        `json:"status"`
	ErrorSummary  string        `json:"error_summary,omitempty"`
	BriefMarkdown string        `json:"brief_markdown,omitempty"`
	ItemCount     int           `json:"item_count"`
	SourceCount   int           `json:"source_count"`
	Items         []runItemView `json:"items"`
}

type runItemView struct {
	Title       string `json:"title"`
	Summary     string `json:"summary,omitempty"`
	FollowRunID string `json:"follow_run_id,omitempty"`
	SourceCount int    `json:"source_count"`
	Importance  int    `json:"importance,omitempty"`
}

type syncMessageView struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Status        string `json:"status"`
	Attempts      int    `json:"attempts"`
	LastError     string `json:"last_error,omitempty"`
	NextAttemptAt string `json:"next_attempt_at"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
	SentAt        string `json:"sent_at,omitempty"`
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if _, err := uuid.Parse(id); err != nil {
		s.writeError(w, r, http.StatusBadRequest, "invalid_id", "运行 ID 无效")
		return
	}
	ctx := r.Context()
	run, err := s.Store.GetRun(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		s.writeError(w, r, http.StatusNotFound, "run_not_found", "运行记录不存在")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	stages, err := s.Store.GetRunStages(ctx, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	logs, err := s.Store.ListRunLogs(ctx, id, 300)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	runSections, err := s.Store.GetRunSections(ctx, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	outbox, err := s.Store.ListOutboxForAggregate(ctx, run.GenerationID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	outboxStats, err := s.Store.OutboxStatsForAggregate(ctx, run.GenerationID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	version, err := s.Store.GetGeneratedVersion(ctx, run.GenerationID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	sectionViews := make([]runSectionView, 0, len(runSections))
	for _, rs := range runSections {
		view := runSectionView{SectionKey: rs.SectionKey, Kind: rs.Kind, FollowRunID: rs.FollowRunID, Status: rs.Status, ErrorSummary: rs.ErrorSummary, Items: []runItemView{}}
		var sec model.GeneratedSection
		if json.Unmarshal(rs.Payload, &sec) == nil {
			view.BriefMarkdown = sec.BriefMarkdown
			if sec.Status != "" {
				view.Status = sec.Status
			}
			if sec.ErrorSummary != "" {
				view.ErrorSummary = sec.ErrorSummary
			} else {
				view.ErrorSummary = rs.ErrorSummary
			}
			for _, it := range sec.Items {
				fr := ""
				if it.FollowRunID != nil {
					fr = *it.FollowRunID
				}
				view.Items = append(view.Items, runItemView{Title: it.Title, Summary: it.Summary, FollowRunID: fr, SourceCount: len(it.Sources), Importance: it.Importance})
				view.SourceCount += len(it.Sources)
			}
			view.ItemCount = len(sec.Items)
		}
		sectionViews = append(sectionViews, view)
	}
	syncViews := make([]syncMessageView, 0, len(outbox))
	for _, m := range outbox {
		syncViews = append(syncViews, toSyncView(m))
	}
	syncSummary := map[string]any{"total": outboxStats["total"], "failed": outboxStats["failed"], "pending": outboxStats["pending"], "sent": outboxStats["sent"]}
	writeJSON(w, http.StatusOK, map[string]any{"run": run, "stages": stages, "logs": logs, "sections": sectionViews, "sync": syncViews, "sync_summary": syncSummary, "version": version})
}

type startRunRequest struct {
	EditionDate string `json:"edition_date"`
}

func (s *Server) handleStartRun(w http.ResponseWriter, r *http.Request) {
	var req startRunRequest
	if err := decodeJSON(w, r, &req, true); err != nil {
		s.writeRequestError(w, r, err)
		return
	}
	run, err := s.Worker.RequestRun(r.Context(), strings.TrimSpace(req.EditionDate), model.TriggerManual)
	if err != nil {
		var ve *service.ValidationError
		if errors.As(err, &ve) {
			s.writeError(w, r, http.StatusBadRequest, "invalid_run_request", ve.Message)
			return
		}
		var active *service.RunActiveError
		if errors.As(err, &active) {
			s.writeError(w, r, http.StatusConflict, "run_active", "当前已有任务正在执行", map[string]any{"active_run": active.Run})
			return
		}
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run": run})
}

func queryInt(r *http.Request, key string, fallback, min, max int) int {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}

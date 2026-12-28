package store

import (
	"context"
	"fmt"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

const followColumns = `follow_run_id, follow_up_id, mode, target_edition_date, selected_text, prefix, suffix, note,
	source_edition_date, source_item_title, history, raw, status, result_item_key, error_summary, ack_status,
	attempt_number, COALESCE(pulled_run_id::text, ''), pulled_at, processed_at, updated_at`

// runFollowLinkSQL selects tasks associated with run $1 (pulled or linked for inclusion).
const runFollowLinkSQL = `(ft.pulled_run_id = $1::uuid OR ft.follow_run_id IN (SELECT rft.follow_run_id FROM run_follow_tasks rft WHERE rft.run_id = $1::uuid))`

// editionFollowScopeSQL additionally carries forward completed/no_update follow results already published for the same edition_date.
const editionFollowScopeSQL = runFollowLinkSQL + ` OR (ft.processed_at IS NOT NULL AND ft.status IN ('completed', 'no_update') AND EXISTS (
	SELECT 1 FROM edition_items ei
	JOIN edition_versions ev ON ev.id = ei.version_id
	JOIN editions e ON e.id = ev.edition_id
	WHERE e.edition_date = (SELECT dr.edition_date FROM daily_runs dr WHERE dr.id = $1::uuid)
		AND ei.follow_run_id = ft.follow_run_id))`

func scanFollow(row pgx.Row) (model.FollowTask, error) {
	var t model.FollowTask
	var history, raw []byte
	var processed pgtype.Timestamptz
	err := row.Scan(&t.FollowRunID, &t.FollowUpID, &t.Mode, &t.TargetEditionDate, &t.SelectedText, &t.Prefix, &t.Suffix, &t.Note,
		&t.SourceEditionDate, &t.SourceItemTitle, &history, &raw, &t.Status, &t.ResultItemKey, &t.ErrorSummary, &t.AckStatus,
		&t.AttemptNumber, &t.PulledRunID, &t.PulledAt, &processed, &t.UpdatedAt)
	if err != nil {
		return t, err
	}
	t.History = history
	t.Raw = raw
	t.ProcessedAt = timePtr(processed)
	return t, nil
}

func (s *Store) UpsertPulledFollowTasks(ctx context.Context, runID string, tasks []model.FollowTask) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, t := range tasks {
		followRunID := textclean.Clean(t.FollowRunID)
		if followRunID == "" {
			continue
		}
		history := textclean.JSONBOrFallback(t.History, "[]")
		attempt := t.AttemptNumber
		if attempt <= 0 {
			attempt = 1
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO follow_tasks (follow_run_id, follow_up_id, mode, target_edition_date, selected_text, prefix, suffix, note,
				source_edition_date, source_item_title, history, raw, attempt_number, pulled_run_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14::uuid)
			ON CONFLICT (follow_run_id) DO UPDATE SET
				follow_up_id = EXCLUDED.follow_up_id, mode = EXCLUDED.mode, target_edition_date = EXCLUDED.target_edition_date,
				selected_text = EXCLUDED.selected_text, prefix = EXCLUDED.prefix, suffix = EXCLUDED.suffix, note = EXCLUDED.note,
				source_edition_date = EXCLUDED.source_edition_date, source_item_title = EXCLUDED.source_item_title,
				history = EXCLUDED.history, raw = EXCLUDED.raw,
				attempt_number = GREATEST(follow_tasks.attempt_number, EXCLUDED.attempt_number),
				pulled_run_id = CASE WHEN follow_tasks.processed_at IS NULL THEN EXCLUDED.pulled_run_id ELSE follow_tasks.pulled_run_id END,
				updated_at = now()`, followRunID, textclean.Clean(t.FollowUpID), textclean.Clean(t.Mode), textclean.Clean(t.TargetEditionDate),
			textclean.Clean(t.SelectedText), textclean.Clean(t.Prefix), textclean.Clean(t.Suffix), textclean.Clean(t.Note),
			textclean.Clean(t.SourceEditionDate), textclean.Clean(t.SourceItemTitle), history, textclean.JSONB(t.Raw), attempt, runID)
		if err != nil {
			return fmt.Errorf("upsert follow task %s: %w", followRunID, err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO run_follow_tasks (run_id, follow_run_id) VALUES ($1::uuid, $2)
			ON CONFLICT (run_id, follow_run_id) DO NOTHING`, runID, followRunID); err != nil {
			return fmt.Errorf("link follow task %s to run: %w", followRunID, err)
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) ListFollowTasksForRun(ctx context.Context, runID string) ([]model.FollowTask, error) {
	return s.queryFollowTasks(ctx, runFollowLinkSQL, runID)
}

func (s *Store) ListFollowTasksForEdition(ctx context.Context, runID string) ([]model.FollowTask, error) {
	return s.queryFollowTasks(ctx, editionFollowScopeSQL, runID)
}

func (s *Store) queryFollowTasks(ctx context.Context, scopeSQL string, runID string) ([]model.FollowTask, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+followColumns+` FROM follow_tasks ft WHERE `+scopeSQL+` ORDER BY ft.pulled_at, ft.follow_run_id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.FollowTask{}
	for rows.Next() {
		t, err := scanFollow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetFollowRunSections returns run_sections keyed by follow_run_id from the run that owns each task's result.
func (s *Store) GetFollowRunSections(ctx context.Context, followRunIDs []string) (map[string]model.RunSection, error) {
	out := make(map[string]model.RunSection, len(followRunIDs))
	if len(followRunIDs) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT ft.follow_run_id, rs.run_id::text, rs.section_key, rs.kind, rs.follow_run_id, rs.status, rs.payload, rs.error_summary, rs.updated_at
		FROM run_sections rs
		JOIN follow_tasks ft ON rs.run_id = ft.pulled_run_id AND rs.section_key = ('follow:' || ft.follow_run_id)
		WHERE ft.follow_run_id = ANY($1::text[])`, followRunIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var rs model.RunSection
		var payload []byte
		if err := rows.Scan(&key, &rs.RunID, &rs.SectionKey, &rs.Kind, &rs.FollowRunID, &rs.Status, &payload, &rs.ErrorSummary, &rs.UpdatedAt); err != nil {
			return nil, err
		}
		rs.Payload = payload
		out[key] = rs
	}
	return out, rows.Err()
}

func (s *Store) ListFollowTasks(ctx context.Context, limit int) ([]model.FollowTask, error) {
	if limit < 1 || limit > 200 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT `+followColumns+` FROM follow_tasks ft ORDER BY pulled_at DESC, follow_run_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.FollowTask{}
	for rows.Next() {
		t, err := scanFollow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetFollowTask(ctx context.Context, followRunID string) (*model.FollowTask, error) {
	t, err := scanFollow(s.pool.QueryRow(ctx, `SELECT `+followColumns+` FROM follow_tasks WHERE follow_run_id = $1`, followRunID))
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &t, nil
}

func (s *Store) SetFollowTaskProcessed(ctx context.Context, followRunID, status, resultItemKey, errSummary, ackStatus string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE follow_tasks SET status = $2, result_item_key = $3, error_summary = $4, ack_status = $5,
			processed_at = COALESCE(processed_at, now()), updated_at = now()
		WHERE follow_run_id = $1`, followRunID, status, textclean.Clean(resultItemKey), trimErrText(errSummary), ackStatus)
	return err
}

// ResetUnackedFollowTask clears local processed state only when no follow ack outbox message exists.
func (s *Store) ResetUnackedFollowTask(ctx context.Context, followRunID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE follow_tasks ft
		SET status = 'pending', processed_at = NULL, result_item_key = '', error_summary = '', updated_at = now()
		WHERE ft.follow_run_id = $1
			AND ft.ack_status NOT IN ('acked', 'queued', 'sending')
			AND NOT EXISTS (SELECT 1 FROM outbox_messages o WHERE o.kind = 'follow_ack' AND o.payload->>'follow_run_id' = ft.follow_run_id)`, followRunID)
	return err
}

func (s *Store) SetFollowTaskAckStatus(ctx context.Context, followRunID, ackStatus string) error {
	_, err := s.pool.Exec(ctx, `UPDATE follow_tasks SET ack_status = $2, updated_at = now() WHERE follow_run_id = $1`, followRunID, ackStatus)
	return err
}

func (s *Store) FollowStats(ctx context.Context, dayStart, dayEnd time.Time) (model.FollowStats, error) {
	var st model.FollowStats
	err := s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE status = 'pending' AND processed_at IS NULL),
			count(*) FILTER (WHERE mode = 'continuous'),
			count(*) FILTER (WHERE status = 'completed' AND processed_at >= $1 AND processed_at < $2),
			count(*) FILTER (WHERE status = 'failed'),
			count(*) FILTER (WHERE ack_status = 'failed')
		FROM follow_tasks`, dayStart, dayEnd).Scan(&st.Total, &st.Pending, &st.Continuous, &st.NewToday, &st.Failed, &st.AckFailed)
	return st, err
}

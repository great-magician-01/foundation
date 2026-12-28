package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var ErrNotFound = errors.New("not found")

const runColumns = `id::text, to_char(edition_date, 'YYYY-MM-DD'), trigger, status, current_stage, generation_id::text,
	failure_summary, started_at, finished_at, created_at, updated_at`

func scanRun(row pgx.Row) (model.DailyRun, error) {
	var r model.DailyRun
	var started, finished pgtype.Timestamptz
	err := row.Scan(&r.ID, &r.EditionDate, &r.Trigger, &r.Status, &r.CurrentStage, &r.GenerationID, &r.FailureSummary, &started, &finished, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return r, err
	}
	r.StartedAt = timePtr(started)
	r.FinishedAt = timePtr(finished)
	return r, nil
}

func (s *Store) CreateRun(ctx context.Context, r model.DailyRun) (model.DailyRun, error) {
	row := s.pool.QueryRow(ctx, `
		INSERT INTO daily_runs (id, edition_date, trigger, status, generation_id)
		VALUES ($1, $2::date, $3, $4, $5)
		RETURNING `+runColumns, r.ID, r.EditionDate, r.Trigger, model.RunPending, r.GenerationID)
	return scanRun(row)
}

func (s *Store) GetActiveRun(ctx context.Context) (*model.DailyRun, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, `SELECT `+runColumns+` FROM daily_runs WHERE status IN ('pending', 'running') ORDER BY created_at LIMIT 1`))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) GetRun(ctx context.Context, id string) (*model.DailyRun, error) {
	r, err := scanRun(s.pool.QueryRow(ctx, `SELECT `+runColumns+` FROM daily_runs WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) ListRunsToResume(ctx context.Context) ([]model.DailyRun, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+runColumns+` FROM daily_runs WHERE status IN ('pending', 'running') ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.DailyRun{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetLatestRunForEditionDate(ctx context.Context, editionDate string) (*model.RunSummary, error) {
	sums, err := s.queryRunSummaries(ctx, `WHERE r.edition_date = $1::date`, 1, editionDate)
	if err != nil || len(sums) == 0 {
		return nil, err
	}
	return &sums[0], nil
}

func (s *Store) ListRuns(ctx context.Context, limit int) ([]model.RunSummary, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	return s.queryRunSummaries(ctx, "", limit)
}

func (s *Store) queryRunSummaries(ctx context.Context, whereClause string, limit int, filterArgs ...any) ([]model.RunSummary, error) {
	queryArgs := append([]any{}, filterArgs...)
	queryArgs = append(queryArgs, limit)
	limitPlaceholder := fmt.Sprintf("$%d", len(queryArgs))
	rows, err := s.pool.Query(ctx, `
		SELECT r.id::text, to_char(r.edition_date, 'YYYY-MM-DD'), r.trigger, r.status, r.current_stage, r.generation_id::text,
			r.failure_summary, r.started_at, r.finished_at, r.created_at, r.updated_at,
			COALESCE((SELECT count(*) FROM edition_items ei WHERE ei.version_id = r.generation_id), 0)::int,
			COALESCE((SELECT count(*) FROM edition_item_sources eis JOIN edition_items ei ON ei.id = eis.item_id WHERE ei.version_id = r.generation_id), 0)::int,
			COALESCE((SELECT count(*) FROM edition_items ei WHERE ei.version_id = r.generation_id AND ei.follow_run_id <> ''), 0)::int,
			COALESCE((SELECT CASE WHEN bool_or(o.status = 'failed') THEN 'failed' WHEN bool_or(o.status IN ('pending', 'sending')) THEN 'pending' WHEN bool_or(o.status = 'sent') THEN 'sent' ELSE 'draft' END
				FROM outbox_messages o WHERE o.aggregate_id = r.generation_id::text), 'draft')
		FROM daily_runs r `+whereClause+` ORDER BY r.created_at DESC LIMIT `+limitPlaceholder, queryArgs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.RunSummary{}
	for rows.Next() {
		var r model.RunSummary
		var started, finished pgtype.Timestamptz
		if err := rows.Scan(&r.ID, &r.EditionDate, &r.Trigger, &r.Status, &r.CurrentStage, &r.GenerationID, &r.FailureSummary, &started, &finished, &r.CreatedAt, &r.UpdatedAt, &r.ItemCount, &r.SourceCount, &r.FollowCount, &r.SyncStatus); err != nil {
			return nil, err
		}
		r.StartedAt = timePtr(started)
		r.FinishedAt = timePtr(finished)
		if r.StartedAt != nil {
			end := time.Now()
			if r.FinishedAt != nil {
				end = *r.FinishedAt
			}
			r.DurationSeconds = end.Sub(*r.StartedAt).Seconds()
			if r.DurationSeconds < 0 {
				r.DurationSeconds = 0
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) MarkRunRunning(ctx context.Context, id string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE daily_runs SET status = 'running', current_stage = '', started_at = COALESCE(started_at, now()), finished_at = NULL, updated_at = now() WHERE id = $1::uuid`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RequeueFailedRun atomically requeues a failed run that never persisted an edition version so
// completed stages, candidates, fetched bodies and successful sections can be reused.
func (s *Store) RequeueFailedRun(ctx context.Context, editionDate string) (*model.DailyRun, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	r, err := scanRun(tx.QueryRow(ctx, `
		UPDATE daily_runs
		SET status = 'pending', finished_at = NULL, failure_summary = '', updated_at = now()
		WHERE id = (
			SELECT dr.id FROM daily_runs dr
			WHERE dr.edition_date = $1::date AND dr.status = 'failed'
				AND NOT EXISTS (SELECT 1 FROM edition_versions ev WHERE ev.id = dr.generation_id)
			ORDER BY dr.created_at DESC LIMIT 1
		)
		AND status = 'failed'
		RETURNING `+runColumns, editionDate))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE run_stages SET status = 'pending', finished_at = NULL, error_summary = '', updated_at = now() WHERE run_id = $1::uuid AND status = 'running'`, r.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_stages SET status = 'pending', finished_at = NULL, error_summary = '', updated_at = now()
		WHERE run_id = $1::uuid AND stage = 'generate'
			AND EXISTS (SELECT 1 FROM run_sections WHERE run_id = $1::uuid AND status = 'failed')`, r.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_stages SET status = 'pending', finished_at = NULL, error_summary = '', updated_at = now()
		WHERE run_id = $1::uuid AND stage = 'fetch' AND status <> 'pending'`, r.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_stages SET status = 'pending', finished_at = NULL, error_summary = '', updated_at = now()
		WHERE run_id = $1::uuid AND stage = 'save' AND status = 'completed'`, r.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE run_stages SET status = 'pending', finished_at = NULL, error_summary = '', updated_at = now()
		WHERE run_id = $1::uuid AND stage = 'search' AND status = 'completed'
			AND EXISTS (SELECT 1 FROM run_queries WHERE run_id = $1::uuid AND status = 'failed')`, r.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM run_search_scopes rs
		WHERE rs.run_id = $1::uuid AND NOT EXISTS (
			SELECT 1 FROM run_candidates c
			WHERE c.run_id = rs.run_id AND c.section_kind = rs.section_kind AND c.follow_run_id = rs.follow_run_id
		)`, r.ID); err != nil {
		return nil, err
	}
	// Failed follow results that were never queued for ack may be regenerated without repeating search/fetch.
	if _, err := tx.Exec(ctx, `
		DELETE FROM run_sections rs
		WHERE rs.run_id = $1::uuid AND rs.kind = 'follow_up' AND rs.status = 'failed'
			AND EXISTS (
				SELECT 1 FROM follow_tasks ft
				WHERE ft.follow_run_id = rs.follow_run_id
					AND ft.ack_status NOT IN ('acked', 'queued', 'sending')
					AND NOT EXISTS (SELECT 1 FROM outbox_messages o WHERE o.kind = 'follow_ack' AND o.payload->>'follow_run_id' = ft.follow_run_id)
			)`, r.ID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE follow_tasks ft
		SET status = 'pending', processed_at = NULL, result_item_key = '', error_summary = '', ack_status = 'pending', updated_at = now()
		WHERE (ft.pulled_run_id = $1::uuid OR ft.follow_run_id IN (SELECT follow_run_id FROM run_follow_tasks WHERE run_id = $1::uuid))
			AND ft.status = 'failed'
			AND ft.ack_status NOT IN ('acked', 'queued', 'sending')
			AND NOT EXISTS (SELECT 1 FROM outbox_messages o WHERE o.kind = 'follow_ack' AND o.payload->>'follow_run_id' = ft.follow_run_id)`, r.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Store) SetRunCurrentStage(ctx context.Context, id, stage string) error {
	_, err := s.pool.Exec(ctx, `UPDATE daily_runs SET current_stage = $2, updated_at = now() WHERE id = $1::uuid`, id, stage)
	return err
}

func (s *Store) FinishRun(ctx context.Context, id, status, failureSummary string) error {
	_, err := s.pool.Exec(ctx, `UPDATE daily_runs SET status = $2, failure_summary = $3, finished_at = now(), current_stage = '', updated_at = now() WHERE id = $1::uuid`, id, status, textclean.TruncateRunes(failureSummary, 2000))
	return err
}

func (s *Store) SaveRunPlan(ctx context.Context, runID string, plan any) error {
	_, err := s.pool.Exec(ctx, `UPDATE daily_runs SET plan = $2, updated_at = now() WHERE id = $1::uuid`, runID, marshalJSON(plan))
	return err
}

func (s *Store) GetRawRunPlan(ctx context.Context, runID string) ([]byte, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT plan FROM daily_runs WHERE id = $1::uuid`, runID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return raw, err
}

func (s *Store) StartStage(ctx context.Context, runID, stage string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO run_stages (run_id, stage, status, started_at, updated_at)
		VALUES ($1::uuid, $2, 'running', now(), now())
		ON CONFLICT (run_id, stage) DO UPDATE SET status = 'running', started_at = COALESCE(run_stages.started_at, now()), finished_at = NULL, error_summary = '', updated_at = now()`, runID, stage)
	return err
}

func (s *Store) GetStageStatus(ctx context.Context, runID, stage string) (string, bool, error) {
	var status string
	err := s.pool.QueryRow(ctx, `SELECT status FROM run_stages WHERE run_id = $1::uuid AND stage = $2`, runID, stage).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return status, true, nil
}

func (s *Store) CompleteStage(ctx context.Context, runID, stage string, summary any) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO run_stages (run_id, stage, status, started_at, finished_at, summary, error_summary, updated_at)
		VALUES ($1::uuid, $2, 'completed', now(), now(), $3, '', now())
		ON CONFLICT (run_id, stage) DO UPDATE SET status = 'completed', finished_at = now(), summary = EXCLUDED.summary, error_summary = '', updated_at = now()`, runID, stage, marshalJSON(summary))
	return err
}

func (s *Store) FailStage(ctx context.Context, runID, stage, errSummary string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO run_stages (run_id, stage, status, started_at, finished_at, error_summary, updated_at)
		VALUES ($1::uuid, $2, 'failed', now(), now(), $3, now())
		ON CONFLICT (run_id, stage) DO UPDATE SET status = 'failed', finished_at = now(), error_summary = EXCLUDED.error_summary, updated_at = now()`, runID, stage, trimErrText(errSummary))
	return err
}

func (s *Store) GetRunStages(ctx context.Context, runID string) ([]model.RunStage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT run_id::text, stage, status, started_at, finished_at, summary, error_summary
		FROM run_stages WHERE run_id = $1::uuid
		ORDER BY array_position(ARRAY['pull_followups','plan','search','fetch','generate','save']::text[], stage)`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.RunStage{}
	for rows.Next() {
		var st model.RunStage
		var started, finished pgtype.Timestamptz
		var summary []byte
		if err := rows.Scan(&st.RunID, &st.Stage, &st.Status, &started, &finished, &summary, &st.ErrorSummary); err != nil {
			return nil, err
		}
		st.StartedAt = timePtr(started)
		st.FinishedAt = timePtr(finished)
		st.Summary = summary
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) LogRun(ctx context.Context, runID, level, message string, fields map[string]any) error {
	b, _ := json.Marshal(fields)
	b = textclean.JSONB(b)
	_, err := s.pool.Exec(ctx, `INSERT INTO run_logs (run_id, level, message, fields) VALUES (NULLIF($1, '')::uuid, $2, $3, $4)`, runID, level, textclean.TruncateRunes(message, 4000), b)
	return err
}

func (s *Store) ListRunLogs(ctx context.Context, runID string, limit int) ([]model.RunLog, error) {
	if limit < 1 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, run_id::text, level, message, fields, created_at FROM (
			SELECT id, run_id, level, message, fields, created_at FROM run_logs WHERE run_id = $1::uuid ORDER BY id DESC LIMIT $2
		) t ORDER BY id`, runID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.RunLog{}
	for rows.Next() {
		var l model.RunLog
		var fields []byte
		if err := rows.Scan(&l.ID, &l.RunID, &l.Level, &l.Message, &fields, &l.CreatedAt); err != nil {
			return nil, err
		}
		l.Fields = fields
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) EditionDatesWithRuns(ctx context.Context, fromDate, toDate string) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT to_char(edition_date, 'YYYY-MM-DD') FROM daily_runs WHERE edition_date BETWEEN $1::date AND $2::date`, fromDate, toDate)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			return nil, err
		}
		out[d] = true
	}
	return out, rows.Err()
}

func (s *Store) LastCompletedEditionDate(ctx context.Context) (*string, error) {
	var d pgtype.Text
	err := s.pool.QueryRow(ctx, `SELECT to_char(max(edition_date), 'YYYY-MM-DD') FROM daily_runs WHERE status IN ('succeeded', 'partial')`).Scan(&d)
	if err != nil {
		return nil, err
	}
	if !d.Valid || d.String == "" {
		return nil, nil
	}
	v := d.String
	return &v, nil
}

func (s *Store) UpdateRunLogTest(ctx context.Context, runID string, t time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE run_logs SET created_at = $2 WHERE run_id = $1::uuid`, runID, t)
	return err
}

package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/great-magician-01/foundation/internal/model"
)

const runAdvisoryLockKey int64 = 7453010377660182081

var ErrLockBusy = errors.New("another daily run is executing")

type RunLock struct {
	conn *pgxpool.Conn
}

func (s *Store) TryAcquireRunLock(ctx context.Context) (*RunLock, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	var acquired bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, runAdvisoryLockKey).Scan(&acquired); err != nil {
		conn.Release()
		return nil, err
	}
	if !acquired {
		conn.Release()
		return nil, ErrLockBusy
	}
	return &RunLock{conn: conn}, nil
}

func (l *RunLock) Release(ctx context.Context) {
	if l == nil || l.conn == nil {
		return
	}
	_, _ = l.conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, runAdvisoryLockKey)
	l.conn.Release()
}

func (s *Store) RecentEventTitles(ctx context.Context, kind string, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		limit = 30
	}
	rows, err := s.pool.Query(ctx, `
		SELECT title FROM (
			SELECT ei.title AS title, MAX(ev.created_at) AS latest_at
			FROM edition_items ei
			JOIN edition_sections es ON es.id = ei.section_id
			JOIN edition_versions ev ON ev.id = ei.version_id
			WHERE es.kind = $1 AND ev.status IN ('published', 'draft', 'partial')
			GROUP BY ei.title
		) recent
		ORDER BY latest_at DESC, title
		LIMIT $2`, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var title string
		if err := rows.Scan(&title); err != nil {
			return nil, err
		}
		out = append(out, title)
	}
	return out, rows.Err()
}

func (s *Store) RecentEventRefs(ctx context.Context, kind string, limit int) ([]model.RecentEventRef, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `
		SELECT title, event_key FROM (
			SELECT ei.title AS title, MAX(ei.event_key) AS event_key, MAX(ev.created_at) AS latest_at
			FROM edition_items ei
			JOIN edition_sections es ON es.id = ei.section_id
			JOIN edition_versions ev ON ev.id = ei.version_id
			WHERE es.kind = $1 AND ev.status IN ('published', 'draft', 'partial')
			GROUP BY ei.title
		) recent
		ORDER BY latest_at DESC, title
		LIMIT $2`, kind, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.RecentEventRef{}
	for rows.Next() {
		var r model.RecentEventRef
		if err := rows.Scan(&r.Title, &r.EventKey); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetScopeSearchStats(ctx context.Context, runID string) (map[string]model.ScopeSearchStat, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT q.section_kind || '|' || q.follow_run_id,
			count(*) FILTER (WHERE q.status = 'completed')::int,
			count(*) FILTER (WHERE q.status = 'failed')::int,
			COALESCE((SELECT count(*) FROM run_candidates c WHERE c.run_id = q.run_id AND c.section_kind = q.section_kind AND c.follow_run_id = q.follow_run_id), 0)::int,
			COALESCE((SELECT q2.error_summary FROM run_queries q2 WHERE q2.run_id = q.run_id AND q2.section_kind = q.section_kind AND q2.follow_run_id = q.follow_run_id AND q2.status = 'failed' ORDER BY q2.completed_at DESC LIMIT 1), '')
		FROM run_queries q WHERE q.run_id = $1::uuid
		GROUP BY q.run_id, q.section_kind, q.follow_run_id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]model.ScopeSearchStat{}
	for rows.Next() {
		var key string
		var st model.ScopeSearchStat
		if err := rows.Scan(&key, &st.Completed, &st.Failed, &st.Candidates, &st.LastError); err != nil {
			return nil, err
		}
		out[key] = st
	}
	return out, rows.Err()
}

func (s *Store) GetRunByGeneration(ctx context.Context, generationID string) (*string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `SELECT id::text FROM daily_runs WHERE generation_id = $1::uuid`, generationID).Scan(&id)
	if err != nil {
		return nil, err
	}
	return &id, nil
}

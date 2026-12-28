package store

import (
	"context"
	"encoding/json"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
)

func (s *Store) GetRunSearchScopes(ctx context.Context, runID string) (map[string]model.RunSearchScope, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT run_id::text, scope_key, section_kind, follow_run_id, status, summary, started_at, updated_at
		FROM run_search_scopes WHERE run_id = $1::uuid`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]model.RunSearchScope{}
	for rows.Next() {
		var sc model.RunSearchScope
		var summary []byte
		if err := rows.Scan(&sc.RunID, &sc.ScopeKey, &sc.SectionKind, &sc.FollowRunID, &sc.Status, &summary, &sc.StartedAt, &sc.UpdatedAt); err != nil {
			return nil, err
		}
		sc.Summary = json.RawMessage(summary)
		out[sc.ScopeKey] = sc
	}
	return out, rows.Err()
}

func (s *Store) CompleteRunSearchScope(ctx context.Context, scope model.RunSearchScope) error {
	summary := scope.Summary
	if len(summary) == 0 {
		summary = json.RawMessage("{}")
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO run_search_scopes (run_id, scope_key, section_kind, follow_run_id, status, summary, started_at, updated_at)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, now(), now())
		ON CONFLICT (run_id, scope_key) DO UPDATE SET
			status = EXCLUDED.status, summary = EXCLUDED.summary, updated_at = now()`,
		scope.RunID, textclean.Clean(scope.ScopeKey), textclean.Clean(scope.SectionKind), textclean.Clean(scope.FollowRunID), textclean.Clean(scope.Status), textclean.JSONB(summary))
	return err
}

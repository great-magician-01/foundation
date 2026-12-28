package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
)

func (s *Store) UpsertProviderUsage(ctx context.Context, u model.ProviderUsage) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO provider_usage (provider, plan, used, limit_value, remaining, raw, checked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (provider) DO UPDATE SET plan = EXCLUDED.plan, used = EXCLUDED.used, limit_value = EXCLUDED.limit_value,
			remaining = EXCLUDED.remaining, raw = EXCLUDED.raw, checked_at = EXCLUDED.checked_at`, textclean.Clean(u.Provider), textclean.Clean(u.Plan), u.Used, u.Limit, u.Remaining, textclean.JSONB(u.Raw), u.CheckedAt)
	if err != nil {
		return fmt.Errorf("upsert provider usage: %w", err)
	}
	return nil
}

func (s *Store) ListProviderUsage(ctx context.Context) ([]model.ProviderUsage, error) {
	rows, err := s.pool.Query(ctx, `SELECT provider, plan, used, limit_value, remaining, raw, checked_at FROM provider_usage ORDER BY provider`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ProviderUsage{}
	for rows.Next() {
		var u model.ProviderUsage
		var raw []byte
		if err := rows.Scan(&u.Provider, &u.Plan, &u.Used, &u.Limit, &u.Remaining, &raw, &u.CheckedAt); err != nil {
			return nil, err
		}
		u.Raw = raw
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) InsertProviderCall(ctx context.Context, call model.ProviderCall) error {
	if call.ID == "" {
		call.ID = uuid.NewString()
	}
	if call.CreatedAt.IsZero() {
		call.CreatedAt = time.Now()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO provider_calls (id, run_id, provider, operation, model, request_payload, response_payload, http_status, success, units, error_code, error_message, latency_ms, created_at)
		VALUES ($1, NULLIF($2, '')::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`, call.ID, call.RunID, textclean.Clean(call.Provider), textclean.Clean(call.Operation), textclean.Clean(call.Model), textclean.JSONB(call.RequestPayload), textclean.JSONB(call.ResponsePayload), call.HTTPStatus, call.Success, call.Units, textclean.Clean(call.ErrorCode), trimErrText(call.ErrorMessage), call.LatencyMs, call.CreatedAt)
	if err != nil {
		return fmt.Errorf("insert provider call: %w", err)
	}
	return nil
}

func trimErrText(s string) string {
	return textclean.TruncateBytes(s, 1000)
}

func marshalJSON(v any) []byte {
	if v == nil {
		return []byte("{}")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return textclean.JSONB(b)
}

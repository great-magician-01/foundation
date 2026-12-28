package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var ErrOutboxClaimLost = errors.New("outbox claim lost")

func (s *Store) RecoverOutbox(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `UPDATE outbox_messages SET status = 'pending', next_attempt_at = now(), updated_at = now() WHERE status = 'sending'`)
	return err
}

// RecoverStaleOutbox returns only 'sending' messages older than cutoff to pending so live leases are untouched.
func (s *Store) RecoverStaleOutbox(ctx context.Context, cutoff time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE outbox_messages SET status = 'pending', next_attempt_at = now(), updated_at = now() WHERE status = 'sending' AND updated_at < $1`, cutoff)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ReleaseOutboxMessages returns unprocessed claimed messages back to pending with a short delay.
func (s *Store) ReleaseOutboxMessages(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE outbox_messages SET status = 'pending', next_attempt_at = now() + interval '5 seconds', updated_at = now() WHERE id = ANY($1::uuid[]) AND status = 'sending'`, ids)
	return err
}

func (s *Store) ClaimOutbox(ctx context.Context, limit int) ([]model.OutboxMessage, error) {
	if limit < 1 || limit > 50 {
		limit = 10
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `
		SELECT id::text, kind, aggregate_id, dedupe_key, payload, status, attempts, next_attempt_at, last_error, created_at, updated_at, sent_at
		FROM outbox_messages WHERE status = 'pending' AND next_attempt_at <= now()
		ORDER BY created_at, id LIMIT $1 FOR UPDATE SKIP LOCKED`, limit)
	if err != nil {
		return nil, err
	}
	msgs := []model.OutboxMessage{}
	for rows.Next() {
		var m model.OutboxMessage
		var payload []byte
		var sent pgtype.Timestamptz
		if err := rows.Scan(&m.ID, &m.Kind, &m.AggregateID, &m.DedupeKey, &payload, &m.Status, &m.Attempts, &m.NextAttemptAt, &m.LastError, &m.CreatedAt, &m.UpdatedAt, &sent); err != nil {
			rows.Close()
			return nil, err
		}
		m.Payload = payload
		m.SentAt = timePtr(sent)
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	for i := range msgs {
		if _, err := tx.Exec(ctx, `UPDATE outbox_messages SET status = 'sending', attempts = attempts + 1, updated_at = now() WHERE id = $1::uuid`, msgs[i].ID); err != nil {
			return nil, err
		}
		msgs[i].Status = model.OutboxSending
		msgs[i].Attempts++
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return msgs, nil
}

func (s *Store) lockOutboxClaimTx(ctx context.Context, tx pgx.Tx, msg model.OutboxMessage) error {
	var status string
	var attempts int
	err := tx.QueryRow(ctx, `SELECT status, attempts FROM outbox_messages WHERE id = $1::uuid FOR UPDATE`, msg.ID).Scan(&status, &attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrOutboxClaimLost
	}
	if err != nil {
		return err
	}
	if status != model.OutboxSending || attempts != msg.Attempts {
		return ErrOutboxClaimLost
	}
	return nil
}

func (s *Store) finishOutboxTx(ctx context.Context, tx pgx.Tx, id, status, lastErr string) error {
	tag, err := tx.Exec(ctx, `
		UPDATE outbox_messages
		SET status = $2, sent_at = CASE WHEN $2 = 'sent' THEN COALESCE(sent_at, now()) ELSE NULL END, last_error = $3, updated_at = now()
		WHERE id = $1::uuid`, id, status, trimErrText(lastErr))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrOutboxClaimLost
	}
	return nil
}

func isPublishSupersededSQL() string {
	return `SELECT EXISTS (
		SELECT 1 FROM edition_versions v
		JOIN editions e ON e.id = v.edition_id
		JOIN edition_versions cur ON cur.id = e.current_version_id
		WHERE v.id = $1::uuid AND cur.version_no >= v.version_no
	)`
}

func (s *Store) ShouldSkipOutbox(ctx context.Context, msg model.OutboxMessage) (bool, error) {
	if msg.Kind != model.OutboxEditionPublish {
		return false, nil
	}
	var p model.EditionPublishPayload
	if err := json.Unmarshal(msg.Payload, &p); err != nil {
		return false, fmt.Errorf("decode publish payload: %w", err)
	}
	var skip bool
	if err := s.pool.QueryRow(ctx, isPublishSupersededSQL(), p.GenerationID).Scan(&skip); err != nil {
		return false, err
	}
	return skip, nil
}

func (s *Store) MarkOutboxSkipped(ctx context.Context, msg model.OutboxMessage) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE outbox_messages SET status = 'skipped', last_error = 'superseded by newer published version', updated_at = now()
		WHERE id = $1::uuid AND status = 'sending' AND attempts = $2`, msg.ID, msg.Attempts)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrOutboxClaimLost
	}
	return nil
}

func (s *Store) MarkOutboxSent(ctx context.Context, msg model.OutboxMessage) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.lockOutboxClaimTx(ctx, tx, msg); err != nil {
		return err
	}

	finalStatus, lastErr := model.OutboxSent, ""
	switch msg.Kind {
	case model.OutboxEditionUpload:
		var p model.EditionPayload
		if err := json.Unmarshal(msg.Payload, &p); err != nil {
			return fmt.Errorf("decode upload payload: %w", err)
		}
		pub, err := buildPublishPayloadTx(ctx, tx, p.GenerationID)
		if err != nil {
			return err
		}
		pubBytes := marshalJSON(pub)
		var superseded bool
		if err := tx.QueryRow(ctx, isPublishSupersededSQL(), p.GenerationID).Scan(&superseded); err != nil {
			return err
		}
		pubStatus := model.OutboxPending
		if superseded {
			pubStatus = model.OutboxSkipped
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO outbox_messages (id, kind, aggregate_id, dedupe_key, payload, status, next_attempt_at)
			VALUES ($1, 'edition_publish', $2, $3, $4, $5, now()) ON CONFLICT (dedupe_key) DO NOTHING`, uuid.NewString(), p.GenerationID, "publish:"+p.GenerationID, pubBytes, pubStatus); err != nil {
			return fmt.Errorf("enqueue publish: %w", err)
		}
	case model.OutboxEditionPublish:
		var p model.EditionPublishPayload
		if err := json.Unmarshal(msg.Payload, &p); err != nil {
			return fmt.Errorf("decode publish payload: %w", err)
		}
		var editionID string
		if err := tx.QueryRow(ctx, `SELECT edition_id::text FROM edition_versions WHERE id = $1::uuid`, p.GenerationID).Scan(&editionID); err != nil {
			return err
		}
		// Lock the edition row so concurrent publish completions serialize without aggregate FOR UPDATE.
		var lockedID string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM editions WHERE id = $1::uuid FOR UPDATE`, editionID).Scan(&lockedID); err != nil {
			return err
		}
		var maxPublishedVer, targetVer int64
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(MAX(version_no) FILTER (WHERE status = 'published'), 0), COALESCE(MAX(version_no) FILTER (WHERE id = $1::uuid), 0)
			FROM edition_versions WHERE edition_id = $2::uuid`, p.GenerationID, editionID).Scan(&maxPublishedVer, &targetVer); err != nil {
			return err
		}
		if targetVer == 0 || targetVer <= maxPublishedVer {
			finalStatus, lastErr = model.OutboxSkipped, "superseded by newer published version"
			break
		}
		if _, err := tx.Exec(ctx, `UPDATE edition_versions SET status = 'published', published_at = COALESCE(published_at, now()), updated_at = now() WHERE id = $1::uuid`, p.GenerationID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE editions SET current_version_id = $1::uuid, updated_at = now() WHERE id = (SELECT edition_id FROM edition_versions WHERE id = $1::uuid)`, p.GenerationID); err != nil {
			return err
		}
		for _, fr := range p.FollowResults {
			if fr.FollowRunID == "" {
				continue
			}
			fr.GenerationID = p.GenerationID
			fr.EditionDate = p.EditionDate
			ackBytes := marshalJSON(fr)
			dedupe := fmt.Sprintf("ack:%s:%s:%s", p.GenerationID, fr.FollowRunID, fr.Status)
			if _, err := tx.Exec(ctx, `
				INSERT INTO outbox_messages (id, kind, aggregate_id, dedupe_key, payload, status, next_attempt_at)
				VALUES ($1, 'follow_ack', $2, $3, $4, 'pending', now()) ON CONFLICT (dedupe_key) DO NOTHING`, uuid.NewString(), p.GenerationID, dedupe, ackBytes); err != nil {
				return fmt.Errorf("enqueue follow ack: %w", err)
			}
			if _, err := tx.Exec(ctx, `UPDATE follow_tasks SET ack_status = 'queued', updated_at = now() WHERE follow_run_id = $1 AND ack_status <> 'acked'`, fr.FollowRunID); err != nil {
				return err
			}
		}
	case model.OutboxFollowAck:
		var fr model.FollowResult
		if err := json.Unmarshal(msg.Payload, &fr); err != nil {
			return fmt.Errorf("decode follow ack payload: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE follow_tasks SET ack_status = 'acked', updated_at = now() WHERE follow_run_id = $1`, fr.FollowRunID); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown outbox kind %q", msg.Kind)
	}
	if err := s.finishOutboxTx(ctx, tx, msg.ID, finalStatus, lastErr); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func buildPublishPayloadTx(ctx context.Context, tx pgx.Tx, generationID string) (model.EditionPublishPayload, error) {
	var out model.EditionPublishPayload
	out.GenerationID = generationID
	var runID string
	err := tx.QueryRow(ctx, `SELECT id::text, to_char(edition_date, 'YYYY-MM-DD') FROM daily_runs WHERE generation_id = $1::uuid`, generationID).Scan(&runID, &out.EditionDate)
	if err != nil {
		if err == pgx.ErrNoRows {
			return out, nil
		}
		return out, err
	}
	rows, err := tx.Query(ctx, `
		SELECT ft.follow_run_id, ft.status, ft.error_summary,
			COALESCE(NULLIF(ft.result_item_key, ''),
				(SELECT ei.client_item_key FROM edition_items ei WHERE ei.version_id = $1::uuid AND ei.follow_run_id = ft.follow_run_id ORDER BY ei.sort_order LIMIT 1), '')
		FROM follow_tasks ft
		WHERE (ft.pulled_run_id = $2::uuid
			OR ft.follow_run_id IN (SELECT rft.follow_run_id FROM run_follow_tasks rft WHERE rft.run_id = $2::uuid)
			OR (ft.processed_at IS NOT NULL AND ft.status IN ('completed', 'no_update') AND EXISTS (
				SELECT 1 FROM edition_items ei2
				JOIN edition_versions ev2 ON ev2.id = ei2.version_id
				JOIN editions e2 ON e2.id = ev2.edition_id
				WHERE e2.edition_date = $3::date AND ei2.follow_run_id = ft.follow_run_id)))
			AND ft.ack_status <> 'acked'
		ORDER BY ft.pulled_at, ft.follow_run_id`, generationID, runID, out.EditionDate)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, status, errSummary, itemKey string
		if err := rows.Scan(&id, &status, &errSummary, &itemKey); err != nil {
			return out, err
		}
		fr := model.FollowResult{FollowRunID: id, GenerationID: generationID, EditionDate: out.EditionDate, ResultItemKey: itemKey}
		switch status {
		case model.FollowCompleted:
			if itemKey == "" {
				fr.Status = model.FollowFailed
				fr.ErrorSummary = "未生成关注结果条目"
			} else {
				fr.Status = model.FollowCompleted
			}
		case model.FollowNoUpdate:
			fr.Status = model.FollowNoUpdate
		case model.FollowFailed:
			fr.Status = model.FollowFailed
			fr.ErrorSummary = errSummary
			if fr.ErrorSummary == "" {
				fr.ErrorSummary = "关注任务执行失败"
			}
		default:
			fr.Status = model.FollowFailed
			fr.ErrorSummary = "关注任务未完成处理"
		}
		out.FollowResults = append(out.FollowResults, fr)
	}
	return out, rows.Err()
}

func (s *Store) MarkOutboxRetry(ctx context.Context, msg model.OutboxMessage, errSummary string, nextAttempt time.Time, permanent bool) error {
	status := model.OutboxPending
	if permanent {
		status = model.OutboxFailed
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE outbox_messages SET status = $2, next_attempt_at = $3, last_error = $4, updated_at = now() WHERE id = $1::uuid AND status = 'sending' AND attempts = $5`, msg.ID, status, nextAttempt, trimErrText(errSummary), msg.Attempts)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrOutboxClaimLost
	}
	if msg.Kind == model.OutboxFollowAck {
		var fr model.FollowResult
		if json.Unmarshal(msg.Payload, &fr) == nil && fr.FollowRunID != "" {
			ackStatus := "queued"
			if permanent {
				ackStatus = "failed"
			}
			if _, err := tx.Exec(ctx, `UPDATE follow_tasks SET ack_status = $2, updated_at = now() WHERE follow_run_id = $1 AND ack_status <> 'acked'`, fr.FollowRunID, ackStatus); err != nil {
				return err
			}
		}
	} else if permanent && (msg.Kind == model.OutboxEditionUpload || msg.Kind == model.OutboxEditionPublish) {
		if _, err := tx.Exec(ctx, `
			UPDATE follow_tasks ft SET ack_status = 'failed', updated_at = now()
			WHERE ft.ack_status NOT IN ('acked', 'failed') AND (
				ft.pulled_run_id IN (SELECT id FROM daily_runs WHERE generation_id::text = $1)
				OR ft.follow_run_id IN (SELECT rft.follow_run_id FROM run_follow_tasks rft JOIN daily_runs r ON r.id = rft.run_id WHERE r.generation_id::text = $1)
			)`, msg.AggregateID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) ResetFailedOutbox(ctx context.Context) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE outbox_messages SET status = 'pending', attempts = 0, next_attempt_at = now(), last_error = '', updated_at = now() WHERE status = 'failed'`)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE follow_tasks SET ack_status = 'queued', updated_at = now() WHERE ack_status = 'failed' AND follow_run_id IN (SELECT payload->>'follow_run_id' FROM outbox_messages WHERE kind = 'follow_ack' AND status = 'pending')`); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE follow_tasks ft SET ack_status = 'pending', updated_at = now()
		WHERE ft.ack_status = 'failed' AND (
			ft.pulled_run_id IN (SELECT id FROM daily_runs WHERE generation_id::text IN (SELECT aggregate_id FROM outbox_messages WHERE kind IN ('edition_upload', 'edition_publish') AND status = 'pending'))
			OR ft.follow_run_id IN (
				SELECT rft.follow_run_id FROM run_follow_tasks rft JOIN daily_runs r ON r.id = rft.run_id
				WHERE r.generation_id::text IN (SELECT aggregate_id FROM outbox_messages WHERE kind IN ('edition_upload', 'edition_publish') AND status = 'pending')
			)
		)`); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *Store) SyncStats(ctx context.Context) (model.SyncStats, error) {
	var st model.SyncStats
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status IN ('pending', 'sending'))::int, count(*) FILTER (WHERE status = 'sent')::int, count(*) FILTER (WHERE status = 'failed')::int FROM outbox_messages`).Scan(&st.Pending, &st.Sent, &st.Failed)
	return st, err
}

func (s *Store) ListSyncMessages(ctx context.Context, limit int) ([]model.OutboxMessage, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `SELECT id::text, kind, aggregate_id, dedupe_key, payload, status, attempts, next_attempt_at, last_error, created_at, updated_at, sent_at FROM outbox_messages ORDER BY created_at DESC, id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.OutboxMessage{}
	for rows.Next() {
		var m model.OutboxMessage
		var payload []byte
		var sent pgtype.Timestamptz
		if err := rows.Scan(&m.ID, &m.Kind, &m.AggregateID, &m.DedupeKey, &payload, &m.Status, &m.Attempts, &m.NextAttemptAt, &m.LastError, &m.CreatedAt, &m.UpdatedAt, &sent); err != nil {
			return nil, err
		}
		m.Payload = payload
		m.SentAt = timePtr(sent)
		out = append(out, m)
	}
	return out, rows.Err()
}

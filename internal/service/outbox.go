package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/great-magician-01/foundation/internal/cloud"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/store"
)

type OutboxWorker struct {
	store        *store.Store
	cloud        *cloud.Client
	logger       *slog.Logger
	pollEvery    time.Duration
	leaseTimeout time.Duration
}

func NewOutboxWorker(st *store.Store, cloudClient *cloud.Client, logger *slog.Logger, pollEvery time.Duration, sendTimeout ...time.Duration) *OutboxWorker {
	if pollEvery <= 0 {
		pollEvery = 5 * time.Second
	}
	leaseTimeout := 3 * time.Minute
	if len(sendTimeout) > 0 && sendTimeout[0] > 0 {
		leaseTimeout = 2*sendTimeout[0] + 30*time.Second
	}
	if leaseTimeout < time.Minute {
		leaseTimeout = time.Minute
	}
	return &OutboxWorker{store: st, cloud: cloudClient, logger: logger, pollEvery: pollEvery, leaseTimeout: leaseTimeout}
}

func (w *OutboxWorker) Run(ctx context.Context) {
	if _, err := w.store.RecoverStaleOutbox(ctx, time.Now().Add(-w.leaseTimeout)); err != nil && w.logger != nil {
		w.logger.Error("recover stale outbox failed", "error", err.Error())
	}
	ticker := time.NewTicker(w.pollEvery)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		n, err := w.ProcessOnce(ctx)
		if err != nil && ctx.Err() == nil && w.logger != nil {
			w.logger.Error("outbox worker failed", "error", err.Error())
		}
		if n > 0 && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (w *OutboxWorker) ProcessOnce(ctx context.Context) (int, error) {
	if w.cloud == nil || !w.cloud.Enabled() {
		return 0, nil
	}
	total := 0
	for {
		if _, err := w.store.RecoverStaleOutbox(ctx, time.Now().Add(-w.leaseTimeout)); err != nil {
			return total, err
		}
		msgs, err := w.store.ClaimOutbox(ctx, 10)
		if err != nil {
			return total, err
		}
		if len(msgs) == 0 {
			return total, nil
		}
		n, err := w.processBatch(ctx, msgs)
		total += n
		if err != nil {
			return total, err
		}
	}
}

func (w *OutboxWorker) processBatch(ctx context.Context, msgs []model.OutboxMessage) (int, error) {
	total := 0
	nextIdx := 0
	defer func() {
		if nextIdx >= len(msgs) {
			return
		}
		ids := make([]string, 0, len(msgs)-nextIdx)
		for _, m := range msgs[nextIdx:] {
			ids = append(ids, m.ID)
		}
		relCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if err := w.store.ReleaseOutboxMessages(relCtx, ids); err != nil && w.logger != nil {
			w.logger.Warn("release unprocessed outbox messages failed", "count", len(ids), "error", err.Error())
		}
	}()

	for nextIdx < len(msgs) {
		msg := msgs[nextIdx]
		if err := ctx.Err(); err != nil {
			return total, err
		}
		if msg.Kind == model.OutboxEditionPublish {
			skip, skipErr := w.store.ShouldSkipOutbox(ctx, msg)
			if skipErr != nil {
				return total, skipErr
			}
			if skip {
				if markErr := w.store.MarkOutboxSkipped(ctx, msg); markErr != nil {
					if errors.Is(markErr, store.ErrOutboxClaimLost) {
						nextIdx++
						continue
					}
					return total, markErr
				}
				nextIdx++
				total++
				continue
			}
		}
		sendErr := w.send(ctx, msg)
		if sendErr == nil {
			if markErr := w.store.MarkOutboxSent(ctx, msg); markErr != nil {
				if errors.Is(markErr, store.ErrOutboxClaimLost) {
					nextIdx++
					continue
				}
				return total, markErr
			}
			nextIdx++
			total++
			continue
		}
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		permanent := cloud.IsPermanent(sendErr) || isDecodeError(sendErr)
		next := time.Now().Add(outboxBackoff(msg.Attempts))
		if apiErr, ok := sendErr.(*cloud.Error); ok && apiErr.RetryAfter > 0 && !permanent {
			next = time.Now().Add(apiErr.RetryAfter)
		}
		if markErr := w.store.MarkOutboxRetry(ctx, msg, sendErr.Error(), next, permanent); markErr != nil {
			if errors.Is(markErr, store.ErrOutboxClaimLost) {
				nextIdx++
				continue
			}
			return total, markErr
		}
		nextIdx++
		total++
		if w.logger != nil {
			w.logger.Warn("cloud sync message failed", "message_id", msg.ID, "kind", msg.Kind, "permanent", permanent, "error", sendErr.Error())
		}
	}
	return total, nil
}

func (w *OutboxWorker) send(ctx context.Context, msg model.OutboxMessage) error {
	switch msg.Kind {
	case model.OutboxEditionUpload:
		var p model.EditionPayload
		if err := json.Unmarshal(msg.Payload, &p); err != nil {
			return fmt.Errorf("decode edition upload: %w", err)
		}
		return w.cloud.UploadEdition(ctx, p)
	case model.OutboxEditionPublish:
		var p model.EditionPublishPayload
		if err := json.Unmarshal(msg.Payload, &p); err != nil {
			return fmt.Errorf("decode edition publish: %w", err)
		}
		return w.cloud.PublishEdition(ctx, p)
	case model.OutboxFollowAck:
		var p model.FollowResult
		if err := json.Unmarshal(msg.Payload, &p); err != nil {
			return fmt.Errorf("decode follow ack: %w", err)
		}
		return w.cloud.AckFollowResult(ctx, p)
	default:
		return fmt.Errorf("unknown outbox kind %q", msg.Kind)
	}
}

func isDecodeError(err error) bool {
	var syntaxErr *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	return errors.As(err, &syntaxErr) || errors.As(err, &typeErr) || (err != nil && strings.HasPrefix(err.Error(), "decode "))
}

func outboxBackoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	if attempts > 8 {
		attempts = 8
	}
	d := 5 * time.Second * time.Duration(1<<(attempts-1))
	if d > 10*time.Minute {
		d = 10 * time.Minute
	}
	return d
}

func (w *OutboxWorker) RetryFailed(ctx context.Context) (int64, error) {
	return w.store.ResetFailedOutbox(ctx)
}

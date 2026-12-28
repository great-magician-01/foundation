package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func (s *Store) GetCompletedQueries(ctx context.Context, runID string) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT query_hash FROM run_queries WHERE run_id = $1::uuid AND status = 'completed'`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return nil, err
		}
		out[h] = true
	}
	return out, rows.Err()
}

func (s *Store) RecordQueryResult(ctx context.Context, runID, queryHash, sectionKind, followRunID, queryText, provider, status string, candidateCount int, errSummary string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO run_queries (run_id, query_hash, section_kind, follow_run_id, query_text, provider, status, candidate_count, error_summary, completed_at)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, now())
		ON CONFLICT (run_id, query_hash) DO UPDATE SET provider = EXCLUDED.provider, status = EXCLUDED.status,
			candidate_count = EXCLUDED.candidate_count, error_summary = EXCLUDED.error_summary, completed_at = now()`, runID, queryHash, textclean.Clean(sectionKind), textclean.Clean(followRunID), textclean.TruncateRunes(queryText, 2000), textclean.Clean(provider), status, candidateCount, trimErrText(errSummary))
	return err
}

func (s *Store) InsertCandidates(ctx context.Context, runID string, items []model.Candidate) (int, error) {
	if len(items) == 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	inserted := 0
	for _, c := range items {
		if c.ID == "" {
			c.ID = uuid.NewString()
		}
		url := textclean.Clean(c.URL)
		if url == "" {
			continue
		}
		rrf := c.RRFScore
		if rrf <= 0 {
			if c.Score != nil && *c.Score > 0 {
				rrf = *c.Score * 0.01
			} else {
				rrf = 0.001
			}
		}
		hits := c.HitCount
		if hits <= 0 {
			hits = 1
		}
		var isNew bool
		err = tx.QueryRow(ctx, `
			INSERT INTO run_candidates (id, run_id, section_kind, follow_run_id, query_hash, url, normalized_url, url_hash, title, snippet, summary, published_at, provider, score, authority, rrf_score, hit_count, raw)
			VALUES ($1, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
			ON CONFLICT (run_id, section_kind, follow_run_id, url_hash) DO UPDATE SET
				rrf_score = run_candidates.rrf_score + EXCLUDED.rrf_score,
				hit_count = run_candidates.hit_count + 1,
				score = CASE WHEN EXCLUDED.score IS NOT NULL AND (run_candidates.score IS NULL OR EXCLUDED.score > run_candidates.score) THEN EXCLUDED.score ELSE run_candidates.score END,
				summary = CASE WHEN length(EXCLUDED.summary) > length(run_candidates.summary) THEN EXCLUDED.summary ELSE run_candidates.summary END,
				snippet = CASE WHEN run_candidates.snippet = '' THEN EXCLUDED.snippet ELSE run_candidates.snippet END,
				published_at = COALESCE(run_candidates.published_at, EXCLUDED.published_at)
			RETURNING (xmax::text = '0')`, c.ID, runID, textclean.Clean(c.SectionKind), textclean.Clean(c.FollowRunID), c.QueryHash, url, textclean.Clean(c.NormalizedURL), c.URLHash, textclean.Clean(c.Title), textclean.Clean(c.Snippet), textclean.Clean(c.Summary), c.PublishedAt, textclean.Clean(c.Provider), c.Score, c.Authority, rrf, hits, textclean.JSONB(c.Raw)).Scan(&isNew)
		if err != nil {
			return 0, fmt.Errorf("insert candidate: %w", err)
		}
		if isNew {
			inserted++
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return inserted, nil
}

func (s *Store) ListCandidates(ctx context.Context, runID string) ([]model.Candidate, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, run_id::text, section_kind, follow_run_id, query_hash, url, normalized_url, url_hash, title, snippet, summary,
			published_at, provider, score, authority, rrf_score, hit_count, raw, fetch_selected, fetch_status, COALESCE(source_artifact_id::text, ''), created_at
		FROM run_candidates WHERE run_id = $1::uuid ORDER BY section_kind, follow_run_id, created_at, id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Candidate{}
	for rows.Next() {
		var c model.Candidate
		var published pgtype.Timestamptz
		var score pgtype.Float8
		var authority pgtype.Int4
		var raw []byte
		var artifactID string
		if err := rows.Scan(&c.ID, &c.RunID, &c.SectionKind, &c.FollowRunID, &c.QueryHash, &c.URL, &c.NormalizedURL, &c.URLHash, &c.Title, &c.Snippet, &c.Summary,
			&published, &c.Provider, &score, &authority, &c.RRFScore, &c.HitCount, &raw, &c.FetchSelected, &c.FetchStatus, &artifactID, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.PublishedAt = timePtr(published)
		if score.Valid {
			v := score.Float64
			c.Score = &v
		}
		if authority.Valid {
			v := int(authority.Int32)
			c.Authority = &v
		}
		c.Raw = raw
		if artifactID != "" {
			c.SourceArtifactID = &artifactID
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) MarkCandidatesSelected(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `UPDATE run_candidates SET fetch_selected = true, fetch_status = 'selected' WHERE id = ANY($1::uuid[]) AND fetch_status = 'pending'`, ids)
	return err
}

func (s *Store) SaveCandidateArtifact(ctx context.Context, candidateID string, artifact model.SourceArtifact, status string) error {
	if artifact.ID == "" {
		artifact.ID = uuid.NewString()
	}
	artifactStatus := contentStatusOr(status, artifact.FetchStatus)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var artifactID, effectiveStatus string
	err = tx.QueryRow(ctx, `
		INSERT INTO source_artifacts (id, normalized_url, url, url_hash, title, site_name, published_at, provider, content_markdown, summary, content_hash, fetch_status, raw_response, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, now())
		ON CONFLICT (url_hash, provider) DO UPDATE SET
			normalized_url = EXCLUDED.normalized_url, url = EXCLUDED.url,
			title = CASE WHEN EXCLUDED.title <> '' THEN EXCLUDED.title ELSE source_artifacts.title END,
			site_name = CASE WHEN EXCLUDED.site_name <> '' THEN EXCLUDED.site_name ELSE source_artifacts.site_name END,
			published_at = COALESCE(EXCLUDED.published_at, source_artifacts.published_at),
			content_markdown = CASE WHEN EXCLUDED.fetch_status = 'fetched' THEN EXCLUDED.content_markdown WHEN source_artifacts.fetch_status = 'fetched' THEN source_artifacts.content_markdown ELSE EXCLUDED.content_markdown END,
			summary = CASE WHEN EXCLUDED.summary <> '' THEN EXCLUDED.summary ELSE source_artifacts.summary END,
			content_hash = CASE WHEN source_artifacts.fetch_status = 'fetched' AND EXCLUDED.fetch_status <> 'fetched' THEN source_artifacts.content_hash ELSE COALESCE(NULLIF(EXCLUDED.content_hash, ''), source_artifacts.content_hash) END,
			fetch_status = CASE WHEN source_artifacts.fetch_status = 'fetched' AND EXCLUDED.fetch_status <> 'fetched' THEN 'fetched' ELSE EXCLUDED.fetch_status END,
			raw_response = CASE WHEN source_artifacts.fetch_status = 'fetched' AND EXCLUDED.fetch_status <> 'fetched' THEN source_artifacts.raw_response ELSE EXCLUDED.raw_response END,
			created_at = CASE WHEN source_artifacts.fetch_status = 'fetched' AND EXCLUDED.fetch_status <> 'fetched' THEN source_artifacts.created_at ELSE now() END
		RETURNING id::text, fetch_status`, artifact.ID, textclean.Clean(artifact.NormalizedURL), textclean.Clean(artifact.URL), artifact.URLHash, textclean.Clean(artifact.Title), textclean.Clean(artifact.SiteName), artifact.PublishedAt, textclean.Clean(artifact.Provider), textclean.Clean(artifact.ContentMarkdown), textclean.Clean(artifact.Summary), textclean.Clean(artifact.ContentHash), artifactStatus, textclean.JSONB(artifact.Raw)).Scan(&artifactID, &effectiveStatus)
	if err != nil {
		return fmt.Errorf("upsert source artifact: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE run_candidates SET fetch_status = $2, source_artifact_id = $3::uuid WHERE id = $1::uuid`, candidateID, effectiveStatus, artifactID); err != nil {
		return fmt.Errorf("update candidate artifact: %w", err)
	}
	return tx.Commit(ctx)
}

func contentStatusOr(status, fallback string) string {
	if status != "" {
		return status
	}
	return fallback
}

func (s *Store) GetRunSections(ctx context.Context, runID string) ([]model.RunSection, error) {
	rows, err := s.pool.Query(ctx, `SELECT run_id::text, section_key, kind, follow_run_id, status, payload, error_summary, updated_at FROM run_sections WHERE run_id = $1::uuid ORDER BY section_key`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.RunSection{}
	for rows.Next() {
		var rs model.RunSection
		var payload []byte
		if err := rows.Scan(&rs.RunID, &rs.SectionKey, &rs.Kind, &rs.FollowRunID, &rs.Status, &payload, &rs.ErrorSummary, &rs.UpdatedAt); err != nil {
			return nil, err
		}
		rs.Payload = payload
		out = append(out, rs)
	}
	return out, rows.Err()
}

func (s *Store) GetRunSection(ctx context.Context, runID, sectionKey string) (*model.RunSection, error) {
	var rs model.RunSection
	var payload []byte
	err := s.pool.QueryRow(ctx, `SELECT run_id::text, section_key, kind, follow_run_id, status, payload, error_summary, updated_at FROM run_sections WHERE run_id = $1::uuid AND section_key = $2`, runID, sectionKey).
		Scan(&rs.RunID, &rs.SectionKey, &rs.Kind, &rs.FollowRunID, &rs.Status, &payload, &rs.ErrorSummary, &rs.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rs.Payload = payload
	return &rs, nil
}

func (s *Store) SaveRunSection(ctx context.Context, rs model.RunSection) error {
	payload := rs.Payload
	if len(payload) == 0 {
		payload = []byte("{}")
	}
	payload = textclean.JSONB(payload)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO run_sections (run_id, section_key, kind, follow_run_id, status, payload, error_summary, updated_at)
		VALUES ($1::uuid, $2, $3, $4, $5, $6, $7, now())
		ON CONFLICT (run_id, section_key) DO UPDATE SET kind = EXCLUDED.kind, follow_run_id = EXCLUDED.follow_run_id,
			status = EXCLUDED.status, payload = EXCLUDED.payload, error_summary = EXCLUDED.error_summary, updated_at = now()`, rs.RunID, textclean.Clean(rs.SectionKey), textclean.Clean(rs.Kind), textclean.Clean(rs.FollowRunID), rs.Status, payload, trimErrText(rs.ErrorSummary)); err != nil {
		return err
	}
	// Keep follow_tasks.pulled_run_id pointing at the run that owns the current run_sections result.
	if rs.Kind == model.SectionFollow && rs.FollowRunID != "" {
		if _, err := tx.Exec(ctx, `UPDATE follow_tasks SET pulled_run_id = $2::uuid, updated_at = now() WHERE follow_run_id = $1`, textclean.Clean(rs.FollowRunID), rs.RunID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) SaveEditionDraft(ctx context.Context, run model.DailyRun, payload model.EditionPayload, contentHash string, enqueueCloud bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.saveEditionDraftTx(ctx, tx, run, payload, contentHash, enqueueCloud); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) saveEditionDraftTx(ctx context.Context, tx pgx.Tx, run model.DailyRun, payload model.EditionPayload, contentHash string, enqueueCloud bool) error {
	payload.GenerationID = run.GenerationID
	payload.EditionDate = run.EditionDate
	payload.SchemaVersion = 1
	versionStatus := "draft"
	hasReady, hasItems := false, false
	for si := range payload.Sections {
		sec := &payload.Sections[si]
		sec.Kind = textclean.Clean(sec.Kind)
		sec.BriefMarkdown = textclean.Clean(sec.BriefMarkdown)
		sec.ErrorSummary = textclean.TruncateRunes(sec.ErrorSummary, 1000)
		if sec.Items == nil {
			sec.Items = []model.GeneratedItem{}
		}
		for ii := range sec.Items {
			it := &sec.Items[ii]
			it.ClientItemKey = textclean.Clean(it.ClientItemKey)
			it.Title = textclean.Clean(it.Title)
			it.Summary = textclean.Clean(it.Summary)
			it.DetailMarkdown = textclean.Clean(it.DetailMarkdown)
			it.EventKey = textclean.Clean(it.EventKey)
			if it.FollowRunID != nil {
				v := textclean.Clean(*it.FollowRunID)
				it.FollowRunID = &v
			}
			for sj := range it.Sources {
				src := &it.Sources[sj]
				src.SourceKey = textclean.Clean(src.SourceKey)
				src.Title = textclean.Clean(src.Title)
				src.URL = textclean.Clean(src.URL)
				src.NormalizedURL = textclean.Clean(src.NormalizedURL)
				src.SiteName = textclean.Clean(src.SiteName)
				src.Provider = textclean.Clean(src.Provider)
			}
		}
		if sec.Status == model.SectionReady {
			hasReady = true
		}
		if len(sec.Items) > 0 {
			hasItems = true
		}
		if sec.Status != model.SectionReady {
			versionStatus = "partial"
		}
	}
	if !hasReady && !hasItems {
		versionStatus = "failed"
		enqueueCloud = false
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	payloadBytes = textclean.JSONB(payloadBytes)

	var editionID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO editions (id, edition_date) VALUES ($1, $2::date)
		ON CONFLICT (edition_date) DO UPDATE SET updated_at = now() RETURNING id::text`, uuid.NewString(), run.EditionDate).Scan(&editionID); err != nil {
		return fmt.Errorf("upsert edition: %w", err)
	}
	var versionNo int64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(version_no), 0) + 1 FROM edition_versions WHERE edition_id = $1::uuid`, editionID).Scan(&versionNo); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		INSERT INTO edition_versions (id, edition_id, status, schema_version, content_hash, payload, version_no)
		VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7) ON CONFLICT (id) DO NOTHING`, run.GenerationID, editionID, versionStatus, 1, contentHash, payloadBytes, versionNo)
	if err != nil {
		return fmt.Errorf("insert edition version: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return nil
	}
	for secIdx, sec := range payload.Sections {
		sectionID := uuid.NewString()
		secStatus := sec.Status
		if secStatus != model.SectionReady && secStatus != model.SectionPartial && secStatus != model.SectionFailed {
			secStatus = model.SectionReady
		}
		if _, err := tx.Exec(ctx, `INSERT INTO edition_sections (id, version_id, kind, status, brief_markdown, error_summary, sort_order) VALUES ($1, $2::uuid, $3, $4, $5, $6, $7)`, sectionID, run.GenerationID, sec.Kind, secStatus, sec.BriefMarkdown, sec.ErrorSummary, secIdx); err != nil {
			return fmt.Errorf("insert edition section: %w", err)
		}
		for itemIdx, item := range sec.Items {
			itemID := uuid.NewString()
			followRunID := ""
			if item.FollowRunID != nil {
				followRunID = *item.FollowRunID
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO edition_items (id, version_id, section_id, client_item_key, title, summary, detail_markdown, published_at, event_key, follow_run_id, importance, sort_order)
				VALUES ($1, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9, $10, $11, $12)`, itemID, run.GenerationID, sectionID, item.ClientItemKey, item.Title, item.Summary, item.DetailMarkdown, item.PublishedAt, item.EventKey, followRunID, item.Importance, itemIdx); err != nil {
				return fmt.Errorf("insert edition item: %w", err)
			}
			for srcIdx, src := range item.Sources {
				normalized := src.NormalizedURL
				if normalized == "" {
					normalized = src.URL
				}
				if _, err := tx.Exec(ctx, `
					INSERT INTO edition_item_sources (id, item_id, source_key, title, url, normalized_url, site_name, published_at, provider, source_artifact_id, sort_order)
					VALUES ($1, $2::uuid, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, '')::uuid, $11)`, uuid.NewString(), itemID, src.SourceKey, src.Title, src.URL, normalized, src.SiteName, src.PublishedAt, src.Provider, ptrString(src.SourceArtifactID), srcIdx); err != nil {
					return fmt.Errorf("insert edition item source: %w", err)
				}
			}
		}
	}
	if enqueueCloud {
		if _, err := tx.Exec(ctx, `
			INSERT INTO outbox_messages (id, kind, aggregate_id, dedupe_key, payload, status, next_attempt_at)
			VALUES ($1, 'edition_upload', $2, $3, $4, 'pending', now()) ON CONFLICT (dedupe_key) DO NOTHING`, uuid.NewString(), run.GenerationID, "upload:"+run.GenerationID, payloadBytes); err != nil {
			return fmt.Errorf("enqueue edition upload: %w", err)
		}
	}
	return nil
}

// CompleteSaveStageAndRun atomically saves the edition version + upload outbox, marks save completed and finishes the run.
func (s *Store) CompleteSaveStageAndRun(ctx context.Context, run model.DailyRun, payload model.EditionPayload, contentHash string, enqueueCloud bool, stageSummary any, runStatus, failureSummary string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := s.saveEditionDraftTx(ctx, tx, run, payload, contentHash, enqueueCloud); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO run_stages (run_id, stage, status, started_at, finished_at, summary, error_summary, updated_at)
		VALUES ($1::uuid, $2, 'completed', now(), now(), $3, '', now())
		ON CONFLICT (run_id, stage) DO UPDATE SET status = 'completed', finished_at = now(), summary = EXCLUDED.summary, error_summary = '', updated_at = now()`, run.ID, model.StageSave, marshalJSON(stageSummary)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE daily_runs SET status = $2, failure_summary = $3, finished_at = now(), current_stage = '', updated_at = now() WHERE id = $1::uuid`, run.ID, runStatus, textclean.TruncateRunes(failureSummary, 2000)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ptrString[T any](p *T) string {
	if p == nil {
		return ""
	}
	return fmt.Sprintf("%v", *p)
}

func (s *Store) GetEditionSnapshot(ctx context.Context, editionDate string) (*model.EditionSnapshot, error) {
	var snap model.EditionSnapshot
	var published pgtype.Timestamptz
	err := s.pool.QueryRow(ctx, `
		SELECT v.id::text, to_char(e.edition_date, 'YYYY-MM-DD'), v.status, v.created_at, v.published_at,
			COALESCE((SELECT count(*) FROM edition_items ei WHERE ei.version_id = v.id), 0)::int,
			COALESCE((SELECT count(*) FROM edition_item_sources eis JOIN edition_items ei ON ei.id = eis.item_id WHERE ei.version_id = v.id), 0)::int,
			COALESCE((SELECT count(*) FROM edition_items ei JOIN edition_sections es ON es.id = ei.section_id WHERE ei.version_id = v.id AND es.kind = 'ai'), 0)::int,
			COALESCE((SELECT count(*) FROM edition_items ei JOIN edition_sections es ON es.id = ei.section_id WHERE ei.version_id = v.id AND es.kind = 'acg'), 0)::int,
			COALESCE((SELECT count(*) FROM edition_items ei WHERE ei.version_id = v.id AND ei.follow_run_id <> ''), 0)::int
		FROM editions e
		JOIN LATERAL (
			SELECT * FROM edition_versions ev WHERE ev.edition_id = e.id AND ev.status <> 'failed'
			ORDER BY CASE WHEN ev.id = e.current_version_id THEN 0 ELSE 1 END, ev.version_no DESC, ev.created_at DESC LIMIT 1
		) v ON true
		WHERE e.edition_date = $1::date`, editionDate).Scan(&snap.ID, &snap.EditionDate, &snap.Status, &snap.CreatedAt, &published, &snap.ItemCount, &snap.SourceCount, &snap.AICount, &snap.ACGCount, &snap.FollowCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	snap.PublishedAt = timePtr(published)
	return &snap, nil
}

func (s *Store) GetGeneratedVersion(ctx context.Context, generationID string) (*model.GeneratedVersionSummary, error) {
	var v model.GeneratedVersionSummary
	var published pgtype.Timestamptz
	err := s.pool.QueryRow(ctx, `
		SELECT v.id::text, to_char(e.edition_date, 'YYYY-MM-DD'), v.status, v.created_at, v.published_at,
			COALESCE((SELECT count(*) FROM edition_items ei WHERE ei.version_id = v.id), 0)::int,
			COALESCE((SELECT count(*) FROM edition_item_sources eis JOIN edition_items ei ON ei.id = eis.item_id WHERE ei.version_id = v.id), 0)::int,
			COALESCE((SELECT count(*) FROM edition_items ei WHERE ei.version_id = v.id AND ei.follow_run_id <> ''), 0)::int
		FROM edition_versions v JOIN editions e ON e.id = v.edition_id WHERE v.id = $1::uuid`, generationID).Scan(&v.ID, &v.EditionDate, &v.Status, &v.CreatedAt, &published, &v.ItemCount, &v.SourceCount, &v.FollowCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	v.PublishedAt = timePtr(published)
	return &v, nil
}

func (s *Store) ListOutboxForAggregate(ctx context.Context, aggregateID string, limit ...int) ([]model.OutboxMessage, error) {
	n := 200
	if len(limit) > 0 && limit[0] > 0 {
		n = limit[0]
	}
	if n < 1 || n > 500 {
		n = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, kind, aggregate_id, dedupe_key, payload, status, attempts, next_attempt_at, last_error, created_at, updated_at, sent_at
		FROM outbox_messages WHERE aggregate_id = $1
		ORDER BY CASE WHEN status = 'failed' THEN 0 ELSE 1 END, created_at DESC, id DESC LIMIT $2`, aggregateID, n)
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

// OutboxStatsForAggregate returns full-count stats (total, failed, pending, sent) regardless of list limits.
func (s *Store) OutboxStatsForAggregate(ctx context.Context, aggregateID string) (map[string]int, error) {
	var total, failed, pending, sent int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*)::int,
			count(*) FILTER (WHERE status = 'failed')::int,
			count(*) FILTER (WHERE status IN ('pending', 'sending'))::int,
			count(*) FILTER (WHERE status = 'sent')::int
		FROM outbox_messages WHERE aggregate_id = $1`, aggregateID).Scan(&total, &failed, &pending, &sent)
	if err != nil {
		return nil, err
	}
	return map[string]int{"total": total, "failed": failed, "pending": pending, "sent": sent}, nil
}

func ptrTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}

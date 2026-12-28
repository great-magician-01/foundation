package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/great-magician-01/foundation/internal/model"
)

func (s *Store) ListSources(ctx context.Context, limit int, query string) ([]model.SourceListRow, error) {
	if limit < 1 || limit > 200 {
		limit = 50
	}
	rows, err := s.pool.Query(ctx, `
		SELECT sa.id::text, sa.title, sa.url, sa.site_name, sa.provider, sa.fetch_status,
			char_length(sa.content_markdown)::int, sa.created_at, sa.published_at,
			EXISTS (SELECT 1 FROM edition_item_sources eis WHERE eis.source_artifact_id = sa.id),
			(SELECT count(*) FROM edition_item_sources eis WHERE eis.source_artifact_id = sa.id)::int
		FROM source_artifacts sa
		WHERE $2 = '' OR sa.title ILIKE '%' || $2 || '%' OR sa.url ILIKE '%' || $2 || '%' OR sa.site_name ILIKE '%' || $2 || '%'
		ORDER BY sa.created_at DESC LIMIT $1`, limit, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.SourceListRow{}
	for rows.Next() {
		var r model.SourceListRow
		var published pgtype.Timestamptz
		if err := rows.Scan(&r.ID, &r.Title, &r.URL, &r.SiteName, &r.Provider, &r.FetchStatus, &r.ContentSize, &r.FetchedAt, &published, &r.Cited, &r.CitationCnt); err != nil {
			return nil, err
		}
		r.PublishedAt = timePtr(published)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) GetSource(ctx context.Context, id string) (*model.SourceArtifact, error) {
	var a model.SourceArtifact
	var published pgtype.Timestamptz
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, normalized_url, url, url_hash, title, site_name, published_at, provider,
			content_markdown, summary, content_hash, fetch_status, raw_response, created_at
		FROM source_artifacts WHERE id = $1::uuid`, id).Scan(&a.ID, &a.NormalizedURL, &a.URL, &a.URLHash, &a.Title, &a.SiteName, &published, &a.Provider, &a.ContentMarkdown, &a.Summary, &a.ContentHash, &a.FetchStatus, &raw, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get source: %w", err)
	}
	a.PublishedAt = timePtr(published)
	a.Raw = raw
	return &a, nil
}

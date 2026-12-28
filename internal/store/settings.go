package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/great-magician-01/foundation/internal/model"
)

func (s *Store) EnsureDefaults(ctx context.Context, settings model.Settings, categories []model.Category) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
		INSERT INTO settings (id, schedule_cron, timezone, lookback_hours, follow_pull_limit)
		VALUES (1, $1, $2, $3, $4)
		ON CONFLICT (id) DO NOTHING`, settings.ScheduleCron, settings.Timezone, settings.LookbackHours, settings.FollowPullLimit); err != nil {
		return fmt.Errorf("seed settings: %w", err)
	}
	for _, c := range categories {
		focus, _ := json.Marshal(c.FocusAreas)
		if _, err := tx.Exec(ctx, `
			INSERT INTO categories (id, name, description, enabled, sort_order, focus_areas, max_queries, max_results_per_query, max_items, max_fetches)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING`, c.ID, c.Name, c.Description, c.Enabled, c.SortOrder, focus, c.MaxQueries, c.MaxResultsPerQuery, c.MaxItems, c.MaxFetches); err != nil {
			return fmt.Errorf("seed category %s: %w", c.ID, err)
		}
	}
	return tx.Commit(ctx)
}

func (s *Store) GetSettings(ctx context.Context) (model.Settings, error) {
	var st model.Settings
	err := s.pool.QueryRow(ctx, `SELECT schedule_cron, timezone, lookback_hours, follow_pull_limit, updated_at FROM settings WHERE id = 1`).
		Scan(&st.ScheduleCron, &st.Timezone, &st.LookbackHours, &st.FollowPullLimit, &st.UpdatedAt)
	if err != nil {
		return st, fmt.Errorf("get settings: %w", err)
	}
	return st, nil
}

func (s *Store) UpdateSettings(ctx context.Context, st model.Settings) (model.Settings, error) {
	err := s.pool.QueryRow(ctx, `
		UPDATE settings SET schedule_cron = $1, lookback_hours = $2, follow_pull_limit = $3, updated_at = now()
		WHERE id = 1 RETURNING schedule_cron, timezone, lookback_hours, follow_pull_limit, updated_at`, st.ScheduleCron, st.LookbackHours, st.FollowPullLimit).
		Scan(&st.ScheduleCron, &st.Timezone, &st.LookbackHours, &st.FollowPullLimit, &st.UpdatedAt)
	if err != nil {
		return st, fmt.Errorf("update settings: %w", err)
	}
	return st, nil
}

func scanCategory(row pgx.Row) (model.Category, error) {
	var c model.Category
	var focus []byte
	err := row.Scan(&c.ID, &c.Name, &c.Description, &c.Enabled, &c.SortOrder, &focus, &c.MaxQueries, &c.MaxResultsPerQuery, &c.MaxItems, &c.MaxFetches, &c.UpdatedAt)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(focus, &c.FocusAreas); err != nil || c.FocusAreas == nil {
		c.FocusAreas = []string{}
	}
	return c, nil
}

func (s *Store) ListCategories(ctx context.Context) ([]model.Category, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, description, enabled, sort_order, focus_areas, max_queries, max_results_per_query, max_items, max_fetches, updated_at FROM categories ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cats := []model.Category{}
	for rows.Next() {
		c, err := scanCategory(rows)
		if err != nil {
			return nil, err
		}
		cats = append(cats, c)
	}
	return cats, rows.Err()
}

func (s *Store) GetCategory(ctx context.Context, id string) (model.Category, error) {
	row := s.pool.QueryRow(ctx, `SELECT id, name, description, enabled, sort_order, focus_areas, max_queries, max_results_per_query, max_items, max_fetches, updated_at FROM categories WHERE id = $1`, id)
	return scanCategory(row)
}

func (s *Store) UpdateCategory(ctx context.Context, c model.Category) (model.Category, error) {
	focus, err := json.Marshal(c.FocusAreas)
	if err != nil {
		return c, err
	}
	row := s.pool.QueryRow(ctx, `
		UPDATE categories SET name = $2, description = $3, enabled = $4, focus_areas = $5, max_queries = $6,
			max_results_per_query = $7, max_items = $8, max_fetches = $9, updated_at = now()
		WHERE id = $1
		RETURNING id, name, description, enabled, sort_order, focus_areas, max_queries, max_results_per_query, max_items, max_fetches, updated_at`, c.ID, c.Name, c.Description, c.Enabled, focus, c.MaxQueries, c.MaxResultsPerQuery, c.MaxItems, c.MaxFetches)
	return scanCategory(row)
}

func (s *Store) TouchSettingsUpdatedAtForTest(ctx context.Context, t time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE settings SET updated_at = $1 WHERE id = 1`, t)
	return err
}

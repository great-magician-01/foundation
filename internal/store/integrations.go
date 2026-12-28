package store

import (
	"context"
	"fmt"

	"github.com/great-magician-01/foundation/internal/model"
)

func (s *Store) EnsureIntegrationDefaults(ctx context.Context, defaults model.IntegrationSettings) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO integration_settings (id, deepseek_api_key, tavily_api_key, cloud_base_url, cloud_internal_token)
		VALUES (1, $1, $2, $3, $4)
		ON CONFLICT (id) DO NOTHING`, defaults.DeepSeekAPIKey, defaults.TavilyAPIKey, defaults.CloudBaseURL, defaults.CloudInternalToken)
	if err != nil {
		return fmt.Errorf("seed integration settings: %w", err)
	}
	return nil
}

func (s *Store) GetIntegrationSettings(ctx context.Context) (model.IntegrationSettings, error) {
	var v model.IntegrationSettings
	err := s.pool.QueryRow(ctx, `
		SELECT deepseek_api_key, tavily_api_key, cloud_base_url, cloud_internal_token, updated_at
		FROM integration_settings WHERE id = 1`).Scan(&v.DeepSeekAPIKey, &v.TavilyAPIKey, &v.CloudBaseURL, &v.CloudInternalToken, &v.UpdatedAt)
	if err != nil {
		return v, fmt.Errorf("get integration settings: %w", err)
	}
	return v, nil
}

func (s *Store) UpdateIntegrationSettings(ctx context.Context, v model.IntegrationSettings) (model.IntegrationSettings, error) {
	err := s.pool.QueryRow(ctx, `
		UPDATE integration_settings SET deepseek_api_key = $1, tavily_api_key = $2, cloud_base_url = $3,
			cloud_internal_token = $4, updated_at = now()
		WHERE id = 1
		RETURNING deepseek_api_key, tavily_api_key, cloud_base_url, cloud_internal_token, updated_at`, v.DeepSeekAPIKey, v.TavilyAPIKey, v.CloudBaseURL, v.CloudInternalToken).Scan(&v.DeepSeekAPIKey, &v.TavilyAPIKey, &v.CloudBaseURL, &v.CloudInternalToken, &v.UpdatedAt)
	if err != nil {
		return v, fmt.Errorf("update integration settings: %w", err)
	}
	return v, nil
}

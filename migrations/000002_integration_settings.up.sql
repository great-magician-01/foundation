CREATE TABLE IF NOT EXISTS integration_settings (
    id smallint PRIMARY KEY CHECK (id = 1),
    deepseek_api_key text NOT NULL DEFAULT '',
    tavily_api_key text NOT NULL DEFAULT '',
    cloud_base_url text NOT NULL DEFAULT '',
    cloud_internal_token text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now()
);

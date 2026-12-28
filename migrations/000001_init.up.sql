CREATE TABLE IF NOT EXISTS settings (
    id smallint PRIMARY KEY CHECK (id = 1),
    schedule_cron text NOT NULL,
    timezone text NOT NULL,
    lookback_hours integer NOT NULL CHECK (lookback_hours BETWEEN 1 AND 720),
    follow_pull_limit integer NOT NULL CHECK (follow_pull_limit BETWEEN 1 AND 200),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS categories (
    id text PRIMARY KEY,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    enabled boolean NOT NULL DEFAULT true,
    sort_order integer NOT NULL DEFAULT 0,
    focus_areas jsonb NOT NULL DEFAULT '[]'::jsonb,
    max_queries integer NOT NULL CHECK (max_queries BETWEEN 1 AND 20),
    max_results_per_query integer NOT NULL CHECK (max_results_per_query BETWEEN 1 AND 50),
    max_items integer NOT NULL CHECK (max_items BETWEEN 1 AND 50),
    max_fetches integer NOT NULL CHECK (max_fetches BETWEEN 0 AND 100),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS daily_runs (
    id uuid PRIMARY KEY,
    edition_date date NOT NULL,
    trigger text NOT NULL CHECK (trigger IN ('scheduled', 'manual', 'catch_up')),
    status text NOT NULL CHECK (status IN ('pending', 'running', 'succeeded', 'partial', 'failed')),
    current_stage text NOT NULL DEFAULT '',
    generation_id uuid NOT NULL UNIQUE,
    plan jsonb NOT NULL DEFAULT '{}'::jsonb,
    failure_summary text NOT NULL DEFAULT '',
    started_at timestamptz,
    finished_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX IF NOT EXISTS daily_runs_one_active_per_edition_idx
    ON daily_runs (edition_date) WHERE status IN ('pending', 'running');
CREATE INDEX IF NOT EXISTS daily_runs_created_idx ON daily_runs (created_at DESC);
CREATE INDEX IF NOT EXISTS daily_runs_edition_idx ON daily_runs (edition_date DESC);

CREATE TABLE IF NOT EXISTS run_stages (
    run_id uuid NOT NULL REFERENCES daily_runs(id) ON DELETE CASCADE,
    stage text NOT NULL,
    status text NOT NULL CHECK (status IN ('pending', 'running', 'completed', 'failed', 'skipped')),
    started_at timestamptz,
    finished_at timestamptz,
    summary jsonb NOT NULL DEFAULT '{}'::jsonb,
    error_summary text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (run_id, stage)
);

CREATE TABLE IF NOT EXISTS run_logs (
    id bigserial PRIMARY KEY,
    run_id uuid REFERENCES daily_runs(id) ON DELETE CASCADE,
    level text NOT NULL,
    message text NOT NULL,
    fields jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS run_logs_run_idx ON run_logs (run_id, id DESC);

CREATE TABLE IF NOT EXISTS provider_usage (
    provider text PRIMARY KEY,
    plan text NOT NULL DEFAULT '',
    used bigint NOT NULL DEFAULT 0,
    limit_value bigint NOT NULL DEFAULT 0,
    remaining bigint NOT NULL DEFAULT 0,
    raw jsonb NOT NULL DEFAULT '{}'::jsonb,
    checked_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS provider_calls (
    id uuid PRIMARY KEY,
    run_id uuid REFERENCES daily_runs(id) ON DELETE SET NULL,
    provider text NOT NULL,
    operation text NOT NULL,
    model text NOT NULL DEFAULT '',
    request_payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    response_payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    http_status integer NOT NULL DEFAULT 0,
    success boolean NOT NULL DEFAULT false,
    units bigint NOT NULL DEFAULT 0,
    error_code text NOT NULL DEFAULT '',
    error_message text NOT NULL DEFAULT '',
    latency_ms integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS provider_calls_run_idx ON provider_calls (run_id, created_at);

CREATE TABLE IF NOT EXISTS source_artifacts (
    id uuid PRIMARY KEY,
    normalized_url text NOT NULL,
    url text NOT NULL,
    url_hash text NOT NULL,
    title text NOT NULL DEFAULT '',
    site_name text NOT NULL DEFAULT '',
    published_at timestamptz,
    provider text NOT NULL,
    content_markdown text NOT NULL DEFAULT '',
    summary text NOT NULL DEFAULT '',
    content_hash text NOT NULL DEFAULT '',
    fetch_status text NOT NULL CHECK (fetch_status IN ('fetched', 'summary_only', 'failed')),
    raw_response jsonb NOT NULL DEFAULT '{}'::jsonb,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (url_hash, provider)
);
CREATE INDEX IF NOT EXISTS source_artifacts_created_idx ON source_artifacts (created_at DESC);

CREATE TABLE IF NOT EXISTS run_queries (
    run_id uuid NOT NULL REFERENCES daily_runs(id) ON DELETE CASCADE,
    query_hash text NOT NULL,
    section_kind text NOT NULL,
    follow_run_id text NOT NULL DEFAULT '',
    query_text text NOT NULL,
    provider text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('completed', 'failed')),
    candidate_count integer NOT NULL DEFAULT 0,
    error_summary text NOT NULL DEFAULT '',
    started_at timestamptz NOT NULL DEFAULT now(),
    completed_at timestamptz,
    PRIMARY KEY (run_id, query_hash)
);

CREATE TABLE IF NOT EXISTS run_candidates (
    id uuid PRIMARY KEY,
    run_id uuid NOT NULL REFERENCES daily_runs(id) ON DELETE CASCADE,
    section_kind text NOT NULL,
    follow_run_id text NOT NULL DEFAULT '',
    query_hash text NOT NULL,
    url text NOT NULL,
    normalized_url text NOT NULL,
    url_hash text NOT NULL,
    title text NOT NULL DEFAULT '',
    snippet text NOT NULL DEFAULT '',
    summary text NOT NULL DEFAULT '',
    published_at timestamptz,
    provider text NOT NULL,
    score double precision,
    authority integer,
    raw jsonb NOT NULL DEFAULT '{}'::jsonb,
    fetch_selected boolean NOT NULL DEFAULT false,
    fetch_status text NOT NULL DEFAULT 'pending' CHECK (fetch_status IN ('pending', 'selected', 'fetched', 'summary_only', 'failed')),
    source_artifact_id uuid REFERENCES source_artifacts(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (run_id, section_kind, follow_run_id, url_hash)
);
CREATE INDEX IF NOT EXISTS run_candidates_run_idx ON run_candidates (run_id, section_kind, follow_run_id);

CREATE TABLE IF NOT EXISTS run_sections (
    run_id uuid NOT NULL REFERENCES daily_runs(id) ON DELETE CASCADE,
    section_key text NOT NULL,
    kind text NOT NULL CHECK (kind IN ('ai', 'acg', 'follow_up')),
    follow_run_id text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('completed', 'failed')),
    payload jsonb NOT NULL DEFAULT '{}'::jsonb,
    error_summary text NOT NULL DEFAULT '',
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (run_id, section_key)
);

CREATE TABLE IF NOT EXISTS follow_tasks (
    follow_run_id text PRIMARY KEY,
    follow_up_id text NOT NULL,
    mode text NOT NULL,
    target_edition_date text NOT NULL DEFAULT '',
    selected_text text NOT NULL,
    prefix text NOT NULL DEFAULT '',
    suffix text NOT NULL DEFAULT '',
    note text NOT NULL DEFAULT '',
    source_edition_date text NOT NULL DEFAULT '',
    source_item_title text NOT NULL DEFAULT '',
    history jsonb NOT NULL DEFAULT '[]'::jsonb,
    raw jsonb NOT NULL DEFAULT '{}'::jsonb,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'completed', 'no_update', 'failed')),
    result_item_key text NOT NULL DEFAULT '',
    error_summary text NOT NULL DEFAULT '',
    ack_status text NOT NULL DEFAULT 'pending' CHECK (ack_status IN ('pending', 'queued', 'sending', 'acked', 'failed', 'local')),
    attempt_number integer NOT NULL DEFAULT 1,
    pulled_run_id uuid REFERENCES daily_runs(id) ON DELETE SET NULL,
    pulled_at timestamptz NOT NULL DEFAULT now(),
    processed_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS follow_tasks_ack_idx ON follow_tasks (ack_status, updated_at);

CREATE TABLE IF NOT EXISTS editions (
    id uuid PRIMARY KEY,
    edition_date date NOT NULL UNIQUE,
    current_version_id uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS edition_versions (
    id uuid PRIMARY KEY,
    edition_id uuid NOT NULL REFERENCES editions(id) ON DELETE CASCADE,
    status text NOT NULL CHECK (status IN ('draft', 'partial', 'published', 'failed')),
    schema_version integer NOT NULL DEFAULT 1,
    content_hash text NOT NULL DEFAULT '',
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS edition_versions_edition_idx ON edition_versions (edition_id, created_at DESC);

CREATE TABLE IF NOT EXISTS edition_sections (
    id uuid PRIMARY KEY,
    version_id uuid NOT NULL REFERENCES edition_versions(id) ON DELETE CASCADE,
    kind text NOT NULL CHECK (kind IN ('ai', 'acg', 'follow_up')),
    status text NOT NULL CHECK (status IN ('ready', 'partial', 'failed')),
    brief_markdown text NOT NULL DEFAULT '',
    error_summary text NOT NULL DEFAULT '',
    sort_order integer NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS edition_items (
    id uuid PRIMARY KEY,
    version_id uuid NOT NULL REFERENCES edition_versions(id) ON DELETE CASCADE,
    section_id uuid NOT NULL REFERENCES edition_sections(id) ON DELETE CASCADE,
    client_item_key text NOT NULL,
    title text NOT NULL,
    summary text NOT NULL DEFAULT '',
    detail_markdown text NOT NULL DEFAULT '',
    published_at timestamptz,
    event_key text NOT NULL DEFAULT '',
    follow_run_id text NOT NULL DEFAULT '',
    importance integer NOT NULL DEFAULT 0,
    sort_order integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (version_id, section_id, client_item_key)
);
CREATE INDEX IF NOT EXISTS edition_items_version_idx ON edition_items (version_id);
CREATE INDEX IF NOT EXISTS edition_items_follow_idx ON edition_items (follow_run_id);

CREATE TABLE IF NOT EXISTS edition_item_sources (
    id uuid PRIMARY KEY,
    item_id uuid NOT NULL REFERENCES edition_items(id) ON DELETE CASCADE,
    source_key text NOT NULL,
    title text NOT NULL DEFAULT '',
    url text NOT NULL,
    normalized_url text NOT NULL DEFAULT '',
    site_name text NOT NULL DEFAULT '',
    published_at timestamptz,
    provider text NOT NULL DEFAULT '',
    source_artifact_id uuid REFERENCES source_artifacts(id) ON DELETE SET NULL,
    sort_order integer NOT NULL DEFAULT 0,
    UNIQUE (item_id, source_key)
);
CREATE INDEX IF NOT EXISTS edition_item_sources_url_idx ON edition_item_sources (normalized_url);
CREATE INDEX IF NOT EXISTS edition_item_sources_artifact_idx ON edition_item_sources (source_artifact_id);

CREATE TABLE IF NOT EXISTS outbox_messages (
    id uuid PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('edition_upload', 'edition_publish', 'follow_ack')),
    aggregate_id text NOT NULL,
    dedupe_key text NOT NULL UNIQUE,
    payload jsonb NOT NULL,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sending', 'sent', 'failed')),
    attempts integer NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    sent_at timestamptz
);
CREATE INDEX IF NOT EXISTS outbox_messages_due_idx ON outbox_messages (status, next_attempt_at);
CREATE INDEX IF NOT EXISTS outbox_messages_aggregate_idx ON outbox_messages (aggregate_id);

ALTER TABLE edition_versions ADD COLUMN IF NOT EXISTS version_no bigint;

WITH ordered AS (
    SELECT id, ROW_NUMBER() OVER (PARTITION BY edition_id ORDER BY created_at, id) AS rn
    FROM edition_versions
)
UPDATE edition_versions ev SET version_no = ordered.rn FROM ordered WHERE ev.id = ordered.id;

ALTER TABLE edition_versions ALTER COLUMN version_no SET NOT NULL;
ALTER TABLE edition_versions ALTER COLUMN version_no SET DEFAULT 1;

CREATE UNIQUE INDEX IF NOT EXISTS daily_runs_one_active_global_idx
    ON daily_runs ((1)) WHERE status IN ('pending', 'running');

CREATE TABLE IF NOT EXISTS run_follow_tasks (
    run_id uuid NOT NULL REFERENCES daily_runs(id) ON DELETE CASCADE,
    follow_run_id text NOT NULL REFERENCES follow_tasks(follow_run_id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (run_id, follow_run_id)
);

CREATE INDEX IF NOT EXISTS run_follow_tasks_follow_idx ON run_follow_tasks (follow_run_id);

INSERT INTO run_follow_tasks (run_id, follow_run_id)
SELECT pulled_run_id, follow_run_id FROM follow_tasks WHERE pulled_run_id IS NOT NULL
ON CONFLICT (run_id, follow_run_id) DO NOTHING;

ALTER TABLE outbox_messages DROP CONSTRAINT IF EXISTS outbox_messages_status_check;
ALTER TABLE outbox_messages ADD CONSTRAINT outbox_messages_status_check
    CHECK (status IN ('pending', 'sending', 'sent', 'failed', 'skipped'));

COMMENT ON COLUMN follow_tasks.pulled_run_id IS 'Run owning the generated run_sections result for this follow task';

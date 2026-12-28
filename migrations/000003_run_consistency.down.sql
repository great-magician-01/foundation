UPDATE outbox_messages SET status = 'sent', last_error = 'status restored on migration rollback' WHERE status = 'skipped';

ALTER TABLE outbox_messages DROP CONSTRAINT IF EXISTS outbox_messages_status_check;
ALTER TABLE outbox_messages ADD CONSTRAINT outbox_messages_status_check
    CHECK (status IN ('pending', 'sending', 'sent', 'failed'));

DROP TABLE IF EXISTS run_follow_tasks;
DROP INDEX IF EXISTS daily_runs_one_active_global_idx;

ALTER TABLE edition_versions DROP COLUMN IF EXISTS version_no;
COMMENT ON COLUMN follow_tasks.pulled_run_id IS NULL;

DROP TABLE IF EXISTS run_search_scopes;
DROP INDEX IF EXISTS run_candidates_scope_rrf_idx;

ALTER TABLE run_candidates
    DROP COLUMN IF EXISTS hit_count,
    DROP COLUMN IF EXISTS rrf_score;

ALTER TABLE categories DROP CONSTRAINT IF EXISTS categories_search_topic_check;
ALTER TABLE categories
    DROP COLUMN IF EXISTS search_topic,
    DROP COLUMN IF EXISTS languages,
    DROP COLUMN IF EXISTS exclude_domains,
    DROP COLUMN IF EXISTS preferred_domains;

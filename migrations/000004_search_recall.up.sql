ALTER TABLE categories
    ADD COLUMN IF NOT EXISTS preferred_domains jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS exclude_domains jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS languages jsonb NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS search_topic text NOT NULL DEFAULT 'mixed';

ALTER TABLE categories DROP CONSTRAINT IF EXISTS categories_search_topic_check;
ALTER TABLE categories ADD CONSTRAINT categories_search_topic_check
    CHECK (search_topic IN ('mixed', 'news', 'general'));

UPDATE categories SET languages = '["zh","en"]'::jsonb WHERE id = 'ai' AND languages = '[]'::jsonb;
UPDATE categories SET languages = '["ja","zh","en"]'::jsonb WHERE id = 'acg' AND languages = '[]'::jsonb;

UPDATE categories
SET preferred_domains = '["openai.com","anthropic.com","deepmind.google","blog.google","ai.meta.com","mistral.ai","huggingface.co","arxiv.org","github.com","deepseek.com"]'::jsonb
WHERE id = 'ai' AND preferred_domains = '[]'::jsonb;
UPDATE categories
SET preferred_domains = '["natalie.mu","animatetimes.com","dengekionline.com","famitsu.com","4gamer.net","nintendo.com","playstation.com","steampowered.com"]'::jsonb
WHERE id = 'acg' AND preferred_domains = '[]'::jsonb;

UPDATE categories
SET focus_areas = '["大语言模型与多模态模型","AI Agent 与工具调用","AI 开发框架与开源项目","AI 研究论文与基准","AI 算力芯片与基础设施","具身智能与机器人","AI 应用与商业化","AI 政策法规与安全"]'::jsonb
WHERE id = 'ai' AND focus_areas = '["大语言模型","AI Agent","开发工具与开源项目","AI 研究与论文","AI 产品与行业动态"]'::jsonb;
UPDATE categories
SET focus_areas = '["动画新作与剧场版官宣","漫画与轻小说发售连载","主机与PC游戏发布更新","手游与二游版本运营","游戏展会与线下活动","声优制作阵容与音乐","周边手办与模型","厂商商业动态与停服延期"]'::jsonb
WHERE id = 'acg' AND focus_areas = '["动画新作与官方公告","漫画与轻小说动态","游戏发布与版本更新","展会与线下活动","声优与制作阵容"]'::jsonb;

UPDATE categories
SET max_queries = CASE WHEN max_queries = 5 THEN 10 ELSE max_queries END,
    max_results_per_query = CASE WHEN max_results_per_query = 10 THEN 15 ELSE max_results_per_query END,
    max_fetches = CASE WHEN max_fetches = 20 THEN 30 ELSE max_fetches END,
    updated_at = now()
WHERE id IN ('ai', 'acg')
  AND (max_queries = 5 OR max_results_per_query = 10 OR max_fetches = 20);

ALTER TABLE run_candidates
    ADD COLUMN IF NOT EXISTS rrf_score double precision NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS hit_count integer NOT NULL DEFAULT 1;

CREATE INDEX IF NOT EXISTS run_candidates_scope_rrf_idx
    ON run_candidates (run_id, section_kind, follow_run_id, rrf_score DESC);

CREATE TABLE IF NOT EXISTS run_search_scopes (
    run_id uuid NOT NULL REFERENCES daily_runs(id) ON DELETE CASCADE,
    scope_key text NOT NULL,
    section_kind text NOT NULL DEFAULT '',
    follow_run_id text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('completed', 'failed')),
    summary jsonb NOT NULL DEFAULT '{}'::jsonb,
    started_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (run_id, scope_key)
);

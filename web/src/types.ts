export type RunStatus = 'pending' | 'running' | 'succeeded' | 'partial' | 'failed'
export type FollowStatus = 'pending' | 'completed' | 'no_update' | 'failed'

export interface Settings {
  schedule_cron: string
  timezone: string
  lookback_hours: number
  follow_pull_limit: number
  updated_at: string
}

export interface Category {
  id: string
  name: string
  description: string
  enabled: boolean
  sort_order: number
  focus_areas: string[]
  max_queries: number
  max_results_per_query: number
  max_items: number
  max_fetches: number
  preferred_domains: string[]
  exclude_domains: string[]
  languages: string[]
  search_topic: string
  updated_at: string
}

export interface DailyRun {
  id: string
  edition_date: string
  trigger: string
  status: RunStatus
  current_stage: string
  generation_id: string
  failure_summary?: string
  started_at?: string
  finished_at?: string
  created_at: string
  updated_at: string
}

export interface RunSummary extends DailyRun {
  item_count: number
  source_count: number
  follow_count: number
  duration_seconds: number
  sync_status?: string
}

export interface RunStage {
  run_id: string
  stage: string
  status: string
  started_at?: string
  finished_at?: string
  summary?: Record<string, unknown>
  error_summary?: string
}

export interface RunLog {
  id: number
  run_id: string
  level: string
  message: string
  fields?: Record<string, unknown>
  created_at: string
}

export interface RunItemView {
  title: string
  summary?: string
  follow_run_id?: string
  source_count: number
  importance?: number
}

export interface RunSectionView {
  section_key: string
  kind: string
  follow_run_id?: string
  status: string
  error_summary?: string
  brief_markdown?: string
  item_count: number
  source_count: number
  items: RunItemView[]
}

export interface SyncMessageView {
  id: string
  kind: string
  status: string
  attempts: number
  last_error?: string
  next_attempt_at: string
  created_at: string
  updated_at: string
  sent_at?: string
}

export interface GeneratedVersionSummary {
  id: string
  edition_date: string
  status: string
  item_count: number
  source_count: number
  follow_count: number
  created_at: string
  published_at?: string
}

export interface RunDetailResponse {
  run: DailyRun
  stages: RunStage[]
  logs: RunLog[]
  sections: RunSectionView[]
  sync: SyncMessageView[]
  sync_summary?: { total: number; failed: number; pending: number; sent: number }
  version?: GeneratedVersionSummary | null
}

export interface EditionSnapshot {
  id: string
  edition_date: string
  status: string
  item_count: number
  source_count: number
  ai_count: number
  acg_count: number
  follow_count: number
  created_at: string
  published_at?: string
}

export interface FollowStats {
  total: number
  pending: number
  continuous: number
  new_today: number
  failed: number
  ack_failed: number
}

export interface SyncStats {
  pending: number
  sent: number
  failed: number
}

export interface ProviderUsage {
  provider: string
  plan?: string
  used: number
  limit: number
  remaining: number
  checked_at: string
}

export interface ProviderView {
  name: string
  configured: boolean
  role: string
  model?: string
  usage?: ProviderUsage
}

export interface DashboardResponse {
  today: string
  now: string
  settings: Settings
  next_run_at?: string
  active_run?: DailyRun | null
  latest_run?: RunSummary | null
  today_run?: RunSummary | null
  edition?: EditionSnapshot | null
  follow_stats: FollowStats
  sync_stats: SyncStats
  categories: Category[]
  providers: Record<string, ProviderView>
  recent_runs: RunSummary[]
}

export interface FollowTask {
  follow_run_id: string
  follow_up_id: string
  mode: string
  target_edition_date?: string
  selected_text: string
  prefix: string
  suffix: string
  note: string
  source_edition_date?: string
  source_item_title?: string
  history?: unknown
  status: FollowStatus
  result_item_key?: string
  error_summary?: string
  ack_status: string
  attempt_number: number
  pulled_run_id?: string
  pulled_at: string
  processed_at?: string
  updated_at: string
}

export interface SourceListRow {
  id: string
  title: string
  url: string
  site_name: string
  provider: string
  fetch_status: string
  content_size: number
  fetched_at: string
  published_at?: string
  cited: boolean
  citation_count: number
}

export interface SourceArtifact {
  id: string
  normalized_url: string
  url: string
  title: string
  site_name: string
  published_at?: string
  provider: string
  content_markdown?: string
  summary: string
  content_hash: string
  fetch_status: string
  created_at: string
}

export interface SyncResponse {
  stats: SyncStats
  items: SyncMessageView[]
  configured: boolean
}

export interface ProviderIntegrationView {
  configured: boolean
  api_key_masked: string
  base_url: string
  model?: string
}

export interface CloudIntegrationView {
  configured: boolean
  base_url: string
  token_masked: string
}

export interface IntegrationView {
  deepseek: ProviderIntegrationView
  tavily: ProviderIntegrationView
  cloud: CloudIntegrationView
  updated_at: string
}

export interface IntegrationUpdatePayload {
  deepseek_api_key?: string
  tavily_api_key?: string
  cloud_base_url?: string
  cloud_internal_token?: string
  clear_deepseek_api_key?: boolean
  clear_tavily_api_key?: boolean
  clear_cloud_internal_token?: boolean
}

export interface ItemsResponse<T> {
  items: T[]
}

export interface ItemResponse<T> {
  item: T
}

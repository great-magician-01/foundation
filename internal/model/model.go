package model

import (
	"encoding/json"
	"time"
)

const (
	RunPending   = "pending"
	RunRunning   = "running"
	RunSucceeded = "succeeded"
	RunPartial   = "partial"
	RunFailed    = "failed"

	TriggerScheduled = "scheduled"
	TriggerManual    = "manual"
	TriggerCatchUp   = "catch_up"

	StagePull   = "pull_followups"
	StagePlan   = "plan"
	StageSearch = "search"
	StageFetch  = "fetch"
	StageGen    = "generate"
	StageSave   = "save"
	StageList   = "pull_followups,plan,search,fetch,generate,save"

	SectionAI     = "ai"
	SectionACG    = "acg"
	SectionFollow = "follow_up"

	SectionReady   = "ready"
	SectionPartial = "partial"
	SectionFailed  = "failed"

	FollowOnce       = "once"
	FollowContinuous = "continuous"

	FollowPending   = "pending"
	FollowCompleted = "completed"
	FollowNoUpdate  = "no_update"
	FollowFailed    = "failed"

	OutboxPending = "pending"
	OutboxSending = "sending"
	OutboxSent    = "sent"
	OutboxFailed  = "failed"
	OutboxSkipped = "skipped"

	OutboxEditionUpload  = "edition_upload"
	OutboxEditionPublish = "edition_publish"
	OutboxFollowAck      = "follow_ack"
)

type IntegrationSettings struct {
	DeepSeekAPIKey     string    `json:"-"`
	TavilyAPIKey       string    `json:"-"`
	CloudBaseURL       string    `json:"-"`
	CloudInternalToken string    `json:"-"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type Settings struct {
	ScheduleCron    string    `json:"schedule_cron"`
	Timezone        string    `json:"timezone"`
	LookbackHours   int       `json:"lookback_hours"`
	FollowPullLimit int       `json:"follow_pull_limit"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type Category struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	Enabled            bool      `json:"enabled"`
	SortOrder          int       `json:"sort_order"`
	FocusAreas         []string  `json:"focus_areas"`
	MaxQueries         int       `json:"max_queries"`
	MaxResultsPerQuery int       `json:"max_results_per_query"`
	MaxItems           int       `json:"max_items"`
	MaxFetches         int       `json:"max_fetches"`
	PreferredDomains   []string  `json:"preferred_domains"`
	ExcludeDomains     []string  `json:"exclude_domains"`
	Languages          []string  `json:"languages"`
	SearchTopic        string    `json:"search_topic"`
	UpdatedAt          time.Time `json:"updated_at"`
}

type DailyRun struct {
	ID             string     `json:"id"`
	EditionDate    string     `json:"edition_date"`
	Trigger        string     `json:"trigger"`
	Status         string     `json:"status"`
	CurrentStage   string     `json:"current_stage"`
	GenerationID   string     `json:"generation_id"`
	FailureSummary string     `json:"failure_summary,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	FinishedAt     *time.Time `json:"finished_at,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type RunSummary struct {
	DailyRun
	ItemCount       int     `json:"item_count"`
	SourceCount     int     `json:"source_count"`
	FollowCount     int     `json:"follow_count"`
	DurationSeconds float64 `json:"duration_seconds"`
	SyncStatus      string  `json:"sync_status,omitempty"`
}

type RunStage struct {
	RunID        string          `json:"run_id"`
	Stage        string          `json:"stage"`
	Status       string          `json:"status"`
	StartedAt    *time.Time      `json:"started_at,omitempty"`
	FinishedAt   *time.Time      `json:"finished_at,omitempty"`
	Summary      json.RawMessage `json:"summary,omitempty"`
	ErrorSummary string          `json:"error_summary,omitempty"`
}

type RunLog struct {
	ID        int64           `json:"id"`
	RunID     string          `json:"run_id"`
	Level     string          `json:"level"`
	Message   string          `json:"message"`
	Fields    json.RawMessage `json:"fields,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
}

type ProviderUsage struct {
	Provider  string          `json:"provider"`
	Plan      string          `json:"plan,omitempty"`
	Used      int64           `json:"used"`
	Limit     int64           `json:"limit"`
	Remaining int64           `json:"remaining"`
	Raw       json.RawMessage `json:"-"`
	CheckedAt time.Time       `json:"checked_at"`
}

type ProviderCall struct {
	ID              string          `json:"id"`
	RunID           string          `json:"run_id,omitempty"`
	Provider        string          `json:"provider"`
	Operation       string          `json:"operation"`
	Model           string          `json:"model,omitempty"`
	RequestPayload  json.RawMessage `json:"-"`
	ResponsePayload json.RawMessage `json:"-"`
	HTTPStatus      int             `json:"http_status"`
	Success         bool            `json:"success"`
	Units           int64           `json:"units"`
	ErrorCode       string          `json:"error_code,omitempty"`
	ErrorMessage    string          `json:"error_message,omitempty"`
	LatencyMs       int             `json:"latency_ms"`
	CreatedAt       time.Time       `json:"created_at"`
}

type FollowTask struct {
	FollowRunID       string          `json:"follow_run_id"`
	FollowUpID        string          `json:"follow_up_id"`
	Mode              string          `json:"mode"`
	TargetEditionDate string          `json:"target_edition_date,omitempty"`
	SelectedText      string          `json:"selected_text"`
	Prefix            string          `json:"prefix"`
	Suffix            string          `json:"suffix"`
	Note              string          `json:"note"`
	SourceEditionDate string          `json:"source_edition_date,omitempty"`
	SourceItemTitle   string          `json:"source_item_title,omitempty"`
	History           json.RawMessage `json:"history,omitempty"`
	Raw               json.RawMessage `json:"-"`
	Status            string          `json:"status"`
	ResultItemKey     string          `json:"result_item_key,omitempty"`
	ErrorSummary      string          `json:"error_summary,omitempty"`
	AckStatus         string          `json:"ack_status"`
	AttemptNumber     int             `json:"attempt_number"`
	PulledRunID       string          `json:"pulled_run_id,omitempty"`
	PulledAt          time.Time       `json:"pulled_at"`
	ProcessedAt       *time.Time      `json:"processed_at,omitempty"`
	UpdatedAt         time.Time       `json:"updated_at"`
}

type FollowListRow struct {
	FollowTask
	EditionTitle string `json:"edition_title,omitempty"`
}

type OutboxMessage struct {
	ID            string          `json:"id"`
	Kind          string          `json:"kind"`
	AggregateID   string          `json:"aggregate_id"`
	DedupeKey     string          `json:"dedupe_key"`
	Payload       json.RawMessage `json:"payload"`
	Status        string          `json:"status"`
	Attempts      int             `json:"attempts"`
	NextAttemptAt time.Time       `json:"next_attempt_at"`
	LastError     string          `json:"last_error,omitempty"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
	SentAt        *time.Time      `json:"sent_at,omitempty"`
}

type SourceArtifact struct {
	ID              string          `json:"id"`
	NormalizedURL   string          `json:"normalized_url"`
	URL             string          `json:"url"`
	URLHash         string          `json:"url_hash"`
	Title           string          `json:"title"`
	SiteName        string          `json:"site_name"`
	PublishedAt     *time.Time      `json:"published_at,omitempty"`
	Provider        string          `json:"provider"`
	ContentMarkdown string          `json:"content_markdown,omitempty"`
	Summary         string          `json:"summary"`
	ContentHash     string          `json:"content_hash"`
	FetchStatus     string          `json:"fetch_status"`
	Raw             json.RawMessage `json:"-"`
	CreatedAt       time.Time       `json:"created_at"`
}

type SourceListRow struct {
	ID          string     `json:"id"`
	Title       string     `json:"title"`
	URL         string     `json:"url"`
	SiteName    string     `json:"site_name"`
	Provider    string     `json:"provider"`
	FetchStatus string     `json:"fetch_status"`
	ContentSize int        `json:"content_size"`
	FetchedAt   time.Time  `json:"fetched_at"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
	Cited       bool       `json:"cited"`
	CitationCnt int        `json:"citation_count"`
}

type Candidate struct {
	ID               string          `json:"id"`
	RunID            string          `json:"run_id"`
	SectionKind      string          `json:"section_kind"`
	FollowRunID      string          `json:"follow_run_id,omitempty"`
	QueryHash        string          `json:"query_hash"`
	URL              string          `json:"url"`
	NormalizedURL    string          `json:"normalized_url"`
	URLHash          string          `json:"url_hash"`
	Title            string          `json:"title"`
	Snippet          string          `json:"snippet"`
	Summary          string          `json:"summary"`
	PublishedAt      *time.Time      `json:"published_at,omitempty"`
	Provider         string          `json:"provider"`
	Score            *float64        `json:"score,omitempty"`
	Authority        *int            `json:"authority,omitempty"`
	RRFScore         float64         `json:"rrf_score"`
	HitCount         int             `json:"hit_count"`
	Raw              json.RawMessage `json:"-"`
	FetchSelected    bool            `json:"fetch_selected"`
	FetchStatus      string          `json:"fetch_status"`
	SourceArtifactID *string         `json:"source_artifact_id,omitempty"`
	CreatedAt        time.Time       `json:"created_at"`
}

type GeneratedSource struct {
	SourceKey        string     `json:"source_key"`
	Title            string     `json:"title"`
	URL              string     `json:"url"`
	NormalizedURL    string     `json:"normalized_url,omitempty"`
	SiteName         string     `json:"site_name"`
	PublishedAt      *time.Time `json:"published_at,omitempty"`
	Provider         string     `json:"provider"`
	SourceArtifactID *string    `json:"-"`
}

type GeneratedItem struct {
	ClientItemKey  string            `json:"client_item_key"`
	Title          string            `json:"title"`
	Summary        string            `json:"summary"`
	DetailMarkdown string            `json:"detail_markdown"`
	PublishedAt    *time.Time        `json:"published_at"`
	EventKey       string            `json:"event_key"`
	FollowRunID    *string           `json:"follow_run_id"`
	Importance     int               `json:"importance,omitempty"`
	SortOrder      int               `json:"sort_order,omitempty"`
	Sources        []GeneratedSource `json:"sources"`
}

type GeneratedSection struct {
	Kind          string          `json:"kind"`
	Status        string          `json:"status"`
	BriefMarkdown string          `json:"brief_markdown"`
	ErrorSummary  string          `json:"error_summary,omitempty"`
	Items         []GeneratedItem `json:"items"`
}

type EditionPayload struct {
	SchemaVersion int                `json:"schema_version"`
	GenerationID  string             `json:"generation_id"`
	EditionDate   string             `json:"edition_date"`
	Sections      []GeneratedSection `json:"sections"`
}

type FollowResult struct {
	FollowRunID   string `json:"follow_run_id"`
	GenerationID  string `json:"generation_id"`
	EditionDate   string `json:"edition_date"`
	Status        string `json:"status"`
	ResultItemKey string `json:"result_item_key,omitempty"`
	ErrorSummary  string `json:"error_summary,omitempty"`
}

type GeneratedVersionSummary struct {
	ID          string     `json:"id"`
	EditionDate string     `json:"edition_date"`
	Status      string     `json:"status"`
	ItemCount   int        `json:"item_count"`
	SourceCount int        `json:"source_count"`
	FollowCount int        `json:"follow_count"`
	CreatedAt   time.Time  `json:"created_at"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

type EditionSnapshot struct {
	ID          string     `json:"id"`
	EditionDate string     `json:"edition_date"`
	Status      string     `json:"status"`
	ItemCount   int        `json:"item_count"`
	SourceCount int        `json:"source_count"`
	AICount     int        `json:"ai_count"`
	ACGCount    int        `json:"acg_count"`
	FollowCount int        `json:"follow_count"`
	CreatedAt   time.Time  `json:"created_at"`
	PublishedAt *time.Time `json:"published_at,omitempty"`
}

type RunSection struct {
	RunID        string          `json:"run_id"`
	SectionKey   string          `json:"section_key"`
	Kind         string          `json:"kind"`
	FollowRunID  string          `json:"follow_run_id,omitempty"`
	Status       string          `json:"status"`
	Payload      json.RawMessage `json:"payload"`
	ErrorSummary string          `json:"error_summary,omitempty"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

type EditionPublishPayload struct {
	EditionDate   string         `json:"edition_date"`
	GenerationID  string         `json:"generation_id"`
	FollowResults []FollowResult `json:"follow_results,omitempty"`
}

type FollowStats struct {
	Total      int `json:"total"`
	Pending    int `json:"pending"`
	Continuous int `json:"continuous"`
	NewToday   int `json:"new_today"`
	Failed     int `json:"failed"`
	AckFailed  int `json:"ack_failed"`
}

type SyncStats struct {
	Pending int `json:"pending"`
	Sent    int `json:"sent"`
	Failed  int `json:"failed"`
}

type ScopeSearchStat struct {
	Completed  int    `json:"completed"`
	Failed     int    `json:"failed"`
	Candidates int    `json:"candidates"`
	LastError  string `json:"last_error,omitempty"`
}

type RecentEventRef struct {
	Title    string `json:"title"`
	EventKey string `json:"event_key"`
}

type RunSearchScope struct {
	RunID       string          `json:"run_id"`
	ScopeKey    string          `json:"scope_key"`
	SectionKind string          `json:"section_kind"`
	FollowRunID string          `json:"follow_run_id,omitempty"`
	Status      string          `json:"status"`
	Summary     json.RawMessage `json:"summary"`
	StartedAt   time.Time       `json:"started_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/pipeline"
	"github.com/great-magician-01/foundation/internal/service"
	"github.com/great-magician-01/foundation/internal/store"
)

type providerView struct {
	Name       string               `json:"name"`
	Configured bool                 `json:"configured"`
	Role       string               `json:"role"`
	Model      string               `json:"model,omitempty"`
	Usage      *model.ProviderUsage `json:"usage,omitempty"`
}

type dashboardResponse struct {
	Today       string                  `json:"today"`
	Now         time.Time               `json:"now"`
	Settings    model.Settings          `json:"settings"`
	NextRunAt   *time.Time              `json:"next_run_at,omitempty"`
	ActiveRun   *model.DailyRun         `json:"active_run,omitempty"`
	LatestRun   *model.RunSummary       `json:"latest_run,omitempty"`
	TodayRun    *model.RunSummary       `json:"today_run,omitempty"`
	Edition     *model.EditionSnapshot  `json:"edition,omitempty"`
	FollowStats model.FollowStats       `json:"follow_stats"`
	SyncStats   model.SyncStats         `json:"sync_stats"`
	Categories  []model.Category        `json:"categories"`
	Providers   map[string]providerView `json:"providers"`
	RecentRuns  []model.RunSummary      `json:"recent_runs"`
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	now := time.Now().In(s.Location)
	today := now.Format("2006-01-02")
	settings, err := s.Store.GetSettings(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	active, err := s.Store.GetActiveRun(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	runs, err := s.Store.ListRuns(ctx, 8)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	todayRun, err := s.Store.GetLatestRunForEditionDate(ctx, today)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	edition, err := s.Store.GetEditionSnapshot(ctx, today)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, s.Location)
	followStats, err := s.Store.FollowStats(ctx, dayStart, dayStart.AddDate(0, 0, 1))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	syncStats, err := s.Store.SyncStats(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	cats, err := s.Store.ListCategories(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	usages, err := s.Store.ListProviderUsage(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	usageByProvider := map[string]model.ProviderUsage{}
	for _, u := range usages {
		usageByProvider[u.Provider] = u
	}
	providers := map[string]providerView{
		"tavily":   {Name: "tavily", Role: "primary"},
		"deepseek": {Name: "deepseek", Role: "fallback", Model: s.AI.Model()},
		"cloud":    {Name: "cloud", Role: "sync", Configured: s.Cloud.Enabled()},
	}
	for _, ps := range s.Router.ProvidersStatus() {
		v := providers[ps.Name]
		v.Configured = ps.Configured
		v.Role = ps.Role
		providers[ps.Name] = v
	}
	if u, ok := usageByProvider["tavily"]; ok {
		v := providers["tavily"]
		uCopy := u
		v.Usage = &uCopy
		providers["tavily"] = v
	}
	var latest *model.RunSummary
	if len(runs) > 0 {
		latest = &runs[0]
	}
	var nextRunAt *time.Time
	if next, err := service.NextRunTime(settings.ScheduleCron, now, s.Location); err == nil {
		nextRunAt = &next
	}
	writeJSON(w, http.StatusOK, dashboardResponse{Today: today, Now: now, Settings: settings, NextRunAt: nextRunAt, ActiveRun: active, LatestRun: latest, TodayRun: todayRun, Edition: edition, FollowStats: followStats, SyncStats: syncStats, Categories: cats, Providers: providers, RecentRuns: runs})
}

func (s *Server) handleListCategories(w http.ResponseWriter, r *http.Request) {
	cats, err := s.Store.ListCategories(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": cats})
}

type categoryUpdateRequest struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	Description        string   `json:"description"`
	Enabled            bool     `json:"enabled"`
	FocusAreas         []string `json:"focus_areas"`
	MaxQueries         int      `json:"max_queries"`
	MaxResultsPerQuery int      `json:"max_results_per_query"`
	MaxItems           int      `json:"max_items"`
	MaxFetches         int      `json:"max_fetches"`
	PreferredDomains   []string `json:"preferred_domains"`
	ExcludeDomains     []string `json:"exclude_domains"`
	Languages          []string `json:"languages"`
	SearchTopic        string   `json:"search_topic"`
}

func cleanDomainListStrict(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		d, ok := pipeline.NormalizeDomainInput(s)
		if !ok {
			return nil, fmt.Errorf("域名格式无效：%s（请填写如 example.com 的域名，不要带路径或空格）", s)
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
		if len(out) > 50 {
			return nil, fmt.Errorf("域名列表最多 50 个")
		}
	}
	return out, nil
}

func cleanLanguagesStrict(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range in {
		l := strings.ToLower(strings.TrimSpace(raw))
		if l == "" {
			continue
		}
		if len(l) != 2 || l[0] < 'a' || l[0] > 'z' || l[1] < 'a' || l[1] > 'z' {
			return nil, fmt.Errorf("语言代码需为两位小写字母（如 zh、en、ja），收到：%s", raw)
		}
		if seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, l)
		if len(out) > 6 {
			return nil, fmt.Errorf("检索语言最多 6 种")
		}
	}
	return out, nil
}

func (s *Server) handleUpdateCategory(w http.ResponseWriter, r *http.Request) {
	var req categoryUpdateRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		s.writeRequestError(w, r, err)
		return
	}
	req.ID = strings.TrimSpace(req.ID)
	req.Name = strings.TrimSpace(req.Name)
	req.Description = strings.TrimSpace(req.Description)
	if req.ID != model.SectionAI && req.ID != model.SectionACG {
		s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: "仅支持更新 AI 与 ACG 分类"})
		return
	}
	if n := utf8.RuneCountInString(req.Name); n < 1 || n > 60 {
		s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: "分类名称长度需为 1-60 个字符"})
		return
	}
	if utf8.RuneCountInString(req.Description) > 500 {
		s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: "分类说明不能超过 500 个字符"})
		return
	}
	if req.MaxQueries < 1 || req.MaxQueries > 20 || req.MaxResultsPerQuery < 1 || req.MaxResultsPerQuery > 50 || req.MaxItems < 1 || req.MaxItems > 50 || req.MaxFetches < 0 || req.MaxFetches > 100 {
		s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: "查询、结果、事件或抓取预算超出允许范围（结果数 1-50，Tavily 自动按单次 20 截断）"})
		return
	}
	focus := []string{}
	seen := map[string]bool{}
	for _, area := range req.FocusAreas {
		area = strings.TrimSpace(area)
		if area == "" || seen[area] {
			continue
		}
		if utf8.RuneCountInString(area) > 60 {
			s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: "单个关注方向不能超过 60 个字符"})
			return
		}
		seen[area] = true
		focus = append(focus, area)
		if len(focus) > 20 {
			s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: "关注方向最多 20 个"})
			return
		}
	}
	if len(focus) == 0 {
		s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: "至少保留一个关注方向"})
		return
	}
	if req.SearchTopic != "" && req.SearchTopic != "mixed" && req.SearchTopic != "news" && req.SearchTopic != "general" {
		s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: "检索模式 search_topic 只能是 mixed、news 或 general"})
		return
	}
	var prefDomains, exclDomains, langs []string
	var err error
	if req.PreferredDomains != nil {
		if prefDomains, err = cleanDomainListStrict(req.PreferredDomains); err != nil {
			s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: err.Error()})
			return
		}
	}
	if req.ExcludeDomains != nil {
		if exclDomains, err = cleanDomainListStrict(req.ExcludeDomains); err != nil {
			s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: err.Error()})
			return
		}
	}
	if req.Languages != nil {
		if langs, err = cleanLanguagesStrict(req.Languages); err != nil {
			s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_category", Message: err.Error()})
			return
		}
	}
	existing, err := s.Store.GetCategory(r.Context(), req.ID)
	if errors.Is(err, store.ErrNotFound) {
		s.writeError(w, r, 404, "category_not_found", "分类不存在")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	existing.Name = req.Name
	existing.Description = req.Description
	existing.Enabled = req.Enabled
	existing.FocusAreas = focus
	existing.MaxQueries = req.MaxQueries
	existing.MaxResultsPerQuery = req.MaxResultsPerQuery
	existing.MaxItems = req.MaxItems
	existing.MaxFetches = req.MaxFetches
	if req.PreferredDomains != nil {
		existing.PreferredDomains = prefDomains
	}
	if req.ExcludeDomains != nil {
		existing.ExcludeDomains = exclDomains
	}
	if req.Languages != nil {
		existing.Languages = langs
	}
	if req.SearchTopic != "" {
		existing.SearchTopic = req.SearchTopic
	}
	updated, err := s.Store.UpdateCategory(r.Context(), existing)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": updated})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.Store.GetSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

type settingsUpdateRequest struct {
	ScheduleCron    *string `json:"schedule_cron"`
	LookbackHours   *int    `json:"lookback_hours"`
	FollowPullLimit *int    `json:"follow_pull_limit"`
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsUpdateRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		s.writeRequestError(w, r, err)
		return
	}
	if req.ScheduleCron == nil && req.LookbackHours == nil && req.FollowPullLimit == nil {
		s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_settings", Message: "没有提供需要更新的设置"})
		return
	}
	cur, err := s.Store.GetSettings(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if req.ScheduleCron != nil {
		v := strings.TrimSpace(*req.ScheduleCron)
		if err := service.ValidateCron(v); err != nil {
			s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_settings", Message: "定时表达式无效：" + err.Error()})
			return
		}
		cur.ScheduleCron = v
	}
	if req.LookbackHours != nil {
		if *req.LookbackHours < 1 || *req.LookbackHours > 720 {
			s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_settings", Message: "最大回看小时数需在 1-720 之间"})
			return
		}
		cur.LookbackHours = *req.LookbackHours
	}
	if req.FollowPullLimit != nil {
		if *req.FollowPullLimit < 1 || *req.FollowPullLimit > 200 {
			s.writeRequestError(w, r, &requestError{Status: 400, Code: "invalid_settings", Message: "关注任务拉取上限需在 1-200 之间"})
			return
		}
		cur.FollowPullLimit = *req.FollowPullLimit
	}
	updated, err := s.Store.UpdateSettings(r.Context(), cur)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if s.Scheduler != nil {
		reloadCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
		reloadErr := s.Scheduler.Reload(reloadCtx)
		cancel()
		if reloadErr != nil {
			if s.Logger != nil {
				s.Logger.Error("reload scheduler after settings update", "error", reloadErr.Error())
			}
			s.writeError(w, r, 500, "scheduler_reload_failed", "设置已保存，但调度器重载失败，请稍后重试")
			return
		}
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	if s.Logger != nil {
		s.Logger.Error("api handler failed", "path", r.URL.Path, "error", err.Error(), "request_id", requestIDFromContext(r.Context()))
	}
	s.writeError(w, r, http.StatusInternalServerError, "internal_error", "服务器内部错误")
}

func (s *Server) writeRequestError(w http.ResponseWriter, r *http.Request, err error) {
	var re *requestError
	if errors.As(err, &re) {
		s.writeError(w, r, re.Status, re.Code, re.Message)
		return
	}
	s.internalError(w, r, err)
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details ...any) {
	writeError(w, r, status, code, message, details...)
}

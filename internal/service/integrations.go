package service

import (
	"context"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/cloud"
	"github.com/great-magician-01/foundation/internal/config"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/store"
)

type IntegrationProviderView struct {
	Configured   bool   `json:"configured"`
	APIKeyMasked string `json:"api_key_masked"`
	BaseURL      string `json:"base_url"`
	Model        string `json:"model,omitempty"`
}

type IntegrationCloudView struct {
	Configured  bool   `json:"configured"`
	BaseURL     string `json:"base_url"`
	TokenMasked string `json:"token_masked"`
}

type IntegrationView struct {
	DeepSeek  IntegrationProviderView `json:"deepseek"`
	Tavily    IntegrationProviderView `json:"tavily"`
	Cloud     IntegrationCloudView    `json:"cloud"`
	UpdatedAt time.Time               `json:"updated_at"`
}

type IntegrationPatch struct {
	DeepSeekAPIKey     *string
	TavilyAPIKey       *string
	CloudBaseURL       *string
	CloudInternalToken *string
	ClearDeepSeekKey   bool
	ClearTavilyKey     bool
	ClearCloudToken    bool
}

type IntegrationService struct {
	store         *store.Store
	router        *provider.Router
	ai            *ai.Client
	cloud         *cloud.Client
	deepSeekURL   string
	deepSeekModel string
	tavilyURL     string
	mu            sync.Mutex
}

func NewIntegrationService(st *store.Store, router *provider.Router, aiClient *ai.Client, cloudClient *cloud.Client, cfg config.Config) *IntegrationService {
	return &IntegrationService{
		store: st, router: router, ai: aiClient, cloud: cloudClient,
		deepSeekURL: cfg.DeepSeekBaseURL, deepSeekModel: cfg.DeepSeekModel, tavilyURL: cfg.TavilyBaseURL,
	}
}

func (s *IntegrationService) View(ctx context.Context) (IntegrationView, error) {
	cur, err := s.store.GetIntegrationSettings(ctx)
	if err != nil {
		return IntegrationView{}, err
	}
	return s.viewFrom(cur), nil
}

func (s *IntegrationService) viewFrom(cur model.IntegrationSettings) IntegrationView {
	return IntegrationView{
		DeepSeek: IntegrationProviderView{
			Configured:   strings.TrimSpace(cur.DeepSeekAPIKey) != "",
			APIKeyMasked: maskSecret(cur.DeepSeekAPIKey),
			BaseURL:      s.deepSeekURL,
			Model:        s.deepSeekModel,
		},
		Tavily: IntegrationProviderView{
			Configured:   strings.TrimSpace(cur.TavilyAPIKey) != "",
			APIKeyMasked: maskSecret(cur.TavilyAPIKey),
			BaseURL:      s.tavilyURL,
		},
		Cloud: IntegrationCloudView{
			Configured:  strings.TrimSpace(cur.CloudBaseURL) != "" && strings.TrimSpace(cur.CloudInternalToken) != "",
			BaseURL:     cur.CloudBaseURL,
			TokenMasked: maskSecret(cur.CloudInternalToken),
		},
		UpdatedAt: cur.UpdatedAt,
	}
}

func (s *IntegrationService) Update(ctx context.Context, patch IntegrationPatch) (IntegrationView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.store.GetIntegrationSettings(ctx)
	if err != nil {
		return IntegrationView{}, err
	}
	next, err := applyIntegrationPatch(cur, patch)
	if err != nil {
		return IntegrationView{}, err
	}
	updated, err := s.store.UpdateIntegrationSettings(ctx, next)
	if err != nil {
		return IntegrationView{}, err
	}
	s.apply(updated)
	return s.viewFrom(updated), nil
}

func (s *IntegrationService) apply(v model.IntegrationSettings) {
	s.router.Configure(v.TavilyAPIKey, v.DeepSeekAPIKey)
	s.ai.SetAPIKey(v.DeepSeekAPIKey)
	s.cloud.Configure(v.CloudBaseURL, v.CloudInternalToken)
}

func applyIntegrationPatch(cur model.IntegrationSettings, patch IntegrationPatch) (model.IntegrationSettings, error) {
	next := cur
	if patch.ClearDeepSeekKey {
		next.DeepSeekAPIKey = ""
	} else if patch.DeepSeekAPIKey != nil {
		v, err := normalizeSecret(*patch.DeepSeekAPIKey, "DeepSeek API Key")
		if err != nil {
			return cur, err
		}
		if v != "" {
			next.DeepSeekAPIKey = v
		}
	}
	if patch.ClearTavilyKey {
		next.TavilyAPIKey = ""
	} else if patch.TavilyAPIKey != nil {
		v, err := normalizeSecret(*patch.TavilyAPIKey, "Tavily API Key")
		if err != nil {
			return cur, err
		}
		if v != "" {
			next.TavilyAPIKey = v
		}
	}
	if patch.CloudBaseURL != nil {
		v, err := NormalizeCloudBaseURL(*patch.CloudBaseURL)
		if err != nil {
			return cur, err
		}
		next.CloudBaseURL = v
		if next.CloudBaseURL != cur.CloudBaseURL && (patch.CloudInternalToken == nil || strings.TrimSpace(*patch.CloudInternalToken) == "") {
			next.CloudInternalToken = ""
		}
	}
	if patch.ClearCloudToken {
		next.CloudInternalToken = ""
	} else if patch.CloudInternalToken != nil {
		v, err := normalizeSecret(*patch.CloudInternalToken, "Front-line 内部令牌")
		if err != nil {
			return cur, err
		}
		if v != "" {
			next.CloudInternalToken = v
		}
	}
	return next, nil
}

func normalizeSecret(raw, label string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if utf8.RuneCountInString(v) > 1000 {
		return "", &ValidationError{Message: label + " 过长"}
	}
	if strings.ContainsAny(v, "\r\n\t\x00") {
		return "", &ValidationError{Message: label + " 不能包含控制字符或换行"}
	}
	return v, nil
}

func NormalizeCloudBaseURL(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", nil
	}
	if utf8.RuneCountInString(v) > 2048 {
		return "", &ValidationError{Message: "云端地址过长"}
	}
	if strings.ContainsAny(v, "\r\n\t\x00") {
		return "", &ValidationError{Message: "云端地址不能包含控制字符或换行"}
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", &ValidationError{Message: "云端地址必须是以 http:// 或 https:// 开头的完整地址"}
	}
	if u.User != nil {
		return "", &ValidationError{Message: "云端地址不能包含用户名或密码"}
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", &ValidationError{Message: "云端地址不能包含查询参数或片段"}
	}
	u.Path = strings.TrimRight(u.Path, "/")
	return strings.TrimRight(u.String(), "/"), nil
}

func maskSecret(raw string) string {
	v := strings.TrimSpace(raw)
	if v == "" {
		return ""
	}
	r := []rune(v)
	if len(r) <= 4 {
		return "••••"
	}
	return "••••" + string(r[len(r)-4:])
}

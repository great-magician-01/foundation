package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
)

type TavilyClient struct {
	http     HTTPClient
	recorder CallRecorder
	loc      *time.Location
}

func NewTavilyClient(baseURL, apiKey string, timeout time.Duration, recorder CallRecorder) *TavilyClient {
	return &TavilyClient{
		http:     HTTPClient{BaseURL: baseURL, APIKey: apiKey, Client: &http.Client{Timeout: timeout}, Provider: "tavily"},
		recorder: recorder,
		loc:      time.Local,
	}
}

func (c *TavilyClient) SetLocation(loc *time.Location) {
	if loc != nil {
		c.loc = loc
	}
}

func (c *TavilyClient) Name() string { return "tavily" }

func (c *TavilyClient) Usage(ctx context.Context, runID string) (*model.ProviderUsage, error) {
	start := time.Now()
	res, err := c.http.do(ctx, "GET", "/usage", nil)
	if err != nil {
		apiErr := networkAPIError("tavily", "usage", res, err)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: runID, Provider: "tavily", Operation: "usage", HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return nil, apiErr
	}
	if res.Status < 200 || res.Status >= 300 {
		apiErr := parseAPIError("tavily", "usage", res)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: runID, Provider: "tavily", Operation: "usage", ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return nil, apiErr
	}
	var parsed struct {
		Key *struct {
			Usage int64 `json:"usage"`
			Limit int64 `json:"limit"`
		} `json:"key"`
		Account *struct {
			Plan      string `json:"current_plan"`
			PlanUsage int64  `json:"plan_usage"`
			PlanLimit int64  `json:"plan_limit"`
		} `json:"account"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		apiErr := &APIError{Provider: "tavily", Operation: "usage", HTTPStatus: res.Status, Code: "decode_error", Message: textclean.Clean("invalid usage response"), Retryable: true}
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: runID, Provider: "tavily", Operation: "usage", ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return nil, apiErr
	}
	u := &model.ProviderUsage{Provider: "tavily", Raw: res.Body, CheckedAt: time.Now()}
	if parsed.Account != nil {
		u.Plan = parsed.Account.Plan
	}
	if parsed.Key != nil && parsed.Key.Limit > 0 {
		u.Used = parsed.Key.Usage
		u.Limit = parsed.Key.Limit
	} else if parsed.Account != nil {
		u.Used = parsed.Account.PlanUsage
		u.Limit = parsed.Account.PlanLimit
	}
	if u.Used < 0 {
		u.Used = 0
	}
	if u.Limit > 0 {
		u.Remaining = u.Limit - u.Used
		if u.Remaining < 0 {
			u.Remaining = 0
		}
	} else {
		u.Remaining = 0
	}
	recordCall(ctx, c.recorder, model.ProviderCall{RunID: runID, Provider: "tavily", Operation: "usage", ResponsePayload: res.Body, HTTPStatus: res.Status, Success: true, LatencyMs: int(time.Since(start).Milliseconds())})
	return u, nil
}

func (c *TavilyClient) Search(ctx context.Context, req SearchRequest) (SearchResponse, error) {
	start := time.Now()
	topic := "general"
	if req.Topic == "news" {
		topic = "news"
	}
	payload := map[string]any{
		"query":                  req.Query,
		"max_results":            clampInt(req.MaxResults, 1, 20, 10),
		"search_depth":           "basic",
		"topic":                  topic,
		"include_answer":         false,
		"include_published_date": true,
	}
	if validDateParam(req.StartDate) {
		payload["start_date"] = req.StartDate
	}
	if validDateParam(req.EndDate) {
		payload["end_date"] = req.EndDate
	}
	if lang := normalizeTavilyLanguage(req.Language); lang != "" {
		payload["language"] = lang
	}
	if inc := cleanDomainList(req.IncludeDomains, 300); len(inc) > 0 {
		payload["include_domains"] = inc
		if req.DomainMode == "prefer" {
			payload["include_domains_mode"] = "prefer"
		}
	}
	if excl := cleanDomainList(req.ExcludeDomains, 150); len(excl) > 0 {
		payload["exclude_domains"] = excl
	}
	reqPayload, _ := json.Marshal(payload)
	res, err := c.http.do(ctx, "POST", "/search", payload)
	if err != nil {
		apiErr := networkAPIError("tavily", "search", res, err)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "search", RequestPayload: reqPayload, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return SearchResponse{}, apiErr
	}
	if res.Status < 200 || res.Status >= 300 {
		apiErr := parseAPIError("tavily", "search", res)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "search", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return SearchResponse{}, apiErr
	}
	var parsed struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		apiErr := &APIError{Provider: "tavily", Operation: "search", HTTPStatus: res.Status, Code: "decode_error", Message: textclean.Clean("invalid search response"), Retryable: true}
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "search", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return SearchResponse{}, apiErr
	}
	out := SearchResponse{Provider: "tavily", Raw: res.Body}
	for _, raw := range parsed.Results {
		var r struct {
			Title         string   `json:"title"`
			URL           string   `json:"url"`
			Content       string   `json:"content"`
			RawContent    string   `json:"raw_content"`
			Score         *float64 `json:"score"`
			PublishedDate string   `json:"published_date"`
		}
		if json.Unmarshal(raw, &r) != nil || r.URL == "" {
			continue
		}
		item := SearchResult{Title: r.Title, URL: r.URL, Snippet: r.Content, Summary: firstNonEmpty(r.Content, r.RawContent), Score: r.Score, Raw: raw}
		if t := parsePublishedInLoc(r.PublishedDate, c.loc); t != nil {
			item.PublishedAt = t
		}
		out.Results = append(out.Results, item)
	}
	recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "search", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: true, Units: 1, LatencyMs: int(time.Since(start).Milliseconds())})
	return out, nil
}

func (c *TavilyClient) Extract(ctx context.Context, req FetchRequest) (FetchResponse, error) {
	start := time.Now()
	payload := map[string]any{"urls": []string{req.URL}, "extract_depth": "basic"}
	reqPayload, _ := json.Marshal(payload)
	res, err := c.http.do(ctx, "POST", "/extract", payload)
	if err != nil {
		apiErr := networkAPIError("tavily", "extract", res, err)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "extract", RequestPayload: reqPayload, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return FetchResponse{}, apiErr
	}
	if res.Status < 200 || res.Status >= 300 {
		apiErr := parseAPIError("tavily", "extract", res)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "extract", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return FetchResponse{}, apiErr
	}
	var parsed struct {
		Results []struct {
			URL        string `json:"url"`
			RawContent string `json:"raw_content"`
			Content    string `json:"content"`
		} `json:"results"`
		Failed []struct {
			URL   string `json:"url"`
			Error string `json:"error"`
		} `json:"failed_results"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		apiErr := &APIError{Provider: "tavily", Operation: "extract", HTTPStatus: res.Status, Code: "decode_error", Message: textclean.Clean("invalid extract response"), Retryable: true}
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "extract", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return FetchResponse{}, apiErr
	}
	content := ""
	url := req.URL
	for _, r := range parsed.Results {
		if s := firstNonEmpty(r.RawContent, r.Content); s != "" {
			content = s
			url = firstNonEmpty(r.URL, req.URL)
			break
		}
	}
	if content == "" {
		reason := "no extractable content"
		if len(parsed.Failed) > 0 && parsed.Failed[0].Error != "" {
			reason = parsed.Failed[0].Error
		}
		apiErr := &APIError{Provider: "tavily", Operation: "extract", HTTPStatus: 404, Code: "content_unavailable", Message: textclean.TruncateBytes(reason, 500)}
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "extract", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return FetchResponse{}, apiErr
	}
	sum := sha256.Sum256([]byte(content))
	recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "tavily", Operation: "extract", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: true, Units: 1, LatencyMs: int(time.Since(start).Milliseconds())})
	return FetchResponse{Provider: "tavily", Title: firstNonEmpty(req.Title, url), ContentMarkdown: content, SiteName: req.Site, ContentHash: hex.EncodeToString(sum[:]), Raw: res.Body}, nil
}

func parsePublished(raw string) *time.Time {
	return parsePublishedInLoc(raw, time.Local)
}

func parsePublishedInLoc(raw string, loc *time.Location) *time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if loc == nil {
		loc = time.Local
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return &t
	}
	if t, err := time.Parse(time.RFC1123Z, s); err == nil {
		return &t
	}
	if t, err := http.ParseTime(s); err == nil {
		return &t
	}
	for _, layout := range []string{time.RFC1123, "2006-01-02T15:04:05Z0700", "2006-01-02 15:04:05 -0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return &t
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return &t
		}
	}
	return nil
}

func contentHashFor(content string) string {
	h := sha256.Sum256([]byte(content))
	return hex.EncodeToString(h[:])
}

func (c *TavilyClient) String() string { return fmt.Sprintf("tavily(%s)", c.http.BaseURL) }

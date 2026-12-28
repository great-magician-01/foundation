package provider

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/textclean"
)

type DeepSeekSearchClient struct {
	http     HTTPClient
	recorder CallRecorder
	loc      *time.Location
}

func NewDeepSeekSearchClient(baseURL, apiKey string, timeout time.Duration, recorder CallRecorder) *DeepSeekSearchClient {
	return &DeepSeekSearchClient{
		http:     HTTPClient{BaseURL: baseURL, APIKey: apiKey, Client: newHTTPClient(timeout), Provider: "deepseek"},
		recorder: recorder,
		loc:      time.Local,
	}
}

func (c *DeepSeekSearchClient) SetLocation(loc *time.Location) {
	if loc != nil {
		c.loc = loc
	}
}

func (c *DeepSeekSearchClient) Name() string { return "deepseek" }

func (c *DeepSeekSearchClient) Search(ctx context.Context, req SearchRequest) (SearchResponse, error) {
	start := time.Now()
	payload := map[string]any{"type": "text", "query": buildDeepSeekWireQuery(req), "count": clampInt(req.MaxResults, 1, 50, 10), "need_content": false}
	if goal := strings.TrimSpace(req.Goal); goal != "" {
		payload["ori_question"] = textclean.TruncateRunes(goal, 300)
	}
	reqPayload, _ := json.Marshal(payload)
	res, err := c.http.do(ctx, "POST", "/v1/tools/search", payload)
	if err != nil {
		apiErr := networkAPIError("deepseek", "search", res, err)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "search", RequestPayload: reqPayload, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return SearchResponse{}, apiErr
	}
	if res.Status < 200 || res.Status >= 300 {
		apiErr := parseAPIError("deepseek", "search", res)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "search", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return SearchResponse{}, apiErr
	}
	var parsed struct {
		Type    string            `json:"type"`
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		apiErr := &APIError{Provider: "deepseek", Operation: "search", HTTPStatus: res.Status, Code: "decode_error", Message: textclean.Clean("invalid search response"), Retryable: true}
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "search", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return SearchResponse{}, apiErr
	}
	out := SearchResponse{Provider: "deepseek", Raw: res.Body}
	for _, raw := range parsed.Results {
		var r struct {
			Title       string   `json:"title"`
			URL         string   `json:"url"`
			Snippet     string   `json:"snippet"`
			Summary     string   `json:"summary"`
			SiteName    string   `json:"site_name"`
			Date        *string  `json:"date"`
			Authority   *int     `json:"authority"`
			RerankScore *float64 `json:"rerank_score"`
		}
		if json.Unmarshal(raw, &r) != nil || r.URL == "" {
			continue
		}
		item := SearchResult{Title: r.Title, URL: r.URL, Snippet: r.Snippet, Summary: firstNonEmpty(r.Summary, r.Snippet), SiteName: r.SiteName, Score: r.RerankScore, Authority: r.Authority, Raw: raw}
		if r.Date != nil {
			item.PublishedAt = parsePublishedInLoc(*r.Date, c.loc)
		}
		out.Results = append(out.Results, item)
	}
	recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "search", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: true, Units: 1, LatencyMs: int(time.Since(start).Milliseconds())})
	return out, nil
}

func (c *DeepSeekSearchClient) Fetch(ctx context.Context, req FetchRequest) (FetchResponse, error) {
	start := time.Now()
	payload := map[string]any{"url": req.URL}
	reqPayload, _ := json.Marshal(payload)
	res, err := c.http.do(ctx, "POST", "/v1/tools/fetch", payload)
	if err != nil {
		apiErr := networkAPIError("deepseek", "fetch", res, err)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "fetch", RequestPayload: reqPayload, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return FetchResponse{}, apiErr
	}
	if res.Status < 200 || res.Status >= 300 {
		apiErr := parseAPIError("deepseek", "fetch", res)
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "fetch", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return FetchResponse{}, apiErr
	}
	var parsed struct {
		Title   string `json:"title"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(res.Body, &parsed); err != nil {
		apiErr := &APIError{Provider: "deepseek", Operation: "fetch", HTTPStatus: res.Status, Code: "decode_error", Message: textclean.Clean("invalid fetch response"), Retryable: true}
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "fetch", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return FetchResponse{}, apiErr
	}
	if strings.TrimSpace(parsed.Content) == "" {
		apiErr := &APIError{Provider: "deepseek", Operation: "fetch", HTTPStatus: 404, Code: "content_unavailable", Message: "no extractable content"}
		recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "fetch", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: false, ErrorCode: apiErr.Code, ErrorMessage: apiErr.Message, LatencyMs: int(time.Since(start).Milliseconds())})
		return FetchResponse{}, apiErr
	}
	site := req.Site
	if site == "" {
		if u, err := url.Parse(req.URL); err == nil {
			site = u.Hostname()
		}
	}
	recordCall(ctx, c.recorder, model.ProviderCall{RunID: req.RunID, Provider: "deepseek", Operation: "fetch", RequestPayload: reqPayload, ResponsePayload: res.Body, HTTPStatus: res.Status, Success: true, Units: 1, LatencyMs: int(time.Since(start).Milliseconds())})
	return FetchResponse{Provider: "deepseek", Title: firstNonEmpty(parsed.Title, req.Title, req.URL), ContentMarkdown: parsed.Content, SiteName: site, ContentHash: contentHashFor(parsed.Content), Raw: res.Body}, nil
}

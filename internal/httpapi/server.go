package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"runtime/debug"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/cloud"
	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/service"
	"github.com/great-magician-01/foundation/internal/store"
	"github.com/great-magician-01/foundation/web"
)

type Deps struct {
	Store        *store.Store
	Worker       *service.RunWorker
	Outbox       *service.OutboxWorker
	Scheduler    *service.Scheduler
	Router       *provider.Router
	AI           *ai.Client
	Cloud        *cloud.Client
	Integrations *service.IntegrationService
	Logger       *slog.Logger
	Location     *time.Location
	Static       http.Handler
	AllowedHosts []string
}

type Server struct {
	Deps
}

func New(deps Deps) *Server {
	if deps.Location == nil {
		deps.Location = time.UTC
	}
	if deps.Static == nil {
		deps.Static = webassets.Handler()
	}
	return &Server{Deps: deps}
}

type ctxKey string

const requestIDKey ctxKey = "request_id"

var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{8,80}$`)

func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.recoverMiddleware, s.requestIDMiddleware, s.securityHeadersMiddleware, s.accessLogMiddleware, s.hostGuardMiddleware)
	r.Route("/api", func(api chi.Router) {
		api.Use(s.apiMethodGuard, s.apiWriteGuard)
		api.NotFound(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusNotFound, "not_found", "接口不存在")
		})
		api.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "该接口不支持此 HTTP 方法")
		})
		api.Get("/health", s.handleHealth)
		api.Get("/ready", s.handleReady)
		api.Get("/dashboard", s.handleDashboard)
		api.Get("/categories", s.handleListCategories)
		api.Post("/categories/update", s.handleUpdateCategory)
		api.Get("/settings", s.handleGetSettings)
		api.Post("/settings/update", s.handleUpdateSettings)
		api.Get("/integrations", s.handleGetIntegrations)
		api.Post("/integrations/update", s.handleUpdateIntegrations)
		api.Get("/runs", s.handleListRuns)
		api.Post("/runs/start", s.handleStartRun)
		api.Get("/runs/{id}", s.handleGetRun)
		api.Get("/follow-ups", s.handleListFollowUps)
		api.Get("/sources", s.handleListSources)
		api.Get("/sources/{id}", s.handleGetSource)
		api.Get("/sync", s.handleGetSync)
		api.Post("/sync/retry", s.handleRetrySync)
	})
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api") {
			writeError(w, r, http.StatusNotFound, "not_found", "接口不存在")
			return
		}
		s.Static.ServeHTTP(w, r)
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "该接口不支持此 HTTP 方法")
	})
	return r
}

func (s *Server) apiMethodGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodPost {
			w.Header().Set("Allow", "GET, POST")
			writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "本系统 API 只允许 GET 与 POST")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hostGuardMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.hostAllowed(r.Host) {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, r, http.StatusForbidden, "forbidden_host", "不允许的 Host 请求头")
			return
		}
		http.Error(w, "forbidden host", http.StatusForbidden)
	})
}

func (s *Server) hostAllowed(rawHost string) bool {
	rawHost = strings.TrimSpace(rawHost)
	host := rawHost
	if h, _, err := net.SplitHostPort(rawHost); err == nil {
		host = h
	} else {
		host = strings.Trim(host, "[]")
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()) {
		return true
	}
	for _, suffix := range []string{".local", ".lan", ".internal", ".home.arpa"} {
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return true
		}
	}
	for _, allowed := range s.AllowedHosts {
		allowed = strings.TrimSpace(allowed)
		if allowed == "" {
			continue
		}
		if strings.EqualFold(allowed, host) || strings.EqualFold(allowed, rawHost) {
			return true
		}
	}
	return false
}

func (s *Server) apiWriteGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || !strings.EqualFold(mt, "application/json") {
			writeError(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "POST 请求仅接受 Content-Type: application/json")
			return
		}
		if strings.EqualFold(r.Header.Get("Sec-Fetch-Site"), "cross-site") {
			writeError(w, r, http.StatusForbidden, "forbidden_origin", "拒绝跨站请求")
			return
		}
		origin := r.Header.Get("Origin")
		if origin != "" && origin != "null" {
			allowed := false
			if u, err := url.Parse(origin); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
				if strings.EqualFold(canonicalHostPort(u.Scheme, u.Host), canonicalHostPort(schemeOfReq(r), r.Host)) {
					allowed = true
				}
			}
			if !allowed && r.Header.Get("Sec-Fetch-Site") == "same-origin" {
				allowed = true
			}
			if !allowed {
				writeError(w, r, http.StatusForbidden, "forbidden_origin", "请求来源 Origin 与当前站点不一致")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func canonicalHostPort(scheme, hostport string) string {
	scheme = strings.ToLower(strings.TrimSpace(scheme))
	hostport = strings.TrimSpace(hostport)
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return strings.ToLower(strings.Trim(hostport, "[]"))
	}
	host = strings.ToLower(host)
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		return host
	}
	return net.JoinHostPort(host, port)
}

func schemeOfReq(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if xfp := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); xfp != "" {
		return strings.ToLower(xfp)
	}
	return "http"
}

func (s *Server) requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-Id"))
		if !requestIDPattern.MatchString(id) {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-Id", id)
		ctx := context.WithValue(r.Context(), requestIDKey, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (s *Server) accessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if s.Logger != nil && strings.HasPrefix(r.URL.Path, "/api/") {
			s.Logger.Info("http request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration_ms", time.Since(start).Milliseconds(), "request_id", requestIDFromContext(r.Context()))
		}
	})
}

func (s *Server) recoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if s.Logger != nil {
					s.Logger.Error("panic recovered", "panic", fmt.Sprint(rec), "stack", string(debug.Stack()), "request_id", requestIDFromContext(r.Context()))
				}
				writeError(w, r, http.StatusInternalServerError, "internal_error", "服务器内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func requestIDFromContext(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey).(string)
	return id
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

type apiErrorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
	Details   any    `json:"details,omitempty"`
}

type apiErrorEnvelope struct {
	Error apiErrorBody `json:"error"`
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code, message string, details ...any) {
	body := apiErrorEnvelope{Error: apiErrorBody{Code: code, Message: message, RequestID: requestIDFromContext(r.Context())}}
	if len(details) > 0 {
		body.Error.Details = details[0]
	}
	writeJSON(w, status, body)
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) error {
	if r.Body == nil {
		if allowEmpty {
			return nil
		}
		return &requestError{Status: http.StatusBadRequest, Code: "invalid_request", Message: "请求体不能为空"}
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if errors.Is(err, io.EOF) {
		if allowEmpty {
			return nil
		}
		return &requestError{Status: http.StatusBadRequest, Code: "invalid_request", Message: "请求体不能为空"}
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return &requestError{Status: http.StatusRequestEntityTooLarge, Code: "payload_too_large", Message: "请求体过大"}
		}
		return &requestError{Status: http.StatusBadRequest, Code: "invalid_request", Message: "请求 JSON 无效：" + err.Error()}
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return &requestError{Status: http.StatusBadRequest, Code: "invalid_request", Message: "请求体只能包含一个 JSON 对象"}
	}
	return nil
}

type requestError struct {
	Status  int
	Code    string
	Message string
}

func (e *requestError) Error() string { return e.Message }

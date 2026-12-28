package httpapi

import (
	"errors"
	"net/http"

	"github.com/great-magician-01/foundation/internal/service"
)

func (s *Server) handleGetIntegrations(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.writeError(w, r, http.StatusInternalServerError, "integration_service_unavailable", "服务配置功能不可用")
		return
	}
	view, err := s.Integrations.View(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

type integrationUpdateRequest struct {
	DeepSeekAPIKey     *string `json:"deepseek_api_key"`
	TavilyAPIKey       *string `json:"tavily_api_key"`
	CloudBaseURL       *string `json:"cloud_base_url"`
	CloudInternalToken *string `json:"cloud_internal_token"`
	ClearDeepSeekKey   bool    `json:"clear_deepseek_api_key"`
	ClearTavilyKey     bool    `json:"clear_tavily_api_key"`
	ClearCloudToken    bool    `json:"clear_cloud_internal_token"`
}

func (s *Server) handleUpdateIntegrations(w http.ResponseWriter, r *http.Request) {
	if s.Integrations == nil {
		s.writeError(w, r, http.StatusInternalServerError, "integration_service_unavailable", "服务配置功能不可用")
		return
	}
	var req integrationUpdateRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		s.writeRequestError(w, r, err)
		return
	}
	if req.DeepSeekAPIKey == nil && req.TavilyAPIKey == nil && req.CloudBaseURL == nil && req.CloudInternalToken == nil &&
		!req.ClearDeepSeekKey && !req.ClearTavilyKey && !req.ClearCloudToken {
		s.writeError(w, r, http.StatusBadRequest, "invalid_integration_settings", "没有提供任何配置变更")
		return
	}
	view, err := s.Integrations.Update(r.Context(), service.IntegrationPatch{
		DeepSeekAPIKey:     req.DeepSeekAPIKey,
		TavilyAPIKey:       req.TavilyAPIKey,
		CloudBaseURL:       req.CloudBaseURL,
		CloudInternalToken: req.CloudInternalToken,
		ClearDeepSeekKey:   req.ClearDeepSeekKey,
		ClearTavilyKey:     req.ClearTavilyKey,
		ClearCloudToken:    req.ClearCloudToken,
	})
	if err != nil {
		var ve *service.ValidationError
		if errors.As(err, &ve) {
			s.writeError(w, r, http.StatusBadRequest, "invalid_integration_settings", ve.Message)
			return
		}
		s.internalError(w, r, err)
		return
	}
	if s.Logger != nil {
		s.Logger.Info("integration settings updated",
			"deepseek_configured", view.DeepSeek.Configured,
			"tavily_configured", view.Tavily.Configured,
			"cloud_configured", view.Cloud.Configured,
			"request_id", requestIDFromContext(r.Context()),
		)
	}
	writeJSON(w, http.StatusOK, view)
}

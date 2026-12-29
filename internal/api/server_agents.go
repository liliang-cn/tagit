package api

import (
	"encoding/json"
	"net/http"

	"github.com/liliang-cn/tagit/internal/agents"
)

func (s *Server) handleAgentsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	reg := s.registryOrDefault()
	if reg == nil {
		writeJSON(w, http.StatusOK, AgentsListResponse{Items: nil})
		return
	}
	items := reg.WithResolvedAvailability(r.Context())
	writeJSON(w, http.StatusOK, AgentsListResponse{Items: items})
}

func (s *Server) handleAgentsDetect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req AgentsDetectRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	reg := s.registryOrDefault()
	report, err := agents.DetectAndSync(r.Context(), reg, req.Add, req.PruneMissing)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) registryOrDefault() *agents.Registry {
	if s.registry != nil {
		return s.registry
	}
	reg, err := agents.DefaultRegistry()
	if err != nil {
		return nil
	}
	reg.SetUserConfigPath(agents.DefaultUserConfigPath())
	_ = reg.LoadUserConfig(reg.UserConfigPath())
	return reg
}

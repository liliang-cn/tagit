package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/liliang-cn/tagit/internal/memory"
)

func (s *Server) memoryBackendInfo() *memory.BackendInfo {
	if s.mem == nil {
		info := memory.BackendInfo{Mode: "none"}
		return &info
	}
	if rep, ok := s.mem.(memory.Reporter); ok {
		info := rep.Info()
		return &info
	}
	info := memory.BackendInfo{Mode: "custom"}
	return &info
}

func (s *Server) handleMemoryInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.memoryBackendInfo())
}

func (s *Server) handleMemoryRecall(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.mem == nil {
		http.Error(w, "memory backend is disabled", http.StatusServiceUnavailable)
		return
	}
	var req MemoryRecallRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		http.Error(w, "query is required", http.StatusBadRequest)
		return
	}
	rec, err := s.mem.Recall(r.Context(), memory.Scope{Repo: strings.TrimSpace(req.Repo)}, req.Query, req.Limit)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleMemoryNote(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.mem == nil {
		http.Error(w, "memory backend is disabled", http.StatusServiceUnavailable)
		return
	}
	var req MemoryNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Fact) == "" {
		http.Error(w, "fact is required", http.StatusBadRequest)
		return
	}
	if err := s.mem.Note(r.Context(), memory.Scope{Repo: strings.TrimSpace(req.Repo)}, req.Fact, req.Tags); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

package agents

import (
	"context"
	"os/exec"
	"sync"

	"github.com/liliang-cn/tagit/internal/domain"
)

// KnownCLI describes a coding-agent CLI TagIt can auto-discover on PATH.
type KnownCLI struct {
	ID          string
	DisplayName string
	Binary      string
	Aliases     []string
}

// KnownCLIs is the ordered list of coding-agent CLIs supported by `agent detect`.
var KnownCLIs = []KnownCLI{
	{ID: "codex", DisplayName: "Codex", Binary: "codex"},
	{ID: "agy", DisplayName: "Antigravity", Binary: "agy", Aliases: []string{"antigravity"}},
	{ID: "grok", DisplayName: "Grok", Binary: "grok"},
	{ID: "gemini", DisplayName: "Gemini", Binary: "gemini"},
	{ID: "pi", DisplayName: "Pi", Binary: "pi"},
	{ID: "copilot", DisplayName: "GitHub Copilot", Binary: "copilot"},
	{ID: "opencode", DisplayName: "OpenCode", Binary: "opencode"},
	{ID: "goose", DisplayName: "Goose", Binary: "goose"},
	{ID: "claude", DisplayName: "Claude", Binary: "claude"},
}

// DetectedCLI reports one discovered CLI and whether it is already registered.
type DetectedCLI struct {
	ID          string                   `json:"id"`
	DisplayName string                   `json:"display_name"`
	Path        string                   `json:"path"`
	Available   domain.AgentAvailability `json:"availability"`
	Registered  bool                     `json:"registered"`
}

// DetectReport summarizes a detect/sync pass.
type DetectReport struct {
	Detected []DetectedCLI `json:"detected"`
	Added    []string      `json:"added,omitempty"`
	Pruned   []string      `json:"pruned,omitempty"`
}

// DetectInstalled scans PATH in parallel for known coding-agent CLIs.
func DetectInstalled(ctx context.Context, reg *Registry) []DetectedCLI {
	type slot struct {
		ok   bool
		item DetectedCLI
	}
	slots := make([]slot, len(KnownCLIs))
	var wg sync.WaitGroup
	wg.Add(len(KnownCLIs))
	for i, cli := range KnownCLIs {
		go func(idx int, c KnownCLI) {
			defer wg.Done()
			path, err := exec.LookPath(c.Binary)
			if err != nil {
				return
			}
			profile := normalizeProfile(domain.AgentProfile{
				ID:          c.ID,
				DisplayName: c.DisplayName,
				Command:     path,
				Aliases:     c.Aliases,
			})
			avail := availabilityForProfile(ctx, profile)
			registered := false
			if reg != nil {
				_, registered = reg.Get(c.ID)
			}
			slots[idx] = slot{
				ok: true,
				item: DetectedCLI{
					ID:          c.ID,
					DisplayName: c.DisplayName,
					Path:        path,
					Available:   avail,
					Registered:  registered,
				},
			}
		}(i, cli)
	}
	wg.Wait()

	out := make([]DetectedCLI, 0, len(KnownCLIs))
	for _, s := range slots {
		if s.ok {
			out = append(out, s.item)
		}
	}
	return out
}

// DetectAndSync discovers installed CLIs and optionally registers missing ones
// and/or prunes registered agents whose binaries are no longer installed.
func DetectAndSync(ctx context.Context, reg *Registry, addMissing, pruneMissing bool) (DetectReport, error) {
	InvalidateAvailabilityCache()
	report := DetectReport{}

	if pruneMissing && reg != nil {
		for _, p := range reg.List(ctx) {
			if reg.IsBuiltin(p.ID) {
				continue
			}
			if _, err := exec.LookPath(p.Command); err != nil {
				if err := reg.Remove(p.ID); err == nil {
					report.Pruned = append(report.Pruned, p.ID)
				}
			}
		}
	}

	detected := DetectInstalled(ctx, reg)
	if addMissing && reg != nil {
		for i, d := range detected {
			if d.Registered || d.Available != domain.AgentAvailabilityAvailable {
				continue
			}
			var aliases []string
			for _, k := range KnownCLIs {
				if k.ID == d.ID {
					aliases = k.Aliases
					break
				}
			}
			profile := domain.AgentProfile{
				ID:           d.ID,
				DisplayName:  d.DisplayName,
				Command:      d.Path,
				Availability: d.Available,
				Aliases:      aliases,
			}
			if err := reg.Add(profile); err == nil {
				report.Added = append(report.Added, d.ID)
				detected[i].Registered = true
			}
		}
	}
	report.Detected = detected

	if reg != nil && (len(report.Added) > 0 || len(report.Pruned) > 0) && reg.UserConfigPath() != "" {
		if err := reg.SaveUserConfig(); err != nil {
			return report, err
		}
	}
	return report, nil
}

package agents

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/liliang-cn/tagit/internal/domain"
)

const availabilityCacheTTL = 15 * time.Second

type availabilityCacheEntry struct {
	state     domain.AgentAvailability
	checkedAt time.Time
}

var (
	availMu    sync.RWMutex
	availCache = map[string]availabilityCacheEntry{}
)

// InvalidateAvailabilityCache clears cached CLI availability probes so the next
// lookup runs fresh healthchecks immediately.
func InvalidateAvailabilityCache() {
	availMu.Lock()
	clear(availCache)
	availMu.Unlock()
}

func cacheKey(profile domain.AgentProfile) string {
	return profile.Command + "\x00" + strings.Join(profile.HealthcheckArgs, "\x00")
}

// Resolve finds an agent by id, command, or alias and refreshes availability from PATH.
func (r *Registry) Resolve(ctx context.Context, name string) (domain.AgentProfile, bool) {
	needle := strings.TrimSpace(strings.ToLower(name))
	for _, profile := range r.List(context.Background()) {
		if matchesProfile(profile, needle) {
			profile.Availability = availabilityForProfile(ctx, profile)
			return profile, true
		}
	}
	return domain.AgentProfile{}, false
}

// WithResolvedAvailability updates all profiles based on the current PATH in parallel.
func (r *Registry) WithResolvedAvailability(ctx context.Context) []domain.AgentProfile {
	profiles := r.List(ctx)
	if len(profiles) <= 1 {
		for i := range profiles {
			profiles[i].Availability = availabilityForProfile(ctx, profiles[i])
		}
		return profiles
	}
	var wg sync.WaitGroup
	wg.Add(len(profiles))
	for i := range profiles {
		go func(idx int) {
			defer wg.Done()
			profiles[idx].Availability = availabilityForProfile(ctx, profiles[idx])
		}(i)
	}
	wg.Wait()
	return profiles
}

func availabilityForProfile(ctx context.Context, profile domain.AgentProfile) domain.AgentAvailability {
	// Fast path: if the executable no longer exists on disk/PATH, never return a stale "available".
	resolvedPath, err := exec.LookPath(profile.Command)
	if err != nil {
		return domain.AgentAvailabilityPlanned
	}

	key := resolvedPath + "\x00" + cacheKey(profile)
	availMu.RLock()
	if entry, ok := availCache[key]; ok && time.Since(entry.checkedAt) < availabilityCacheTTL {
		availMu.RUnlock()
		return entry.state
	}
	availMu.RUnlock()

	healthcheckArgs := profile.HealthcheckArgs
	if len(healthcheckArgs) == 0 {
		healthcheckArgs = []string{"--help"}
	}

	checkCtx := ctx
	if checkCtx == nil {
		checkCtx = context.Background()
	}
	checkCtx, cancel := context.WithTimeout(checkCtx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(checkCtx, resolvedPath, healthcheckArgs...)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	runErr := cmd.Run()

	state := domain.AgentAvailabilityPlanned
	switch {
	case runErr == nil:
		state = domain.AgentAvailabilityAvailable
	case errors.Is(checkCtx.Err(), context.DeadlineExceeded):
		state = domain.AgentAvailabilityPlanned
	default:
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			state = domain.AgentAvailabilityAvailable
		}
	}

	availMu.Lock()
	availCache[key] = availabilityCacheEntry{state: state, checkedAt: time.Now()}
	availMu.Unlock()
	return state
}

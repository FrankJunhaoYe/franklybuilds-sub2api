package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/domain"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

const (
	channelCandyMaxProbes               = 64
	ChannelMonitorV2CandyHistoryDefault = 100
	ChannelMonitorV2CandyHistoryMin     = 15
	ChannelMonitorV2CandyHistoryMax     = 100
	ChannelMonitorV2CandyRetention      = 24 * time.Hour
)

// Keep the original candy_* configuration and API fields across upgrades.
type ChannelMonitorV2CandyProbe struct {
	GroupID         int64  `json:"group_id"`
	Enabled         bool   `json:"enabled"`
	Model           string `json:"model"`
	ReferenceModel  string `json:"reference_model,omitempty"`
	ReasoningEffort string `json:"reasoning_effort"`
	IntervalMinutes int    `json:"interval_minutes"`
}

func (p ChannelMonitorV2CandyProbe) key() string {
	// Never reinterpret old logic answers as model fingerprints.
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("dubias-v1:%q:%q:%s:%d", p.Model, p.expectedFingerprint(), p.ReasoningEffort, p.IntervalMinutes))))
}

type ChannelMonitorV2CandyResult struct {
	ID               int64     `json:"-"`
	GroupID          int64     `json:"-"`
	ConfigKey        string    `json:"-"`
	CheckedAt        time.Time `json:"checked_at"`
	Verdict          string    `json:"verdict"`
	LatencyMs        int64     `json:"latency_ms"`
	FingerprintModel string    `json:"fingerprint_model,omitempty"`
	Reason           string    `json:"reason,omitempty"`
}

type ChannelMonitorV2CandyHistory struct {
	Model           string                        `json:"model"`
	ReferenceModel  string                        `json:"reference_model,omitempty"`
	ReasoningEffort string                        `json:"reasoning_effort"`
	IntervalMinutes int                           `json:"interval_minutes"`
	HistoryLimit    int                           `json:"history_limit"`
	Results         []ChannelMonitorV2CandyResult `json:"results"`
}

// ChannelMonitorV2CandyScope selects one active probe's retained samples.
type ChannelMonitorV2CandyScope struct {
	GroupID   int64
	ConfigKey string
}

type ChannelMonitorV2CandyRepository interface {
	ClaimCandyProbe(context.Context, ChannelMonitorV2CandyProbe, string, time.Time, int) (int64, error)
	FinishCandyProbe(context.Context, ChannelMonitorV2CandyResult) error
	CandyHistory(context.Context, []ChannelMonitorV2CandyScope, time.Time, int) ([]ChannelMonitorV2CandyResult, error)
	PruneCandyHistory(context.Context, time.Time) error
}

type ChannelMonitorV2CandyService struct {
	library  channelFingerprintLibrary
	config   ChannelMonitorV2Repository
	repo     ChannelMonitorV2CandyRepository
	groups   GroupRepository
	tests    *AccountTestService
	gateway  *GatewayService
	openai   *OpenAIGatewayService
	settings channelMonitorRuntimeReader
	now      func() time.Time
}

func newChannelMonitorV2CandyService(repo ChannelMonitorV2Repository, groups GroupRepository, tests *AccountTestService, gateway *GatewayService, openai *OpenAIGatewayService, settings channelMonitorRuntimeReader) *ChannelMonitorV2CandyService {
	store, ok := repo.(ChannelMonitorV2CandyRepository)
	if !ok || groups == nil {
		return nil
	}
	return &ChannelMonitorV2CandyService{config: repo, repo: store, groups: groups, tests: tests, gateway: gateway, openai: openai, settings: settings, now: time.Now}
}

func candyProbeIdentity(p ChannelMonitorV2CandyProbe) string {
	return fmt.Sprintf("%d\x00%s\x00%s", p.GroupID, p.Model, p.ReasoningEffort)
}

func normalizeChannelMonitorV2CandyHistoryLimit(limit int) (int, error) {
	if limit == 0 {
		return ChannelMonitorV2CandyHistoryDefault, nil
	}
	if limit < ChannelMonitorV2CandyHistoryMin || limit > ChannelMonitorV2CandyHistoryMax {
		return 0, fmt.Errorf("%w: fingerprint history limit must be %d-%d", ErrChannelMonitorV2InvalidConfig, ChannelMonitorV2CandyHistoryMin, ChannelMonitorV2CandyHistoryMax)
	}
	return limit, nil
}

// EffectiveChannelMonitorV2CandyHistoryLimit maps a missing or out-of-range
// value to the default so reads and queries stay inside the stored range.
func EffectiveChannelMonitorV2CandyHistoryLimit(limit int) int {
	normalized, err := normalizeChannelMonitorV2CandyHistoryLimit(limit)
	if err != nil {
		return ChannelMonitorV2CandyHistoryDefault
	}
	return normalized
}

func normalizeChannelMonitorV2CandyProbes(probes []ChannelMonitorV2CandyProbe) error {
	if len(probes) > channelCandyMaxProbes {
		return fmt.Errorf("%w: at most %d fingerprint probes", ErrChannelMonitorV2InvalidConfig, channelCandyMaxProbes)
	}
	seen := map[string]bool{}
	for i := range probes {
		p := &probes[i]
		if p.GroupID <= 0 {
			return fmt.Errorf("%w: invalid fingerprint group", ErrChannelMonitorV2InvalidConfig)
		}
		p.Model = strings.TrimSpace(p.Model)
		p.ReferenceModel = strings.TrimSpace(p.ReferenceModel)
		if len(p.ReferenceModel) > 100 || p.expectedFingerprint() == "" {
			return fmt.Errorf("%w: invalid fingerprint reference model", ErrChannelMonitorV2InvalidConfig)
		}
		if p.Model == "" || len(p.Model) > 100 {
			return fmt.Errorf("%w: fingerprint model is required (maximum 100 bytes)", ErrChannelMonitorV2InvalidConfig)
		}
		if p.ReasoningEffort == "" {
			p.ReasoningEffort = "default"
		}
		p.ReasoningEffort = strings.ToLower(strings.TrimSpace(p.ReasoningEffort))
		switch p.ReasoningEffort {
		case "default", "minimal", "low", "medium", "high", "xhigh":
		default:
			return fmt.Errorf("%w: invalid fingerprint reasoning effort", ErrChannelMonitorV2InvalidConfig)
		}
		if seen[candyProbeIdentity(*p)] {
			return fmt.Errorf("%w: duplicate fingerprint model %q for group %d", ErrChannelMonitorV2InvalidConfig, p.Model, p.GroupID)
		}
		seen[candyProbeIdentity(*p)] = true
		if p.IntervalMinutes == 0 {
			p.IntervalMinutes = 1
		}
		if p.IntervalMinutes < 1 || p.IntervalMinutes > 1440 {
			return fmt.Errorf("%w: fingerprint interval must be 1-1440 minutes", ErrChannelMonitorV2InvalidConfig)
		}
	}
	return nil
}

func (s *ChannelMonitorV2CandyService) validateGroups(ctx context.Context, probes []ChannelMonitorV2CandyProbe) error {
	for _, p := range probes {
		group, err := s.groups.GetByIDLite(ctx, p.GroupID)
		if err != nil || group == nil {
			return fmt.Errorf("%w: fingerprint group %d is unavailable", ErrChannelMonitorV2InvalidConfig, p.GroupID)
		}
	}
	return nil
}

// loop keeps synthetic checks independent of passive rollup cadence and leases.
func (s *ChannelMonitorV2CandyService) loop(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.RunDue(ctx, s.now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// RunDue checks configured groups without recording user billing or acting on
// the account's quality rules. A database claim deduplicates each probe slot.
func (s *ChannelMonitorV2CandyService) RunDue(ctx context.Context, now time.Time) {
	pruneCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := s.repo.PruneCandyHistory(pruneCtx, now); err != nil {
		logger.LegacyPrintf("service.channel_monitor_v2", "fingerprint retention failed: %v", err)
	}
	if s.settings == nil || !s.settings.GetChannelMonitorRuntime(pruneCtx).PassiveAggregationAllowed() {
		return
	}
	cfg, err := s.config.GetConfig(pruneCtx)
	if err != nil || cfg == nil || !cfg.Enabled || len(cfg.CandyProbes) == 0 {
		return
	}
	jobs := make(chan ChannelMonitorV2CandyProbe)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for probe := range jobs {
				s.runOne(ctx, probe, cfg, now)
			}
		}()
	}
	for _, probe := range cfg.CandyProbes {
		if !probe.Enabled || (len(cfg.GroupIDs) > 0 && !slices.Contains(cfg.GroupIDs, probe.GroupID)) {
			continue
		}
		select {
		case jobs <- probe:
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return
		}
	}
	close(jobs)
	wg.Wait()
}

func (s *ChannelMonitorV2CandyService) runOne(ctx context.Context, probe ChannelMonitorV2CandyProbe, cfg *ChannelMonitorV2Config, tick time.Time) {
	runCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	if runCtx.Err() != nil || !s.settings.GetChannelMonitorRuntime(runCtx).PassiveAggregationAllowed() {
		return
	}
	group, err := s.groups.GetByIDLite(runCtx, probe.GroupID)
	if err != nil || group == nil || group.Status != StatusActive {
		return
	}
	platformEnabled := false
	for _, p := range cfg.Platforms {
		if p.Enabled && (p.Platform == group.Platform || group.Platform == PlatformComposite) {
			platformEnabled = true
			break
		}
	}
	if !platformEnabled {
		return
	}
	slot := tick.UTC().Truncate(time.Duration(probe.IntervalMinutes) * time.Minute)
	id, err := s.repo.ClaimCandyProbe(runCtx, probe, probe.key(), slot, cfg.Version)
	if err != nil {
		logger.LegacyPrintf("service.channel_monitor_v2", "fingerprint claim group=%d model=%s failed: %v", probe.GroupID, probe.Model, err)
		return
	}
	if id == 0 {
		return
	}
	result := ChannelMonitorV2CandyResult{ID: id, GroupID: probe.GroupID, ConfigKey: probe.key(), CheckedAt: s.now(), Verdict: "error", Reason: "interrupted"}
	defer func() {
		result.LatencyMs = s.now().Sub(result.CheckedAt).Milliseconds()
		if recover() != nil {
			result.Verdict = "error"
			result.Reason = "probe_failed"
		}
		saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.repo.FinishCandyProbe(saveCtx, result); err != nil {
			logger.LegacyPrintf("service.channel_monitor_v2", "fingerprint save group=%d failed: %v", probe.GroupID, err)
		}
	}()
	expected := probe.expectedFingerprint()
	detector, supported := s.library.get(runCtx, expected)
	if runCtx.Err() != nil {
		result.Reason = "timeout"
		return
	}
	if detector == nil {
		result.Reason = "library_unavailable"
		return
	}
	if !supported {
		result.Verdict, result.Reason = "inconclusive", "unknown_model"
		return
	}
	challenges, err := lmfpd.GenerateChallenges(1)
	if err != nil {
		result.Reason = "probe_failed"
		return
	}
	challenge := challenges[0]
	sample, err := s.probeGroup(runCtx, group, probe, challenge.Prompt)
	if runCtx.Err() != nil {
		result.Reason = "timeout"
		return
	}
	if err != nil || sample == nil || sample.Status != "success" {
		result.Reason = "probe_failed"
		return
	}
	analysis, err := detector.Analyze([]lmfpd.Output{{Text: sample.ResponseText, ExpectedCount: challenge.ExpectedCount}}, false)
	if err != nil || analysis == nil {
		result.Reason = "analysis_failed"
		return
	}
	s.library.rememberModels(detector, analysis.Results)
	result.matchFingerprint(expected, analysis)
}

func (s *ChannelMonitorV2CandyService) probeGroup(ctx context.Context, group *Group, probe ChannelMonitorV2CandyProbe, prompt string) (*ScheduledTestResult, error) {
	platform, model := group.Platform, probe.Model
	if platform == PlatformComposite {
		decision, matched, err := s.gateway.resolveCompositeRouteDecision(ctx, group, model, CompositeRouteEndpointAny)
		if err != nil {
			return nil, err
		}
		if !matched {
			return nil, ErrNoAvailableAccounts
		}
		ctx = WithCompositeRouteDecision(ctx, decision)
		platform = decision.TargetPlatform
		if upstreamModel := strings.TrimSpace(decision.UpstreamModel); upstreamModel != "" {
			model = upstreamModel
		}
	}
	ctx = withQualityGroup(ctx, &group.ID)
	var selection *AccountSelectionResult
	var err error
	if domain.UsesOpenAIGateway(platform) {
		selection, _, err = s.openai.SelectAccountWithSchedulerForCapability(ctx, &group.ID, "", "", model, nil,
			OpenAIUpstreamTransportAny, OpenAIEndpointCapabilityChatCompletions, false, false, true, platform)
	} else {
		selection, err = s.gateway.SelectAccountWithLoadAwareness(ctx, &group.ID, "", model, nil, "", 0)
	}
	if err != nil {
		return nil, err
	}
	if selection == nil || selection.Account == nil || !selection.Acquired {
		return nil, ErrNoAvailableAccounts
	}
	if selection.ReleaseFunc != nil {
		defer selection.ReleaseFunc()
	}
	// Simple mode and gateway fallback can select outside the configured group.
	if !slices.Contains(selection.Account.GroupIDs, group.ID) {
		return nil, ErrNoAvailableAccounts
	}
	ctx = context.WithValue(ctx, fingerprintProbeKey{}, probe.ReasoningEffort)
	return s.tests.runBackground(ctx, selection.Account.ID, model, prompt)
}

func (s *ChannelMonitorV2CandyService) attachHistory(ctx context.Context, matrix *ChannelMonitorV2Matrix, cfg *ChannelMonitorV2Config, admin bool) error {
	if len(cfg.CandyProbes) == 0 {
		return nil
	}
	present := map[int64]bool{}
	for _, row := range matrix.Items {
		if row.GroupID != nil {
			present[*row.GroupID] = true
		}
	}
	scopes := make([]ChannelMonitorV2CandyScope, 0, len(cfg.CandyProbes))
	expectedByScope := make(map[ChannelMonitorV2CandyScope]string, len(cfg.CandyProbes))
	byGroup := map[int64][]ChannelMonitorV2CandyProbe{}
	for _, p := range cfg.CandyProbes {
		if !p.Enabled || !present[p.GroupID] {
			continue
		}
		scope := ChannelMonitorV2CandyScope{GroupID: p.GroupID, ConfigKey: p.key()}
		scopes = append(scopes, scope)
		expectedByScope[scope] = p.expectedFingerprint()
		byGroup[p.GroupID] = append(byGroup[p.GroupID], p)
	}
	if len(scopes) == 0 {
		return nil
	}
	limit := EffectiveChannelMonitorV2CandyHistoryLimit(cfg.CandyHistoryLimit)
	// Only groups already admitted by the matrix's server-side scope are read.
	history, err := s.repo.CandyHistory(ctx, scopes, s.now().Add(-ChannelMonitorV2CandyRetention), limit)
	if err != nil {
		return err
	}
	byProbe := map[ChannelMonitorV2CandyScope][]ChannelMonitorV2CandyResult{}
	for _, r := range history {
		scope := ChannelMonitorV2CandyScope{GroupID: r.GroupID, ConfigKey: r.ConfigKey}
		expected, ok := expectedByScope[scope]
		if !ok {
			continue
		}
		// Re-evaluate retained mismatches without rewriting stored samples.
		if r.Verdict == "incorrect" && fingerprintMatches(expected, r.FingerprintModel) {
			r.Verdict = "correct"
		}
		if !admin {
			switch r.Reason {
			case "unknown_model", "not_model", "insufficient_sample":
			default:
				r.Reason = ""
			}
		}
		byProbe[scope] = append(byProbe[scope], r)
	}
	for i := range matrix.Items {
		row := &matrix.Items[i]
		if row.GroupID == nil {
			continue
		}
		probes := byGroup[*row.GroupID]
		if len(probes) == 0 {
			continue
		}
		checks := make([]ChannelMonitorV2CandyHistory, 0, len(probes))
		for _, p := range probes {
			if row.Model != "" && row.Model != p.Model {
				continue
			}
			results := byProbe[ChannelMonitorV2CandyScope{GroupID: p.GroupID, ConfigKey: p.key()}]
			if results == nil {
				results = []ChannelMonitorV2CandyResult{}
			}
			checks = append(checks, ChannelMonitorV2CandyHistory{
				Model: p.Model, ReferenceModel: p.ReferenceModel, ReasoningEffort: p.ReasoningEffort, IntervalMinutes: p.IntervalMinutes,
				HistoryLimit: limit, Results: results,
			})
		}
		if len(checks) == 0 {
			continue
		}
		row.CandyChecks = checks
		first := checks[0]
		row.Candy = &first
	}
	return nil
}

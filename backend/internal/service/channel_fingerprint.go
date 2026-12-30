package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// The channel monitor owns routing and authentication. Only the public reference
// data is loaded by Dubias. Replies are scored locally and never sent to a proxy.
type channelFingerprintLibrary struct {
	mu       sync.Mutex
	detector *lmfpd.Detector
	nextLoad time.Time
	models   map[string]struct{}
}

func loadChannelFingerprints(ctx context.Context) (*lmfpd.Detector, error) {
	opts := lmfpd.LoadOptions{}
	if dir := strings.TrimSpace(os.Getenv("CHANNEL_MONITOR_V2_DUBIAS_DATA_DIR")); dir != "" {
		// The SDK also accepts URLs. An offline override must never select an
		// alternate network source or silently fall back to a cached download.
		if !filepath.IsAbs(dir) {
			return nil, errors.New("CHANNEL_MONITOR_V2_DUBIAS_DATA_DIR must be an absolute directory")
		}
		opts.Sources = []string{dir}
	}
	return lmfpd.Load(ctx, opts)
}

// Reuse the reference features across probes. The SDK refreshes its disk cache
// in the background. Reload periodically so a long-running server picks it up.
func (l *channelFingerprintLibrary) get(ctx context.Context, expected string) (*lmfpd.Detector, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !time.Now().Before(l.nextLoad) {
		loadCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
		d, err := loadChannelFingerprints(loadCtx)
		if err != nil {
			logger.LegacyPrintf("service.channel_monitor_v2", "fingerprint reference library unavailable: %v", err)
			l.nextLoad = time.Now().Add(5 * time.Minute)
		} else {
			if l.detector == nil || l.detector.BuiltAt() != d.BuiltAt() {
				l.models = nil
			}
			l.detector = d
			l.nextLoad = time.Now().Add(6 * time.Hour)
		}
	}
	_, supported := l.models[expected]
	return l.detector, l.models == nil || supported
}

// A ranking contains every reference ID. After the first ranking, skip paid
// requests for targets that the loaded library cannot identify.
func (l *channelFingerprintLibrary) rememberModels(d *lmfpd.Detector, ranking []lmfpd.AnalysisResult) {
	if len(ranking) == 0 {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if d != l.detector || l.models != nil {
		return
	}
	l.models = make(map[string]struct{}, len(ranking))
	for _, candidate := range ranking {
		l.models[fingerprintModelID(candidate.Model)] = struct{}{}
	}
}

var (
	claudeVersionID = regexp.MustCompile(`^(claude-(?:opus|sonnet|haiku|fable)-[0-9]+)-([0-9]+)$`)
	modelDateSuffix = regexp.MustCompile(`-20[0-9]{2}-?[0-9]{2}-?[0-9]{2}$`)
)

// Normalize provider namespaces, dated snapshots and Claude's 4-6 / 4.6
// spelling. Never accept a family/prefix match across different model variants.
func fingerprintModelID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	id = id[strings.LastIndexByte(id, '/')+1:]
	id = modelDateSuffix.ReplaceAllString(id, "")
	return claudeVersionID.ReplaceAllString(id, "$1.$2")
}

func (p ChannelMonitorV2CandyProbe) expectedFingerprint() string {
	if p.ReferenceModel != "" {
		return fingerprintModelID(p.ReferenceModel)
	}
	return fingerprintModelID(p.Model)
}

// Only a 6.3 Astra probe accepts these two earlier Astra fingerprints.
// Keep the original candidate ID for the monitor's closest-model detail.
func fingerprintMatches(expected, closest string) bool {
	id := fingerprintModelID(closest)
	return id == expected || (expected == "gpt-6.3-astra" && (id == "gpt-6-astra" || id == "gpt-6.2-astra"))
}

// Single-reply rankings have no calibrated probabilities. Compare the first
// candidate only when the requested model is actually present in the bank.
func (r *ChannelMonitorV2CandyResult) matchFingerprint(expected string, a *lmfpd.Analysis) {
	r.Verdict, r.Reason, r.FingerprintModel = "inconclusive", "insufficient_sample", ""
	if a.Decision == "not_model" {
		r.Reason = "not_model"
		return
	}
	if (a.Decision != "partial" && a.Decision != "scored") || a.UsedOutputs == 0 || len(a.Results) == 0 {
		return
	}
	for _, candidate := range a.Results {
		if expected != "" && fingerprintModelID(candidate.Model) == expected {
			r.FingerprintModel = a.Results[0].Model
			r.Verdict, r.Reason = "incorrect", ""
			if fingerprintMatches(expected, r.FingerprintModel) {
				r.Verdict = "correct"
			}
			return
		}
	}
	r.Reason = "unknown_model"
}

// Some connectivity tests cap output at 128 or 256 tokens, too short for
// roughly 300 integers. Leave the normal test and account-quality limits alone.
const fingerprintMaxTokens = 2048

type fingerprintProbeKey struct{}

func isFingerprintProbe(ctx context.Context) bool {
	return ctx.Value(fingerprintProbeKey{}) != nil
}

func allowFingerprintOutput(ctx context.Context, payload map[string]any) {
	if isFingerprintProbe(ctx) {
		payload["max_tokens"] = fingerprintMaxTokens
	}
}

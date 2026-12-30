//go:build unit

package service

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	lmfpd "github.com/Ikaleio/dubias/sdk/go"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestChannelFingerprintClaudeStream(t *testing.T) {
	challenges, err := lmfpd.GenerateChallenges(1)
	require.NoError(t, err)
	prompt := challenges[0].Prompt
	account := newAnthropicAPIKeyAccountForTest()
	const stream = `data: {"type":"content_block_delta","delta":{"text":"33, 82,"}}

data: {"type":"content_block_delta","delta":{"text":" 105, 4"}}

data: {"type":"message_stop"}

`
	upstream := &anthropicHTTPUpstreamRecorder{resp: newJSONResponse(http.StatusOK, stream)}
	svc := &AccountTestService{
		cfg:          &config.Config{},
		accountRepo:  &accountTestLoggingRepo{account: account},
		httpUpstream: upstream,
	}
	ctx := context.WithValue(context.Background(), fingerprintProbeKey{}, "default")
	result, err := svc.runBackground(ctx, account.ID, "claude-haiku-4-5", prompt)
	require.NoError(t, err)
	require.Equal(t, "success", result.Status, result.ErrorMessage)
	require.Equal(t, prompt, gjson.GetBytes(upstream.lastBody, "messages.0.content").String())
	require.EqualValues(t, fingerprintMaxTokens, gjson.GetBytes(upstream.lastBody, "max_tokens").Int())
	require.Equal(t, "33, 82, 105, 4", result.ResponseText)
}

func TestChannelFingerprintNativeAnthropicErrorLeavesAccountAlone(t *testing.T) {
	account := anthropicProtocolCNAccount(314, PlatformKimi, map[string]any{
		"base_url": "https://api.moonshot.cn/anthropic",
	})
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		svc, upstream := adaptiveCNAccountTestService(account, newJSONResponse(status, "unavailable"))
		ctx := context.WithValue(context.Background(), fingerprintProbeKey{}, "default")
		result, err := svc.runBackground(ctx, account.ID, "kimi-k2.5", "fingerprint prompt")
		require.NoError(t, err)
		require.Equal(t, "failed", result.Status)
		require.Len(t, upstream.requests, 1)
		require.Equal(t, "fingerprint prompt", gjson.GetBytes(upstream.lastBody, "messages.0.content.0.text").String())
		require.EqualValues(t, fingerprintMaxTokens, gjson.GetBytes(upstream.lastBody, "max_tokens").Int())
		require.Zero(t, svc.accountRepo.(*openAIAccountTestRepo).setErrorID)
	}
}

func TestChannelFingerprintMatch(t *testing.T) {
	ranking := []lmfpd.AnalysisResult{{Model: "claude-sonnet-4.6"}, {Model: "claude-sonnet-5"}}
	for _, tc := range []struct {
		decision, target, verdict, reason, closest string
	}{
		{"partial", "anthropic/Claude-Sonnet-4-6-20260217", "correct", "", "claude-sonnet-4.6"},
		{"scored", "claude-sonnet-4.6", "correct", "", "claude-sonnet-4.6"},
		{"partial", "claude-sonnet-5", "incorrect", "", "claude-sonnet-4.6"},
		{"partial", "claude-sonnet-4", "inconclusive", "unknown_model", ""},
		{"partial", "claude-sonnet-4.6-mini", "inconclusive", "unknown_model", ""},
		{"unscorable", "claude-sonnet-4.6", "inconclusive", "insufficient_sample", ""},
		{"not_model", "claude-sonnet-4.6", "inconclusive", "not_model", ""},
	} {
		t.Run(tc.decision+" "+tc.target, func(t *testing.T) {
			result := ChannelMonitorV2CandyResult{Verdict: "error", Reason: "interrupted"}
			result.matchFingerprint(fingerprintModelID(tc.target), &lmfpd.Analysis{Decision: tc.decision, UsedOutputs: 1, Results: ranking})
			require.Equal(t, tc.verdict, result.Verdict)
			require.Equal(t, tc.reason, result.Reason)
			require.Equal(t, tc.closest, result.FingerprintModel)
		})
	}
	require.Equal(t, "gpt-5.4", fingerprintModelID(" OpenAI/gpt-5.4-2026-03-05 "))
	require.Equal(t, "deepseek-v4-pro-0813", fingerprintModelID("deepseek-v4-pro-0813"))
}

func TestChannelFingerprintAstraMatches(t *testing.T) {
	const astra63 = "gpt-6.3-astra"
	for _, tc := range []struct {
		expected, closest, verdict string
	}{
		{astra63, "gpt-6-astra", "correct"},
		{astra63, "openai/GPT-6.2-Astra-2026-11-17", "correct"},
		{astra63, "gpt-6.2-sol", "incorrect"},
		{astra63, "gpt-6-astra-mini", "incorrect"},
		{"gpt-6.2-astra", astra63, "incorrect"},
		{"gpt-6-astra", "gpt-6.2-astra", "incorrect"},
	} {
		t.Run(tc.expected+"/"+tc.closest, func(t *testing.T) {
			var result ChannelMonitorV2CandyResult
			result.matchFingerprint(tc.expected, &lmfpd.Analysis{
				Decision: "partial", UsedOutputs: 1,
				Results: []lmfpd.AnalysisResult{{Model: tc.closest}, {Model: tc.expected}},
			})
			require.Equal(t, tc.verdict, result.Verdict)
			require.Equal(t, tc.closest, result.FingerprintModel)
		})
	}
}

func TestChannelFingerprintProbeCompatibility(t *testing.T) {
	probes := []ChannelMonitorV2CandyProbe{{GroupID: 1, Model: "gpt-5.4", IntervalMinutes: 2}}
	require.NoError(t, normalizeChannelMonitorV2CandyProbes(probes))
	p := probes[0]
	oldKey := fmt.Sprintf("%x", sha256.Sum256([]byte("candy-v2:gpt-5.4:default:2")))
	require.NotEqual(t, oldKey, p.key())
	require.Equal(t, "gpt-5.4", p.expectedFingerprint())
	probes[0].ReferenceModel = " gpt-6.2-sol "
	require.NoError(t, normalizeChannelMonitorV2CandyProbes(probes))
	require.Equal(t, "gpt-6.2-sol", probes[0].expectedFingerprint())
	require.NotEqual(t, p.key(), probes[0].key())
	require.ErrorIs(t, normalizeChannelMonitorV2CandyProbes(append(probes, p)), ErrChannelMonitorV2InvalidConfig)
	probes[0].ReferenceModel = strings.Repeat("a", 101)
	require.ErrorIs(t, normalizeChannelMonitorV2CandyProbes(probes), ErrChannelMonitorV2InvalidConfig)

	ctx := context.Background()
	payload := buildBedrockTestPayload("claude-sonnet-4-6", "hi")
	allowFingerprintOutput(ctx, payload)
	require.Equal(t, 256, payload["max_tokens"])
	ctx = context.WithValue(ctx, fingerprintProbeKey{}, "default")
	allowFingerprintOutput(ctx, payload)
	require.Equal(t, fingerprintMaxTokens, payload["max_tokens"])
	require.Empty(t, accountProbeReasoningEffort(ctx, &Account{Platform: PlatformOpenAI}, p.Model))
}

func TestChannelFingerprintLibrarySkipsMissingModelsAndSurvivesRefreshFailure(t *testing.T) {
	ctx := context.Background()
	t.Setenv("CHANNEL_MONITOR_V2_DUBIAS_DATA_DIR", "https://example.invalid/")
	_, err := loadChannelFingerprints(ctx)
	require.ErrorContains(t, err, "absolute directory")
	t.Setenv("CHANNEL_MONITOR_V2_DUBIAS_DATA_DIR", t.TempDir())
	l := channelFingerprintLibrary{}
	d, _ := l.get(ctx, "gpt-5.4")
	require.Nil(t, d)
	require.True(t, l.nextLoad.After(time.Now()))
	l.detector = &lmfpd.Detector{}
	l.rememberModels(l.detector, []lmfpd.AnalysisResult{{Model: "gpt-5.4"}})
	_, ok := l.get(ctx, "gpt-5.4-mini")
	require.False(t, ok)
	l.nextLoad = time.Time{}
	d, ok = l.get(ctx, "gpt-5.4")
	require.Same(t, l.detector, d)
	require.True(t, ok)
}

type fingerprintHistoryStub struct {
	ChannelMonitorV2CandyRepository
	rows []ChannelMonitorV2CandyResult
}

func (r fingerprintHistoryStub) CandyHistory(context.Context, []ChannelMonitorV2CandyScope, time.Time, int) ([]ChannelMonitorV2CandyResult, error) {
	return r.rows, nil
}

func TestChannelFingerprintHistoryScopedAndRedacted(t *testing.T) {
	group := int64(7)
	p := ChannelMonitorV2CandyProbe{GroupID: group, Model: "alias", ReferenceModel: "gpt-6.3-astra", Enabled: true}
	cfg := &ChannelMonitorV2Config{CandyProbes: []ChannelMonitorV2CandyProbe{p}}
	s := ChannelMonitorV2CandyService{now: time.Now, repo: fingerprintHistoryStub{rows: []ChannelMonitorV2CandyResult{
		{GroupID: group, ConfigKey: "legacy", Verdict: "correct"},
		{GroupID: group + 1, ConfigKey: p.key(), Verdict: "correct"},
		{GroupID: group, ConfigKey: p.key(), Verdict: "incorrect", FingerprintModel: "gpt-6.2-sol"},
		{GroupID: group, ConfigKey: p.key(), Verdict: "error", Reason: "library_unavailable"},
		{GroupID: group, ConfigKey: p.key(), Verdict: "inconclusive", Reason: "insufficient_sample"},
		{GroupID: group, ConfigKey: p.key(), Verdict: "incorrect", FingerprintModel: "gpt-6.2-astra"},
	}}}
	for _, admin := range []bool{false, true} {
		matrix := &ChannelMonitorV2Matrix{Items: []ChannelMonitorV2MatrixRow{{GroupID: &group}, {GroupID: &group, Model: "other"}}}
		require.NoError(t, s.attachHistory(context.Background(), matrix, cfg, admin))
		require.Nil(t, matrix.Items[1].Candy)
		h := matrix.Items[0].Candy
		require.Equal(t, p.ReferenceModel, h.ReferenceModel)
		require.Len(t, h.Results, 4)
		require.Equal(t, "incorrect", h.Results[0].Verdict)
		require.Equal(t, "gpt-6.2-sol", h.Results[0].FingerprintModel)
		require.Equal(t, admin, h.Results[1].Reason == "library_unavailable")
		require.Equal(t, "insufficient_sample", h.Results[2].Reason)
		require.Equal(t, "correct", h.Results[3].Verdict)
		require.Equal(t, "gpt-6.2-astra", h.Results[3].FingerprintModel)
	}
}

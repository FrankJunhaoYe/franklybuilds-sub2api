//go:build integration

package repository

import (
	"context"
	"database/sql"
	"io/fs"
	"net/url"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/stretchr/testify/require"
)

func TestChannelFingerprintUpgradeAndHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const name = "channel_fingerprint_upgrade_test"
	_, err := integrationDB.ExecContext(ctx, "CREATE DATABASE "+name)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DROP DATABASE "+name)
		require.NoError(t, err)
	})
	dsn, err := url.Parse(integrationDSN)
	require.NoError(t, err)
	dsn.Path = "/" + name
	db, err := sql.Open("postgres", dsn.String())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })

	// Upgrade an actual pre-fingerprint database with a configured probe and
	// an old answer. Fresh databases are covered by the integration harness.
	previous := fstest.MapFS{}
	files, err := fs.Glob(migrations.FS, "*.sql")
	require.NoError(t, err)
	for _, file := range files {
		if file < "340_" {
			data, err := migrations.FS.ReadFile(file)
			require.NoError(t, err)
			previous[file] = &fstest.MapFile{Data: data}
		}
	}
	require.NoError(t, applyMigrationsFS(ctx, db, previous))
	_, err = db.ExecContext(ctx, `
		INSERT INTO groups(id,name,platform) VALUES (98765,'fingerprint-test','openai');
		UPDATE channel_monitor_v2_config SET enabled=TRUE, candy_history_limit=24,
			candy_probes='[{"group_id":98765,"model":"gpt-5.4","enabled":true,"reasoning_effort":"high","interval_minutes":3}]'
			WHERE id=1;
		INSERT INTO channel_monitor_v2_candy_results(group_id,config_key,model,reasoning_effort,slot,verdict,answer_preview)
			VALUES (98765,'old','gpt-5.4','high',NOW(),'correct','29');
		INSERT INTO users(id,email,password_hash,balance) VALUES
			(901,'owner@example.test','-',50),(902,'member@example.test','-',0);
		INSERT INTO research_workspaces(id,owner_id,name) VALUES (903,901,'Lab'),(904,901,'Another lab');
		INSERT INTO research_members(workspace_id,user_id,name,legacy_managed) VALUES (903,902,'Member',FALSE);
		INSERT INTO research_grant_rules(id,workspace_id,user_id,amount,schedule,starts_on,cancelled)
			VALUES (905,903,902,30,'weekly',(NOW() AT TIME ZONE 'Asia/Shanghai')::date,TRUE);
		INSERT INTO research_grant_allocations(id,rule_id,period_start,amount,reclaimed,reclaim_pending)
			VALUES (906,905,(NOW() AT TIME ZONE 'Asia/Shanghai')::date,30,30,TRUE);
	`)
	require.NoError(t, err)
	require.NoError(t, ApplyMigrations(ctx, db))
	require.NoError(t, ApplyMigrations(ctx, db))

	store := workspace.NewStore(db)
	before, err := store.Overview(ctx, 901, 903)
	require.NoError(t, err)
	require.Len(t, before.Grants, 1)
	require.ErrorIs(t, store.DeleteAllocationRecord(ctx, 901, 904, 906), workspace.ErrNotFound)
	require.NoError(t, store.DeleteAllocationRecord(ctx, 901, 903, 906))
	after, err := store.Overview(ctx, 901, 903)
	require.NoError(t, err)
	require.Empty(t, after.Grants)
	require.Equal(t, before.Members, after.Members)
	require.Equal(t, before.OwnerBalance, after.OwnerBalance)

	repo := &channelMonitorV2Repository{db: db}
	cfg, err := repo.GetConfig(ctx)
	require.NoError(t, err)
	require.Equal(t, 24, cfg.CandyHistoryLimit)
	require.Len(t, cfg.CandyProbes, 1)
	probe := cfg.CandyProbes[0]
	require.Equal(t, 3, probe.IntervalMinutes)
	require.Equal(t, "high", probe.ReasoningEffort)
	require.Empty(t, probe.ReferenceModel)
	slot := time.Now().UTC().Truncate(time.Minute)
	scopes := []service.ChannelMonitorV2CandyScope{{GroupID: probe.GroupID, ConfigKey: "new"}}
	for i, verdict := range []string{"incorrect", "inconclusive"} {
		tick := slot.Add(time.Duration(i) * 3 * time.Minute)
		id, err := repo.ClaimCandyProbe(ctx, probe, "new", tick, cfg.Version)
		require.NoError(t, err)
		require.Positive(t, id)
		duplicate, err := repo.ClaimCandyProbe(ctx, probe, "new", tick, cfg.Version)
		require.NoError(t, err)
		require.Zero(t, duplicate)
		result := service.ChannelMonitorV2CandyResult{ID: id, Verdict: verdict, LatencyMs: 42}
		if i == 0 {
			result.FingerprintModel = "gpt-6.2-sol"
		} else {
			result.Reason = "insufficient_sample"
		}
		require.NoError(t, repo.FinishCandyProbe(ctx, result))
	}
	history, err := repo.CandyHistory(ctx, scopes, slot.Add(-time.Hour), 24)
	require.NoError(t, err)
	require.Len(t, history, 2)
	require.Equal(t, "gpt-6.2-sol", history[0].FingerprintModel)
	require.Equal(t, "inconclusive", history[1].Verdict)
	require.Equal(t, "insufficient_sample", history[1].Reason)
	var answers int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM channel_monitor_v2_candy_results WHERE config_key='new' AND answer_preview<>''").Scan(&answers))
	require.Zero(t, answers)
}

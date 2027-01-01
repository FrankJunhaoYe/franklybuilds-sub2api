//go:build integration

package repository

import (
	"context"
	"database/sql"
	"net/url"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestGroupRebateEndToEnd(t *testing.T) {
	// Settlement commits across independent connections, so isolate all fixtures.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const databaseName = "group_rebate_integration_test"
	_, err := integrationDB.ExecContext(ctx, "CREATE DATABASE "+databaseName)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.ExecContext(context.Background(), "DROP DATABASE "+databaseName)
		require.NoError(t, err)
	})
	dsn, err := url.Parse(integrationDSN)
	require.NoError(t, err)
	dsn.Path = "/" + databaseName
	db, err := sql.Open("postgres", dsn.String())
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	require.NoError(t, ApplyMigrations(ctx, db))
	s := service.NewGroupRebateService(db, nil, nil, nil, nil)
	repo := NewUsageBillingRepository(client, db)
	user := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@qq.com", Balance: 100})
	owner := mustCreateUser(t, client, &service.User{Email: uuid.NewString() + "@example.org", Balance: 20})
	group := mustCreateGroup(t, client, &service.Group{Name: "rebate-" + uuid.NewString()})
	key := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + uuid.NewString(), Name: "rebate", GroupID: &group.ID})
	input := service.GroupRebateInput{GroupID: group.ID, Percent: 12.5, EndsAt: time.Now().Add(time.Hour).Truncate(time.Microsecond)}
	id, err := s.Create(ctx, input)
	require.NoError(t, err)
	_, err = s.Create(ctx, input)
	require.Error(t, err)
	require.Error(t, s.Cancel(ctx, id))
	next := input
	next.StartsAt = &input.EndsAt
	next.EndsAt = input.EndsAt.Add(time.Hour)
	later, err := s.Create(ctx, next)
	require.NoError(t, err)
	require.NoError(t, s.Cancel(ctx, later))

	cmd := func(amount float64) *service.UsageBillingCommand {
		return &service.UsageBillingCommand{RequestID: uuid.NewString(), UserID: user.ID, APIKeyID: key.ID, GroupID: group.ID, BalanceCost: amount}
	}
	one := cmd(2)
	_, err = repo.Apply(ctx, one)
	require.NoError(t, err)
	other := cmd(1)
	other.GroupID = 0
	batch := []*service.UsageBillingCommand{one, cmd(4), other, cmd(0)}
	for range 2 {
		_, err = repo.ApplyBatch(ctx, batch)
		require.NoError(t, err)
	}
	hold := &service.BatchImageBalanceHoldCommand{RequestID: uuid.NewString(), UserID: user.ID, APIKeyID: key.ID, GroupID: group.ID, BatchID: uuid.NewString(), HoldAmount: 5}
	_, err = repo.ReserveBatchImageBalance(ctx, hold)
	require.NoError(t, err)
	hold.RequestID = uuid.NewString()
	hold.RequestFingerprint = ""
	hold.ActualAmount = 2
	for range 2 {
		_, err = repo.CaptureBatchImageBalance(ctx, hold)
		require.NoError(t, err)
	}
	// Exercise actual project-first settlement: four from the owner and two from the member.
	store := workspace.NewStore(db)
	w, err := store.Create(ctx, workspace.CreateInput{OwnerEmail: owner.Email, Name: "Rebates"})
	require.NoError(t, err)
	invite, token, err := store.CreateProjectInvitation(ctx, owner.ID, w.ID, user.Email)
	require.NoError(t, err)
	_, err = store.AcceptProjectInvitation(ctx, user.ID, invite.ID, token)
	require.NoError(t, err)
	_, err = store.SaveMember(ctx, owner.ID, w.ID, user.ID, workspace.MemberInput{Name: "Member", BaseLimit: 4})
	require.NoError(t, err)
	projectKey := mustCreateApiKey(t, client, &service.APIKey{UserID: user.ID, Key: "sk-" + uuid.NewString(), Name: "split", GroupID: &group.ID})
	_, err = db.Exec("UPDATE api_keys SET project_workspace_id=$1,project_billing_mode=$2 WHERE id=$3", w.ID, workspace.BillingProjectFirst, projectKey.ID)
	require.NoError(t, err)
	pk := workspace.ProjectKey{WorkspaceID: w.ID, UserID: user.ID, KeyID: projectKey.ID, GroupID: group.ID, Mode: workspace.BillingProjectFirst}
	split := cmd(6)
	split.ProjectBilling = true
	split.APIKeyID = projectKey.ID
	split.WorkspaceReservationID = split.RequestID
	split.Model = "model"
	require.NoError(t, store.ReserveProject(ctx, pk, split.RequestID, 6, time.Minute))
	// Rollback must undo both debits and accruals and leave the reservation intact.
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, (&usageBillingRepository{db: db}).applyUsageBillingEffects(ctx, tx, split, &service.UsageBillingApplyResult{}))
	require.NoError(t, tx.Rollback())
	applied, err := repo.Apply(ctx, split)
	require.NoError(t, err)
	require.Equal(t, 4.0, applied.ProjectPayment.ProjectPaid)
	require.Equal(t, 2.0, applied.ProjectPayment.PersonalPaid)
	_, err = repo.Apply(ctx, split)
	require.NoError(t, err)
	find := func() service.GroupRebateCampaign {
		items, e := s.List(ctx)
		require.NoError(t, e)
		for _, v := range items {
			if v.ID == id {
				return v
			}
		}
		t.Fatal("campaign not found")
		return service.GroupRebateCampaign{}
	}
	require.NoError(t, s.SettleDue(ctx))
	active := find()
	require.Equal(t, "active", active.Status)
	require.Equal(t, 14.0, active.Charged)
	require.Equal(t, 1.75, active.Expected)
	require.Zero(t, active.Paid)
	_, err = db.Exec("UPDATE group_rebate_campaigns SET starts_at=now()-interval '1 hour',ends_at=now()-interval '1 second' WHERE id=$1", id)
	require.NoError(t, err)
	_, err = repo.Apply(ctx, cmd(1))
	require.NoError(t, err)
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Go(func() { errs <- s.SettleDue(ctx) })
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	require.NoError(t, s.SettleDue(ctx))
	done := find()
	require.Equal(t, "settled", done.Status)
	require.Equal(t, 1.75, done.Paid)
	require.EqualValues(t, 2, done.Wallets)
	for uid, want := range map[int64]float64{user.ID: 89.25, owner.ID: 16.5} {
		var balance float64
		var entries int
		require.NoError(t, db.QueryRow("SELECT balance,(SELECT COUNT(*) FROM redeem_codes WHERE used_by=$1 AND type='group_rebate' AND status='used') FROM users WHERE id=$1", uid).Scan(&balance, &entries))
		require.Equal(t, want, balance)
		require.Equal(t, 1, entries)
	}
}

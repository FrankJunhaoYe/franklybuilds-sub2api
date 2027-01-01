//go:build integration

package repository

import (
	"context"
	"database/sql"
	"net/url"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/stretchr/testify/require"
)

func TestIndependentProjectMemberPaymentsAndPrivacy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const databaseName = "project_independent_members_test"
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
	store := workspace.NewStore(db)
	owner := mustCreateUser(t, client, &service.User{Email: "project-owner@example.com", Balance: 10})
	member := mustCreateUser(t, client, &service.User{Email: "project-member@qq.com", Balance: 10})
	stranger := mustCreateUser(t, client, &service.User{Email: "project-stranger@qq.com", Balance: 10})
	group := mustCreateGroup(t, client, &service.Group{Name: "project-models", Platform: service.PlatformOpenAI})
	w, err := store.Create(ctx, workspace.CreateInput{OwnerEmail: owner.Email, Name: "Project"})
	require.NoError(t, err)
	// Model an upgraded project. Its former budget must not cap new grants,
	// reservations or spending, even after cumulative spend exceeds it.
	_, err = db.ExecContext(ctx, "UPDATE research_workspaces SET monthly_budget=2, project_budget=1 WHERE id=$1", w.ID)
	require.NoError(t, err)
	invite, token, err := store.CreateProjectInvitation(ctx, owner.ID, w.ID, member.Email)
	require.NoError(t, err)
	_, err = store.AcceptProjectInvitation(ctx, stranger.ID, invite.ID, token)
	require.Error(t, err)
	_, err = store.AcceptProjectInvitation(ctx, member.ID, invite.ID, token)
	require.NoError(t, err)
	_, err = store.AcceptProjectInvitation(ctx, member.ID, invite.ID, token)
	require.NoError(t, err)
	userRepo := NewUserRepository(client, db)
	managed, err := userRepo.(interface {
		HasWorkspaceMembership(context.Context, int64) (bool, error)
	}).HasWorkspaceMembership(ctx, member.ID)
	require.NoError(t, err)
	require.False(t, managed, "ordinary membership must not deny normal site functions")
	_, err = store.SaveMember(ctx, owner.ID, w.ID, member.ID, workspace.MemberInput{Name: "Member", BaseLimit: 3})
	require.NoError(t, err)
	rate := 0.5
	require.NoError(t, store.SetProjectRates(ctx, w.ID, []workspace.ProjectRate{{GroupID: group.ID, RateMultiplier: &rate}}))
	keyRepo := NewAPIKeyRepository(client, db)
	keys := service.ProvideAPIKeyService(keyRepo, userRepo, NewGroupRepository(client, db), nil, nil, NewAPIKeyCache(integrationRedis), &config.Config{}, nil, nil, store)
	key, err := keys.Create(ctx, member.ID, service.CreateAPIKeyRequest{Name: "project", GroupID: &group.ID, BillingMode: workspace.BillingProjectFirst, WorkspaceID: &w.ID})
	require.NoError(t, err)
	personalKey, err := keys.Create(ctx, member.ID, service.CreateAPIKeyRequest{Name: "personal", GroupID: &group.ID})
	require.NoError(t, err)
	pk := workspace.ProjectKey{WorkspaceID: w.ID, UserID: member.ID, KeyID: key.ID, GroupID: group.ID, Mode: workspace.BillingProjectFirst}
	price, err := store.ProjectPricing(ctx, pk)
	require.NoError(t, err)
	require.Equal(t, rate, price.Multiplier)
	exec := func(query string, args ...any) {
		_, err := db.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	exec("UPDATE users SET balance=1 WHERE id=$1", owner.ID)
	require.ErrorIs(t, store.ReserveProject(ctx, pk, "insufficient-owner", 5, time.Minute), workspace.ErrWallet)
	exec("UPDATE users SET balance=10 WHERE id=$1", owner.ID)
	available, err := store.ProjectPaymentAvailable(ctx, pk)
	require.NoError(t, err)
	require.Equal(t, 13.0, available, "project-first key may use the member allowance plus personal funds")
	projectOnlyFunds, err := store.ProjectAvailable(ctx, pk)
	require.NoError(t, err)
	require.Equal(t, 3.0, projectOnlyFunds, "project display still excludes personal funds")
	require.NoError(t, store.ReserveProject(ctx, pk, "split", 5, time.Minute))
	available, err = store.ProjectPaymentAvailable(ctx, pk)
	require.NoError(t, err)
	require.Equal(t, 8.0, available, "the in-flight split already holds 3 project and 2 personal")
	personalFunds, err := store.OrdinaryPaymentAvailable(ctx, member.ID)
	require.NoError(t, err)
	require.Equal(t, 8.0, personalFunds, "an ordinary key must also respect personal holds")
	settle := func(t *testing.T, id string, amount float64) workspace.ProjectPayment {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, _, payment, err := workspace.SettleProject(ctx, tx, workspace.Settlement{UserID: member.ID, APIKeyID: key.ID, Model: "model", RequestID: id, ReservationID: id, Amount: amount, InputTokens: 100, OutputTokens: 200})
		require.NoError(t, err)
		require.NoError(t, tx.Commit())
		return payment
	}
	paid := settle(t, "split", 5)
	require.Equal(t, 3.0, paid.ProjectPaid)
	require.Equal(t, 2.0, paid.PersonalPaid)
	require.Zero(t, paid.Unfunded)
	var projectQuoted float64
	var input sql.NullInt64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT quoted,input_tokens FROM research_charges WHERE request_id='split'").Scan(&projectQuoted, &input))
	require.Equal(t, 3.0, projectQuoted)
	require.False(t, input.Valid, "mixed request must not reveal full usage to project owner")
	exec("UPDATE users SET balance=0 WHERE id=$1", owner.ID)
	require.NoError(t, store.ReserveProject(ctx, pk, "own-after-exhaustion", 2, time.Minute))
	paid = settle(t, "own-after-exhaustion", 2)
	require.Zero(t, paid.ProjectPaid)
	require.Equal(t, 2.0, paid.PersonalPaid)
	var ownerRows int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM research_charges WHERE request_id='own-after-exhaustion'").Scan(&ownerRows))
	require.Zero(t, ownerRows)
	pk.Mode = workspace.BillingProjectOnly
	onlyKey, err := keys.Create(ctx, member.ID, service.CreateAPIKeyRequest{Name: "project only", GroupID: &group.ID, BillingMode: workspace.BillingProjectOnly, WorkspaceID: &w.ID})
	require.NoError(t, err)
	pk.KeyID = onlyKey.ID
	available, err = store.ProjectPaymentAvailable(ctx, pk)
	require.NoError(t, err)
	require.Zero(t, available, "project-only key cannot draw from the member wallet")
	require.Error(t, store.ReserveProject(ctx, pk, "project-only-exhausted", 1, time.Minute))
	pk.Mode = workspace.BillingProjectFirst
	pk.KeyID = key.ID
	require.NoError(t, store.ReserveProject(ctx, pk, "tail", 1, time.Minute))
	paid = settle(t, "tail", 20)
	require.Positive(t, paid.Unfunded)
	var balance float64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", member.ID).Scan(&balance))
	require.GreaterOrEqual(t, balance, 0.0)
	exec("UPDATE users SET balance=10 WHERE id IN ($1,$2)", owner.ID, member.ID)
	_, err = store.SaveMember(ctx, owner.ID, w.ID, member.ID, workspace.MemberInput{Name: "Member", BaseLimit: 8})
	require.NoError(t, err)
	t.Run("member limits and reservations above the former workspace budget", func(t *testing.T) {
		for _, schedule := range []string{"once", "weekly", "monthly"} {
			require.NoError(t, store.Grant(ctx, owner.ID, w.ID, workspace.GrantInput{
				UserID: member.ID, Amount: 2, Schedule: schedule,
			}))
		}
		home, err := store.MyProject(ctx, member.ID)
		require.NoError(t, err)
		require.NotNil(t, home.Workspace)
		require.Equal(t, 11.0, home.Workspace.Entitlement) // 8 base - 3 used + 6 issued
		require.Equal(t, 10.0, home.Workspace.Available)   // owner wallet
		projectOnly := pk
		projectOnly.KeyID, projectOnly.Mode = onlyKey.ID, workspace.BillingProjectOnly
		require.ErrorIs(t, store.ReserveProject(ctx, projectOnly, "needs-wallet", 11, time.Minute), workspace.ErrWallet)
		for _, limits := range []workspace.MemberInput{
			{Name: "Member", BaseLimit: 8, WeeklyLimit: 7},
			{Name: "Member", BaseLimit: 8, MonthlyLimit: 7},
		} {
			_, err := store.SaveMember(ctx, owner.ID, w.ID, member.ID, limits)
			require.NoError(t, err)
			require.NoError(t, store.ReserveProject(ctx, projectOnly, "held", 4, time.Minute))
			require.ErrorIs(t, store.ReserveProject(ctx, projectOnly, "over-limit", 0.01, time.Minute), workspace.ErrBalance)
			_, err = store.SaveMember(ctx, owner.ID, w.ID, member.ID, workspace.MemberInput{Name: "Member", BaseLimit: 6})
			require.ErrorIs(t, err, workspace.ErrBaseCommitted)
			require.NoError(t, store.ReleaseProject(ctx, member.ID, "held"))
		}
		// Pay from grants after all base credits are spent.
		_, err = store.SaveMember(ctx, owner.ID, w.ID, member.ID, workspace.MemberInput{Name: "Member", BaseLimit: 3})
		require.NoError(t, err)
		require.NoError(t, store.ReserveProject(ctx, pk, "grant-only", 3, time.Minute))
		before, err := store.Overview(ctx, owner.ID, w.ID)
		require.NoError(t, err)
		var once int64
		for _, grant := range before.Grants {
			if grant.Schedule == "once" {
				once = grant.ID
			}
		}
		require.Positive(t, once)
		require.ErrorIs(t, store.DeleteAllocationRecord(ctx, owner.ID, w.ID, once), workspace.ErrGrantUnsettled)
		payment := settle(t, "grant-only", 3)
		require.Equal(t, 3.0, payment.ProjectPaid)
		require.Zero(t, payment.PersonalPaid)
		overview, err := store.Overview(ctx, owner.ID, w.ID)
		require.NoError(t, err)
		require.Equal(t, 6.0, overview.Used)
		require.Equal(t, 7.0, overview.OwnerBalance)
		require.Len(t, overview.Members, 1)
		require.Equal(t, 3.0, overview.Members[0].Available)
		require.NoError(t, store.DeleteAllocationRecord(ctx, owner.ID, w.ID, once))
		after, err := store.Overview(ctx, owner.ID, w.ID)
		require.NoError(t, err)
		require.Len(t, after.Grants, len(overview.Grants)-1)
		require.Equal(t, overview.Members, after.Members, "refresh must not reissue the deleted grant")
		require.Equal(t, overview.OwnerBalance, after.OwnerBalance)
		require.Equal(t, overview.Used, after.Used)
		var spent float64
		require.NoError(t, db.QueryRowContext(ctx, "SELECT spent FROM research_grant_allocations WHERE id=$1 AND history_deleted_at IS NOT NULL", once).Scan(&spent))
		require.Equal(t, 2.0, spent, "retain the settlement ledger")
	})
	require.NoError(t, store.ReserveProject(ctx, pk, "leave-inflight", 2, time.Minute))
	require.NoError(t, store.LeaveProject(ctx, member.ID))
	paid = settle(t, "leave-inflight", 3)
	require.Equal(t, 2.0, paid.ProjectPaid, "accepted request remains funded after removal")
	require.Zero(t, paid.PersonalPaid, "removal must not shift the original project portion to the member")
	require.Equal(t, 1.0, paid.Unfunded)
	user, err := userRepo.GetByID(ctx, member.ID)
	require.NoError(t, err)
	require.Equal(t, service.StatusActive, user.Status)
	stillPersonal, err := keyRepo.GetByID(ctx, personalKey.ID)
	require.NoError(t, err)
	require.Equal(t, service.StatusActive, stillPersonal.Status)
	_, err = store.ProjectPricing(ctx, pk)
	require.Error(t, err, "removed member cannot start a project request")
}

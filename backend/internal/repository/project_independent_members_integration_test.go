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
	w, err := store.Create(ctx, workspace.CreateInput{OwnerEmail: owner.Email, Name: "Project", MonthlyBudget: 100})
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
	require.NoError(t, store.ReserveProject(ctx, pk, "split", 5, time.Minute))
	settle := func(id string, amount float64) workspace.ProjectPayment {
		tx, err := db.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		_, _, payment, err := workspace.SettleProject(ctx, tx, workspace.Settlement{UserID: member.ID, APIKeyID: key.ID, Model: "model", RequestID: id, ReservationID: id, Amount: amount, InputTokens: 100, OutputTokens: 200})
		require.NoError(t, err)
		require.NoError(t, tx.Commit())
		return payment
	}
	paid := settle("split", 5)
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
	paid = settle("own-after-exhaustion", 2)
	require.Zero(t, paid.ProjectPaid)
	require.Equal(t, 2.0, paid.PersonalPaid)
	var ownerRows int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM research_charges WHERE request_id='own-after-exhaustion'").Scan(&ownerRows))
	require.Zero(t, ownerRows)
	pk.Mode = workspace.BillingProjectOnly
	onlyKey, err := keys.Create(ctx, member.ID, service.CreateAPIKeyRequest{Name: "project only", GroupID: &group.ID, BillingMode: workspace.BillingProjectOnly, WorkspaceID: &w.ID})
	require.NoError(t, err)
	pk.KeyID = onlyKey.ID
	require.Error(t, store.ReserveProject(ctx, pk, "project-only-exhausted", 1, time.Minute))
	pk.Mode = workspace.BillingProjectFirst
	pk.KeyID = key.ID
	require.NoError(t, store.ReserveProject(ctx, pk, "tail", 1, time.Minute))
	paid = settle("tail", 20)
	require.Positive(t, paid.Unfunded)
	var balance float64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT balance FROM users WHERE id=$1", member.ID).Scan(&balance))
	require.GreaterOrEqual(t, balance, 0.0)
	exec("UPDATE users SET balance=10 WHERE id IN ($1,$2)", owner.ID, member.ID)
	_, err = store.SaveMember(ctx, owner.ID, w.ID, member.ID, workspace.MemberInput{Name: "Member", BaseLimit: 8})
	require.NoError(t, err)
	require.NoError(t, store.ReserveProject(ctx, pk, "leave-inflight", 2, time.Minute))
	require.NoError(t, store.LeaveProject(ctx, member.ID))
	paid = settle("leave-inflight", 3)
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

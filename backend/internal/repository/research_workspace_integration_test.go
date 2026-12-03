//go:build integration

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestResearchWorkspaceMemberLifecycleAndBilling(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Workspace rows reference users and prevent unrelated suites from clearing the shared database.
	const databaseName = "research_workspace_test"
	_, err := integrationDB.ExecContext(ctx, "CREATE DATABASE "+databaseName)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanupCancel()
		_, err := integrationDB.ExecContext(cleanupCtx, "DROP DATABASE "+databaseName)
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

	suffix := uuid.NewString()
	owner := mustCreateUser(t, client, &service.User{
		Email: "research-owner-" + suffix + "@example.com", Balance: 20,
	})
	other := mustCreateUser(t, client, &service.User{
		Email: "research-other-" + suffix + "@example.com",
	})
	group := mustCreateGroup(t, client, &service.Group{
		Name: "research-" + suffix, Platform: service.PlatformOpenAI,
	})
	restrictedGroup := mustCreateGroup(t, client, &service.Group{
		Name: "research-restricted-" + suffix, Platform: service.PlatformGemini, IsExclusive: true,
	})
	store := workspace.NewStore(db)
	space, err := store.Create(ctx, workspace.CreateInput{
		OwnerEmail: owner.Email, Name: "Research", MonthlyBudget: 10, ProjectBudget: 2,
	})
	require.NoError(t, err)
	memberID, err := store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{
		Name: "Member", BaseLimit: 4, WeeklyLimit: 4, MonthlyLimit: 4,
	})
	require.NoError(t, err)

	memberUser, err := client.User.Get(ctx, memberID)
	require.NoError(t, err)
	require.Equal(t, fmt.Sprintf("rw-%d@research-workspace.invalid", memberID), memberUser.Email)
	require.True(t, workspace.IsMemberEmail(memberUser.Email))

	_, err = store.InviteMember(ctx, other.ID, space.ID, memberID)
	require.ErrorIs(t, err, workspace.ErrNotFound)
	invite, err := store.InviteMember(ctx, owner.ID, space.ID, memberID)
	require.NoError(t, err)
	const password = "test member password"
	session, err := store.ActivateMember(ctx, invite.InviteToken, password)
	require.NoError(t, err)
	require.Equal(t, invite.LoginCode, session.LoginCode)
	_, err = store.ActivateMember(ctx, invite.InviteToken, password)
	require.ErrorIs(t, err, workspace.ErrMemberInvite)
	login, err := store.LoginMember(ctx, invite.LoginCode, password)
	require.NoError(t, err)

	keyOptions, err := store.ListMemberWebKeys(ctx, login.AccessToken)
	require.NoError(t, err)
	require.Contains(t, keyOptions.Groups, workspace.Group{ID: group.ID, Name: group.Name, Platform: group.Platform})
	require.NotContains(t, keyOptions.Groups, workspace.Group{ID: restrictedGroup.ID, Name: restrictedGroup.Name, Platform: restrictedGroup.Platform})
	require.Empty(t, keyOptions.Keys)
	_, err = store.IssueMemberWebKey(ctx, login.AccessToken, restrictedGroup.ID, "restricted")
	require.ErrorIs(t, err, workspace.ErrGroup)
	_, err = store.IssueMemberWebKey(ctx, "", group.ID, "unauthenticated")
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	key, err := store.IssueMemberWebKey(ctx, login.AccessToken, group.ID, "research test")
	require.NoError(t, err)
	require.NotEmpty(t, key.Key)
	keyOptions, err = store.ListMemberWebKeys(ctx, login.AccessToken)
	require.NoError(t, err)
	require.Len(t, keyOptions.Keys, 1)
	require.Equal(t, key.ID, keyOptions.Keys[0].ID)
	require.Empty(t, keyOptions.Keys[0].Key)

	_, err = store.IssueKey(ctx, owner.ID, space.ID, memberID, restrictedGroup.ID, "restricted")
	require.ErrorIs(t, err, workspace.ErrNotFound)
	_, err = db.ExecContext(ctx, "INSERT INTO user_allowed_groups (user_id, group_id) VALUES ($1, $2)", owner.ID, restrictedGroup.ID)
	require.NoError(t, err)
	restrictedKey, err := store.IssueKey(ctx, owner.ID, space.ID, memberID, restrictedGroup.ID, "restricted")
	require.NoError(t, err)
	_, err = store.Allowance(ctx, memberID, restrictedKey.ID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "DELETE FROM user_allowed_groups WHERE user_id = $1 AND group_id = $2", owner.ID, restrictedGroup.ID)
	require.NoError(t, err)
	_, err = store.Allowance(ctx, memberID, restrictedKey.ID)
	require.ErrorIs(t, err, workspace.ErrGroup)

	reservationID := "research-reservation-" + suffix
	allowed, _, err := store.ReserveInflightBalance(ctx, memberID, reservationID, 3, 0, time.Minute)
	require.NoError(t, err)
	require.True(t, allowed)
	_, _, err = store.ReserveInflightBalance(ctx, memberID, "other-"+suffix, 2, 0, time.Minute)
	require.ErrorIs(t, err, workspace.ErrBalance)

	billing := NewUsageBillingRepository(client, db)
	charge := &service.UsageBillingCommand{
		RequestID: "research-usage-" + suffix, APIKeyID: key.ID, UserID: memberID,
		Model: "gpt-test", BalanceCost: 3, WorkspaceMember: true, WorkspaceReservationID: reservationID,
		InputTokens: 20, OutputTokens: 10, CacheCreationTokens: 4, CacheReadTokens: 6,
	}
	result, err := billing.Apply(ctx, charge)
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.Equal(t, owner.ID, result.WorkspaceBalanceOwnerID)
	require.False(t, result.BalanceOverdrafted)
	duplicate, err := billing.Apply(ctx, charge)
	require.NoError(t, err)
	require.False(t, duplicate.Applied)
	require.NoError(t, store.ReleaseInflightBalance(ctx, memberID, reservationID))

	var balance float64
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT balance FROM users WHERE id = $1", owner.ID).Scan(&balance))
	require.Equal(t, 17.0, balance)
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT balance FROM users WHERE id = $1", memberID).Scan(&balance))
	require.Zero(t, balance)
	ownerOverview, err := store.Overview(ctx, owner.ID, space.ID)
	require.NoError(t, err)
	require.Equal(t, 17.0, ownerOverview.OwnerBalance)
	overview, err := store.MemberWebOverview(ctx, login.AccessToken)
	require.NoError(t, err)
	require.Equal(t, 1.0, overview.Member.Available)
	require.EqualValues(t, 40, overview.Member.MonthTokens)
	usage, err := store.MemberWebUsage(ctx, login.AccessToken, 0, "gpt-test")
	require.NoError(t, err)
	require.Len(t, usage, 1)
	require.NotNil(t, usage[0].TotalTokens)
	require.EqualValues(t, 40, *usage[0].TotalTokens)

	// An owner can manage multiple workspaces, all spending the same wallet.
	secondSpace, err := store.Create(ctx, workspace.CreateInput{
		OwnerEmail: owner.Email, Name: "Another workspace", MonthlyBudget: 10,
		GroupIDs: []int64{group.ID},
	})
	require.NoError(t, err)
	secondMember, err := store.SaveMember(ctx, owner.ID, secondSpace.ID, 0, workspace.MemberInput{
		Name: "Second member", BaseLimit: 4,
	})
	require.NoError(t, err)
	secondKey, err := store.IssueKey(ctx, owner.ID, secondSpace.ID, secondMember, group.ID, "second key")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "INSERT INTO user_allowed_groups (user_id, group_id) VALUES ($1, $2)", owner.ID, restrictedGroup.ID)
	require.NoError(t, err)
	_, err = store.IssueKey(ctx, owner.ID, secondSpace.ID, secondMember, restrictedGroup.ID, "restricted")
	require.ErrorIs(t, err, workspace.ErrNotFound)

	_, err = db.ExecContext(ctx, "UPDATE users SET balance = 3 WHERE id = $1", owner.ID)
	require.NoError(t, err)
	otherReservation := "other-workspace-" + suffix
	allowed, _, err = store.ReserveInflightBalance(ctx, memberID, otherReservation, 1, 0, time.Minute)
	require.NoError(t, err)
	require.True(t, allowed)
	_, _, err = store.ReserveInflightBalance(ctx, secondMember, "wallet-limit-"+suffix, 3, 0, time.Minute)
	require.ErrorIs(t, err, workspace.ErrWallet)
	allowed, _, err = store.ReserveInflightBalance(ctx, secondMember, reservationID, 2, 0, time.Minute)
	require.NoError(t, err)
	require.True(t, allowed)
	charge = &service.UsageBillingCommand{
		RequestID: "research-usage-2-" + suffix, APIKeyID: secondKey.ID, UserID: secondMember,
		Model: "gpt-test", BalanceCost: 3, WorkspaceMember: true, WorkspaceReservationID: reservationID,
	}
	result, err = billing.Apply(ctx, charge)
	require.NoError(t, err)
	require.True(t, result.BalanceOverdrafted)
	require.NoError(t, db.QueryRowContext(ctx, "SELECT balance FROM users WHERE id = $1", owner.ID).Scan(&balance))
	require.Equal(t, 1.0, balance)
	require.NoError(t, store.ReleaseInflightBalance(ctx, memberID, otherReservation))

	_, err = db.ExecContext(ctx, "UPDATE users SET balance = 0 WHERE id = $1", owner.ID)
	require.NoError(t, err)
	allowance, err := store.Allowance(ctx, secondMember, secondKey.ID)
	require.NoError(t, err)
	require.ErrorIs(t, allowance.Check(), workspace.ErrWallet)
	_, err = db.ExecContext(ctx, "UPDATE users SET balance = balance + 5 WHERE id = $1", owner.ID)
	require.NoError(t, err)
	allowance, err = store.Allowance(ctx, secondMember, secondKey.ID)
	require.NoError(t, err)
	require.NoError(t, allowance.Check())

	list, err := store.ListAll(ctx)
	require.NoError(t, err)
	require.Len(t, list, 2)
	require.Equal(t, owner.Email, list[0].OwnerEmail)
	ownerID, err := store.OwnerID(ctx, secondSpace.ID)
	require.NoError(t, err)
	require.Equal(t, owner.ID, ownerID)
	_, err = store.Overview(ctx, other.ID, secondSpace.ID)
	require.ErrorIs(t, err, workspace.ErrNotFound)

	const adminPath = "/admin/research-workspaces"
	router := gin.New()
	// Inject the authenticated identity as the outer admin middleware would.
	admin := router.Group(adminPath, func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: other.ID})
		c.Set(string(middleware.ContextKeyUserRole), c.GetHeader("Test-Role"))
		c.Set("auth_method", c.GetHeader("Test-Auth"))
	})
	handler.NewWorkspaceHandler(store, nil).RegisterAdmin(admin)
	request := func(method, path, role, authMethod string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, method, path, nil)
		req.Header.Set("Test-Role", role)
		req.Header.Set("Test-Auth", authMethod)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	secondPath := fmt.Sprintf("%s/%d", adminPath, secondSpace.ID)
	require.Equal(t, http.StatusForbidden, request(http.MethodGet, adminPath, service.RoleUser, service.AuditAuthMethodJWT).Code)
	require.Equal(t, http.StatusForbidden, request(http.MethodDelete, secondPath, service.RoleUser, service.AuditAuthMethodJWT).Code)
	require.Equal(t, http.StatusForbidden, request(http.MethodDelete, secondPath, service.RoleAdmin, service.AuditAuthMethodAdminAPIKey).Code)
	rec := request(http.MethodGet, adminPath, service.RoleAdmin, service.AuditAuthMethodJWT)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), secondSpace.Name)
	rec = request(http.MethodGet, secondPath, service.RoleAdmin, service.AuditAuthMethodJWT)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), `"owner_balance":5`)
	rec = request(http.MethodGet, secondPath+"/usage", service.RoleAdmin, service.AuditAuthMethodJWT)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Contains(t, rec.Body.String(), charge.RequestID)

	invite, err = store.InviteMember(ctx, owner.ID, secondSpace.ID, secondMember)
	require.NoError(t, err)
	secondSession, err := store.ActivateMember(ctx, invite.InviteToken, password)
	require.NoError(t, err)
	pendingInvite, err := store.InviteMember(ctx, owner.ID, secondSpace.ID, secondMember)
	require.NoError(t, err)
	pendingSession, err := store.LoginMember(ctx, secondSession.LoginCode, password)
	require.NoError(t, err)
	allowed, _, err = store.ReserveInflightBalance(ctx, secondMember, reservationID, 1, 0, time.Minute)
	require.NoError(t, err)
	require.True(t, allowed)
	rec = request(http.MethodDelete, secondPath, service.RoleAdmin, service.AuditAuthMethodJWT)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, http.StatusNotFound, request(http.MethodGet, secondPath, service.RoleAdmin, service.AuditAuthMethodJWT).Code)
	require.ErrorIs(t, store.Delete(ctx, secondSpace.ID), workspace.ErrNotFound)
	list, err = store.ListAll(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, space.ID, list[0].ID)
	ownerList, err := store.List(ctx, owner.ID)
	require.NoError(t, err)
	require.Equal(t, []workspace.Workspace{space}, ownerList)
	_, err = store.OwnerID(ctx, secondSpace.ID)
	require.ErrorIs(t, err, workspace.ErrNotFound)
	_, err = store.Overview(ctx, owner.ID, secondSpace.ID)
	require.ErrorIs(t, err, workspace.ErrNotFound)
	_, err = store.Usage(ctx, owner.ID, secondSpace.ID, 0, 0, "")
	require.ErrorIs(t, err, workspace.ErrNotFound)
	require.ErrorIs(t, store.SetActive(ctx, owner.ID, secondSpace.ID, secondMember, true), workspace.ErrNotFound)
	_, err = store.ActivateMember(ctx, pendingInvite.InviteToken, password)
	require.ErrorIs(t, err, workspace.ErrMemberInvite)
	_, err = store.MemberWebOverview(ctx, pendingSession.AccessToken)
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	_, err = store.LoginMember(ctx, secondSession.LoginCode, password)
	require.ErrorIs(t, err, workspace.ErrMemberLogin)
	_, err = store.Allowance(ctx, secondMember, secondKey.ID)
	require.ErrorIs(t, err, workspace.ErrInactive)
	_, _, err = store.ReserveInflightBalance(ctx, secondMember, "after-delete-"+suffix, 1, 0, time.Minute)
	require.ErrorIs(t, err, workspace.ErrInactive)
	charge.RequestID = "research-accepted-before-delete-" + suffix
	charge.BalanceCost = 1
	result, err = billing.Apply(ctx, charge)
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.False(t, result.BalanceOverdrafted)
	var recordedCharges int
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT count(*) FROM research_charges WHERE workspace_id = $1", secondSpace.ID).Scan(&recordedCharges))
	require.Equal(t, 2, recordedCharges)

	require.NoError(t, store.SetActive(ctx, owner.ID, space.ID, memberID, false))
	_, err = store.MemberWebOverview(ctx, session.AccessToken)
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	_, err = store.MemberWebUsage(ctx, login.AccessToken, 0, "")
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	_, err = store.Allowance(ctx, memberID, key.ID)
	require.ErrorIs(t, err, workspace.ErrInactive)

	require.NoError(t, store.SetActive(ctx, owner.ID, space.ID, memberID, true))
	login, err = store.LoginMember(ctx, session.LoginCode, password)
	require.NoError(t, err)
	require.NoError(t, store.Grant(ctx, owner.ID, space.ID, workspace.GrantInput{
		UserID: memberID, Amount: 1, Schedule: "monthly",
	}))
	require.ErrorIs(t, store.DeleteMember(ctx, other.ID, space.ID, memberID), workspace.ErrNotFound)
	require.NoError(t, store.DeleteMember(ctx, owner.ID, space.ID, memberID))
	require.ErrorIs(t, store.SetActive(ctx, owner.ID, space.ID, memberID, true), workspace.ErrNotFound)
	_, err = store.IssueMemberWebKey(ctx, login.AccessToken, group.ID, "after deletion")
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	var keyStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM api_keys WHERE id = $1", key.ID).Scan(&keyStatus))
	require.Equal(t, "disabled", keyStatus)
	ownerOverview, err = store.Overview(ctx, owner.ID, space.ID)
	require.NoError(t, err)
	require.Empty(t, ownerOverview.Members)
	require.Equal(t, 5.0, ownerOverview.BaseUnallocated)
	require.Equal(t, 2.0, ownerOverview.ProjectUnallocated)
	history, err := store.Usage(ctx, owner.ID, space.ID, memberID, 0, "")
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, 3.0, history[0].Amount)
	_, err = store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{Name: "Member", BaseLimit: 5})
	require.NoError(t, err)
}

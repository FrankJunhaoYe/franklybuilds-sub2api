//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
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
	keyRepo := NewAPIKeyRepository(client, db)
	userRepo := NewUserRepository(client, db)
	cfg := &config.Config{APIKeyCreate: config.APIKeyCreateConfig{MaxActivePerUser: 2}}
	billingCache := service.ProvideBillingCacheService(NewBillingCache(integrationRedis), userRepo, nil, keyRepo, nil, nil, cfg, nil, store)
	t.Cleanup(billingCache.Stop)
	keyService := service.ProvideAPIKeyService(keyRepo, userRepo, NewGroupRepository(client, db), nil, nil, NewAPIKeyCache(integrationRedis), cfg, billingCache, nil, store)
	space, err := store.Create(ctx, workspace.CreateInput{
		OwnerEmail: owner.Email, Name: "Research",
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

	memberRouter := gin.New()
	noLimit := func(c *gin.Context) { c.Next() }
	handler.NewWorkspaceHandler(store, keyService).RegisterMemberWeb(memberRouter.Group("/research-member"), noLimit, noLimit)
	memberRequest := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/research-member/keys"+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+login.AccessToken)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		memberRouter.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, "%s %s", method, path)
		return rec
	}
	decodeKey := func(rec *httptest.ResponseRecorder) dto.APIKey {
		t.Helper()
		var out struct {
			Data dto.APIKey `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return out.Data
	}

	groups, listed, err := keyService.ListWorkspaceMemberKeys(ctx, login.AccessToken)
	require.NoError(t, err)
	require.Contains(t, groups, workspace.Group{ID: group.ID, Name: group.Name, Platform: group.Platform})
	require.NotContains(t, groups, workspace.Group{ID: restrictedGroup.ID, Name: restrictedGroup.Name, Platform: restrictedGroup.Platform})
	require.Empty(t, listed)
	_, err = keyService.CreateWorkspaceMemberKey(ctx, login.AccessToken, service.CreateAPIKeyRequest{Name: "restricted", GroupID: &restrictedGroup.ID})
	require.ErrorIs(t, err, workspace.ErrGroup)
	_, err = keyService.CreateWorkspaceMemberKey(ctx, "", service.CreateAPIKeyRequest{Name: "unauthenticated", GroupID: &group.ID})
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	memberRequest(http.MethodPost, "", `{"name":"missing group"}`, http.StatusForbidden)
	key := decodeKey(memberRequest(http.MethodPost, "", fmt.Sprintf(`{"name":"research test","group_id":%d,"quota":20,"expires_in_days":3,"ip_whitelist":["192.0.2.0/24"],"ip_blacklist":["192.0.2.121"],"rate_limit_5h":5,"rate_limit_1d":11,"rate_limit_7d":19}`, group.ID), http.StatusOK))
	require.NotEmpty(t, key.Key)
	require.Equal(t, 20.0, key.Quota)
	require.NotNil(t, key.ExpiresAt)
	require.Equal(t, []string{"192.0.2.0/24"}, key.IPWhitelist)
	require.Equal(t, []string{"192.0.2.121"}, key.IPBlacklist)
	require.Equal(t, 5.0, key.RateLimit5h)
	require.Equal(t, 11.0, key.RateLimit1d)
	require.Equal(t, 19.0, key.RateLimit7d)
	memberRec := memberRequest(http.MethodGet, "", "", http.StatusOK)
	require.NotContains(t, memberRec.Body.String(), key.Key)
	var options struct {
		Data struct {
			Keys []dto.APIKey `json:"keys"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(memberRec.Body.Bytes(), &options))
	require.Len(t, options.Data.Keys, 1)
	require.Equal(t, key.ID, options.Data.Keys[0].ID)
	require.Nil(t, options.Data.Keys[0].Group)
	keyPath := fmt.Sprintf("/%d", key.ID)
	memberRec = memberRequest(http.MethodGet, keyPath, "", http.StatusOK)
	require.Equal(t, "no-store", memberRec.Header().Get("Cache-Control"))
	require.Equal(t, key.Key, decodeKey(memberRec).Key)
	memberRequest(http.MethodPut, keyPath, `{"ip_whitelist":["invalid CIDR"]}`, http.StatusBadRequest)
	edited := decodeKey(memberRequest(http.MethodPut, keyPath, `{"name":"edited key","status":"inactive","expires_at":"","ip_whitelist":[],"ip_blacklist":[],"quota":21,"rate_limit_1d":12}`, http.StatusOK))
	require.Empty(t, edited.Key)
	require.Equal(t, "edited key", edited.Name)
	require.Equal(t, "inactive", edited.Status)
	require.Nil(t, edited.ExpiresAt)
	require.Empty(t, edited.IPWhitelist)
	require.Empty(t, edited.IPBlacklist)
	require.Equal(t, 21.0, edited.Quota)
	require.Equal(t, 12.0, edited.RateLimit1d)
	memberRequest(http.MethodPut, keyPath, `{"status":"active"}`, http.StatusOK)

	_, err = store.IssueKey(ctx, owner.ID, space.ID, memberID, restrictedGroup.ID, "restricted")
	require.ErrorIs(t, err, workspace.ErrNotFound)
	_, err = db.ExecContext(ctx, "INSERT INTO user_allowed_groups (user_id, group_id) VALUES ($1, $2)", owner.ID, restrictedGroup.ID)
	require.NoError(t, err)
	restrictedKey, err := store.IssueKey(ctx, owner.ID, space.ID, memberID, restrictedGroup.ID, "restricted")
	require.NoError(t, err)
	_, err = store.Allowance(ctx, memberID, restrictedKey.ID)
	require.NoError(t, err)
	_, err = keyService.CreateWorkspaceMemberKey(ctx, login.AccessToken, service.CreateAPIKeyRequest{Name: "over count limit", GroupID: &group.ID})
	require.ErrorIs(t, err, service.ErrAPIKeyCountExceeded)
	_, err = db.ExecContext(ctx, "DELETE FROM user_allowed_groups WHERE user_id = $1 AND group_id = $2", owner.ID, restrictedGroup.ID)
	require.NoError(t, err)
	restrictedPath := fmt.Sprintf("/%d", restrictedKey.ID)
	memberRequest(http.MethodGet, restrictedPath, "", http.StatusForbidden)
	memberRequest(http.MethodPut, keyPath, fmt.Sprintf(`{"group_id":%d}`, restrictedGroup.ID), http.StatusForbidden)
	maintenance := decodeKey(memberRequest(http.MethodPut, restrictedPath, `{"name":"renamed unavailable key","ip_blacklist":["192.0.2.121"],"rate_limit_5h":7}`, http.StatusOK))
	require.Equal(t, "renamed unavailable key", maintenance.Name)
	require.Equal(t, []string{"192.0.2.121"}, maintenance.IPBlacklist)
	require.Equal(t, 7.0, maintenance.RateLimit5h)
	require.Nil(t, maintenance.Group)
	memberRequest(http.MethodPut, restrictedPath, `{"status":"inactive"}`, http.StatusOK)
	memberRequest(http.MethodPut, restrictedPath, `{"status":"active"}`, http.StatusForbidden)
	_, err = db.ExecContext(ctx, `UPDATE api_keys SET status = 'quota_exhausted', quota = 10, quota_used = 10 WHERE id = $1`, restrictedKey.ID)
	require.NoError(t, err)
	memberRequest(http.MethodPut, restrictedPath, `{"reset_quota":true}`, http.StatusForbidden)
	_, err = db.ExecContext(ctx, `UPDATE api_keys SET status = 'expired', expires_at = NOW() - INTERVAL '1 minute' WHERE id = $1`, restrictedKey.ID)
	require.NoError(t, err)
	memberRequest(http.MethodPut, restrictedPath, `{"expires_at":""}`, http.StatusForbidden)
	rebound := decodeKey(memberRequest(http.MethodPut, restrictedPath, fmt.Sprintf(`{"group_id":%d,"expires_at":""}`, group.ID), http.StatusOK))
	require.Equal(t, group.ID, *rebound.GroupID)
	require.Equal(t, service.StatusActive, rebound.Status)
	memberRequest(http.MethodGet, restrictedPath, "", http.StatusOK)
	_, err = store.RevokeKey(ctx, owner.ID, space.ID, memberID, restrictedKey.ID)
	require.NoError(t, err)
	memberRequest(http.MethodPut, restrictedPath, `{"status":"active"}`, http.StatusForbidden)
	_, err = store.Allowance(ctx, memberID, restrictedKey.ID)
	require.ErrorIs(t, err, workspace.ErrGroup)
	memberRequest(http.MethodDelete, restrictedPath, "", http.StatusOK)
	memberRequest(http.MethodGet, restrictedPath, "", http.StatusNotFound)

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
		APIKeyQuotaCost: 3, APIKeyRateLimitCost: 3,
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
	beforeReset := decodeKey(memberRequest(http.MethodGet, keyPath, "", http.StatusOK))
	require.Equal(t, 3.0, beforeReset.QuotaUsed)
	require.Equal(t, 3.0, beforeReset.Usage5h)
	reset := decodeKey(memberRequest(http.MethodPut, keyPath, `{"reset_quota":true,"reset_rate_limit_usage":true}`, http.StatusOK))
	require.Zero(t, reset.QuotaUsed)
	require.Zero(t, reset.Usage5h)
	require.Zero(t, reset.Usage1d)
	require.Zero(t, reset.Usage7d)
	memberAfterReset, err := store.MemberWebOverview(ctx, login.AccessToken)
	require.NoError(t, err)
	require.Equal(t, 3.0, memberAfterReset.Member.WeekUsed)
	require.Equal(t, 3.0, memberAfterReset.Member.MonthUsed)

	// An owner can manage multiple workspaces, all spending the same wallet.
	secondSpace, err := store.Create(ctx, workspace.CreateInput{
		OwnerEmail: owner.Email, Name: "Another workspace",
		GroupIDs: []int64{group.ID},
	})
	require.NoError(t, err)
	secondMember, err := store.SaveMember(ctx, owner.ID, secondSpace.ID, 0, workspace.MemberInput{
		Name: "Second member", BaseLimit: 4,
	})
	require.NoError(t, err)
	secondKey, err := store.IssueKey(ctx, owner.ID, secondSpace.ID, secondMember, group.ID, "second key")
	require.NoError(t, err)
	secondKeyPath := fmt.Sprintf("/%d", secondKey.ID)
	memberRequest(http.MethodGet, secondKeyPath, "", http.StatusNotFound)
	memberRequest(http.MethodPut, secondKeyPath, `{"name":"other member key"}`, http.StatusNotFound)
	memberRequest(http.MethodDelete, secondKeyPath, "", http.StatusNotFound)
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
	handler.NewWorkspaceHandler(store, keyService).RegisterAdmin(admin)
	ownerRoutes := router.Group("/research-workspaces", func(c *gin.Context) {
		userID := other.ID
		if c.GetHeader("Test-Owner") == "true" {
			userID = owner.ID
		}
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID})
	})
	handler.NewWorkspaceHandler(store, keyService).Register(ownerRoutes)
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
	memberDeletePath := fmt.Sprintf("%s/%d/members/%d", adminPath, space.ID, memberID)
	require.Equal(t, http.StatusForbidden, request(http.MethodDelete, memberDeletePath, service.RoleUser, service.AuditAuthMethodJWT).Code)
	require.Equal(t, http.StatusForbidden, request(http.MethodDelete, memberDeletePath, service.RoleAdmin, service.AuditAuthMethodAdminAPIKey).Code)
	require.Equal(t, http.StatusNotFound, request(http.MethodDelete, fmt.Sprintf("%s/members/%d", secondPath, memberID), service.RoleAdmin, service.AuditAuthMethodJWT).Code)
	require.Equal(t, http.StatusNotFound, request(http.MethodDelete, fmt.Sprintf("/research-workspaces/%d/members/%d", space.ID, memberID), service.RoleUser, service.AuditAuthMethodJWT).Code)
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
	_, err = userRepo.GetByID(ctx, secondMember)
	require.ErrorIs(t, err, service.ErrUserNotFound)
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
	ownerOverview, err = store.Overview(ctx, owner.ID, space.ID)
	require.NoError(t, err)
	require.Len(t, ownerOverview.Grants, 1)
	grant := ownerOverview.Grants[0]
	deleteHistory := func(id, allocation int64, asOwner bool) int {
		t.Helper()
		path := fmt.Sprintf("/research-workspaces/%d/allocations/%d/history", id, allocation)
		req := httptest.NewRequestWithContext(ctx, http.MethodDelete, path, nil)
		if asOwner {
			req.Header.Set("Test-Owner", "true")
		}
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		return out.Code
	}
	require.Equal(t, http.StatusBadRequest, deleteHistory(space.ID, 0, true))
	require.Equal(t, http.StatusNotFound, deleteHistory(space.ID, grant.ID, false))
	require.Equal(t, http.StatusNotFound, deleteHistory(space.ID, grant.ID+1, true))
	require.Equal(t, http.StatusConflict, deleteHistory(space.ID, grant.ID, true))
	require.NoError(t, store.Reclaim(ctx, owner.ID, space.ID, grant.ID))
	require.Equal(t, http.StatusConflict, deleteHistory(space.ID, grant.ID, true), "keep control of active schedules")
	require.NoError(t, store.CancelRule(ctx, owner.ID, space.ID, grant.RuleID))
	require.Equal(t, http.StatusOK, deleteHistory(space.ID, grant.ID, true))
	require.NoError(t, store.Grant(ctx, owner.ID, space.ID, workspace.GrantInput{
		UserID: memberID, Amount: 1, Schedule: "monthly",
	}))
	require.ErrorIs(t, store.DeleteMember(ctx, other.ID, space.ID, memberID), workspace.ErrNotFound)
	rec = request(http.MethodDelete, memberDeletePath, service.RoleAdmin, service.AuditAuthMethodJWT)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, http.StatusNotFound, request(http.MethodDelete, memberDeletePath, service.RoleAdmin, service.AuditAuthMethodJWT).Code)
	_, err = userRepo.GetByID(ctx, memberID)
	require.ErrorIs(t, err, service.ErrUserNotFound)
	visibleUsers, _, err := userRepo.List(ctx, pagination.PaginationParams{Page: 1, PageSize: 100})
	require.NoError(t, err)
	for _, visibleUser := range visibleUsers {
		require.NotEqual(t, memberID, visibleUser.ID)
		require.NotEqual(t, secondMember, visibleUser.ID)
	}
	archivedUser, err := userRepo.GetByIDIncludeDeleted(ctx, memberID)
	require.NoError(t, err)
	require.Equal(t, service.StatusDisabled, archivedUser.Status)
	_, err = store.MemberWebOverview(ctx, login.AccessToken)
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	require.ErrorIs(t, store.SetActive(ctx, owner.ID, space.ID, memberID, true), workspace.ErrNotFound)
	_, err = keyService.CreateWorkspaceMemberKey(ctx, login.AccessToken, service.CreateAPIKeyRequest{Name: "after deletion", GroupID: &group.ID})
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	var keyStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM api_keys WHERE id = $1", key.ID).Scan(&keyStatus))
	require.Equal(t, "disabled", keyStatus)
	ownerOverview, err = store.Overview(ctx, owner.ID, space.ID)
	require.NoError(t, err)
	require.Empty(t, ownerOverview.Members)
	require.Equal(t, 3.0, ownerOverview.Used, "removing a member preserves historical spending")
	require.Len(t, ownerOverview.Grants, 1)
	require.Zero(t, ownerOverview.Grants[0].Available, "unused grants are reclaimed")
	require.True(t, ownerOverview.Grants[0].Cancelled)
	grant = ownerOverview.Grants[0]
	require.Equal(t, http.StatusOK, deleteHistory(space.ID, grant.ID, true))
	require.Equal(t, http.StatusOK, deleteHistory(space.ID, grant.ID, true), "retry safely")
	afterDelete, err := store.Overview(ctx, owner.ID, space.ID)
	require.NoError(t, err)
	require.Empty(t, afterDelete.Grants)
	require.Equal(t, ownerOverview.Used, afterDelete.Used)
	require.Equal(t, ownerOverview.OwnerBalance, afterDelete.OwnerBalance)
	history, err := store.Usage(ctx, owner.ID, space.ID, memberID, 0, "")
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, 3.0, history[0].Amount)
	replacementMember, err := store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{Name: "Member", BaseLimit: 5})
	require.NoError(t, err)
	ownerDelete := httptest.NewRequestWithContext(ctx, http.MethodDelete, fmt.Sprintf("/research-workspaces/%d/members/%d", space.ID, replacementMember), nil)
	ownerDelete.Header.Set("Test-Owner", "true")
	ownerDeleteResponse := httptest.NewRecorder()
	router.ServeHTTP(ownerDeleteResponse, ownerDelete)
	require.Equal(t, http.StatusOK, ownerDeleteResponse.Code)
}

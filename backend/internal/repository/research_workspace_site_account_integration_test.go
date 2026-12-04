//go:build integration

package repository

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/Wei-Shaw/sub2api/migrations"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestResearchMemberSiteAccountAndConcurrency(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	const databaseName = "research_member_site_account_test"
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

	users := NewUserRepository(client, db)
	var cfg config.Config
	cfg.JWT.Secret = "test-research-site-account-jwt"
	cfg.JWT.ExpireHour = 1
	auth := service.NewAuthService(client, users, nil, nil, &cfg, nil, nil, nil, nil, nil, nil, nil, nil)
	userService := service.NewUserService(users, nil, nil, nil)
	store := workspace.NewStore(db)
	owner := mustCreateUser(t, client, &service.User{Email: "owner@example.com", Concurrency: 2})
	ownerToken, err := auth.GenerateToken(ctx, owner)
	require.NoError(t, err)
	space, err := store.Create(ctx, workspace.CreateInput{
		OwnerEmail: owner.Email, Name: "Research", MonthlyBudget: 20,
	})
	require.NoError(t, err)

	const password = "test member site password"
	hash, err := auth.HashPassword(password)
	require.NoError(t, err)
	legacy := mustCreateUser(t, client, &service.User{
		Email: "legacy@example.com", PasswordHash: hash, Concurrency: 2,
	})
	legacyToken, err := auth.GenerateToken(ctx, legacy)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO research_members (user_id, workspace_id, name)
		VALUES ($1, $2, 'Legacy')
	`, legacy.ID, space.ID)
	require.NoError(t, err)

	_, _, err = auth.Login(ctx, legacy.Email, password)
	require.ErrorIs(t, err, service.ErrWorkspaceMemberSiteAccount)
	_, err = auth.RefreshToken(ctx, legacyToken)
	require.ErrorIs(t, err, service.ErrWorkspaceMemberSiteAccount)
	_, err = auth.GenerateTokenPair(ctx, legacy, "")
	require.ErrorIs(t, err, service.ErrWorkspaceMemberSiteAccount)

	router := gin.New()
	authenticated := router.Group("/api/v1", gin.HandlerFunc(middleware.NewJWTAuthMiddleware(auth, userService, nil, nil)))
	routes := []struct{ method, path string }{
		{http.MethodPost, "/payment/orders"},
		{http.MethodGet, "/payment/plans"},
		{http.MethodPost, "/redeem"},
		{http.MethodGet, "/subscriptions"},
	}
	for _, route := range routes {
		authenticated.Handle(route.method, route.path, func(c *gin.Context) { c.Status(http.StatusNoContent) })
	}
	checkAccess := func(token string, status int) {
		t.Helper()
		for _, route := range routes {
			req := httptest.NewRequest(route.method, "/api/v1"+route.path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			resp := httptest.NewRecorder()
			router.ServeHTTP(resp, req)
			require.Equal(t, status, resp.Code, route.path)
		}
	}
	checkAccess(legacyToken, http.StatusForbidden)
	checkAccess(ownerToken, http.StatusNoContent)

	invite, err := store.InviteMember(ctx, owner.ID, space.ID, legacy.ID)
	require.NoError(t, err)
	session, err := store.ActivateMember(ctx, invite.InviteToken, password)
	require.NoError(t, err)
	_, err = store.MemberWebOverview(ctx, session.AccessToken)
	require.NoError(t, err)
	checkAccess(session.AccessToken, http.StatusUnauthorized)

	keyGroup := mustCreateGroup(t, client, &service.Group{Name: "Model group", Platform: service.PlatformOpenAI})
	key, err := store.IssueKey(ctx, owner.ID, space.ID, legacy.ID, keyGroup.ID, "Legacy key")
	require.NoError(t, err)
	createdID, err := store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{Name: "New"})
	require.NoError(t, err)
	customID, err := store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{Name: "Custom"})
	require.NoError(t, err)
	pausedID, err := store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{Name: "Paused"})
	require.NoError(t, err)
	require.NoError(t, store.SetActive(ctx, owner.ID, space.ID, pausedID, false))
	disabledID, err := store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{Name: "Disabled"})
	require.NoError(t, err)
	_, err = client.User.UpdateOneID(disabledID).SetStatus(service.StatusDisabled).Save(ctx)
	require.NoError(t, err)
	deletedID, err := store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{Name: "Deleted"})
	require.NoError(t, err)
	require.NoError(t, store.DeleteMember(ctx, owner.ID, space.ID, deletedID))
	deletedSpace, err := store.Create(ctx, workspace.CreateInput{
		OwnerEmail: owner.Email, Name: "Deleted group", MonthlyBudget: 20,
	})
	require.NoError(t, err)
	deletedSpaceMemberID, err := store.SaveMember(ctx, owner.ID, deletedSpace.ID, 0, workspace.MemberInput{Name: "Deleted group's member"})
	require.NoError(t, err)
	require.NoError(t, store.Delete(ctx, deletedSpace.ID))
	_, err = db.ExecContext(ctx, `
		UPDATE users SET concurrency = CASE WHEN id = $1 THEN 7 ELSE 2 END
		WHERE id IN ($1, $2, $3, $4, $5)
	`, customID, pausedID, disabledID, deletedID, deletedSpaceMemberID)
	require.NoError(t, err)

	migration, err := migrations.FS.ReadFile("334_research_member_default_concurrency.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = db.ExecContext(ctx, string(migration))
		require.NoError(t, err)
	}
	for id, want := range map[int64]int{
		owner.ID: 2, legacy.ID: 50, createdID: 50, customID: 7, pausedID: 50,
		disabledID: 50, deletedID: 2, deletedSpaceMemberID: 2,
	} {
		user, err := users.GetByIDIncludeDeleted(ctx, id)
		require.NoError(t, err)
		require.Equal(t, want, user.Concurrency, "user %d", id)
	}
	var invalidations int
	require.NoError(t, db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM auth_cache_invalidation_outbox
		WHERE cache_key = encode(sha256(convert_to($1, 'UTF8')), 'hex')
	`, key.Key).Scan(&invalidations))
	require.Equal(t, 1, invalidations)

	// Simulate accounts left visible by releases before removal archived the user.
	_, err = db.ExecContext(ctx, `UPDATE users SET deleted_at = NULL, status = 'active', password_hash = 'legacy-hash' WHERE id IN ($1, $2)`, deletedID, deletedSpaceMemberID)
	require.NoError(t, err)
	removalMigration, err := migrations.FS.ReadFile("335_research_removed_member_accounts.sql")
	require.NoError(t, err)
	for range 2 {
		_, err = db.ExecContext(ctx, string(removalMigration))
		require.NoError(t, err)
	}
	visible, _, err := users.List(ctx, pagination.PaginationParams{Page: 1, PageSize: 100})
	require.NoError(t, err)
	visibleIDs := make([]int64, 0, len(visible))
	for _, item := range visible {
		visibleIDs = append(visibleIDs, item.ID)
	}
	require.NotContains(t, visibleIDs, deletedID)
	require.NotContains(t, visibleIDs, deletedSpaceMemberID)
	for _, id := range []int64{owner.ID, legacy.ID, createdID, customID, pausedID, disabledID} {
		require.Contains(t, visibleIDs, id)
	}
	for _, id := range []int64{deletedID, deletedSpaceMemberID} {
		archived, err := users.GetByIDIncludeDeleted(ctx, id)
		require.NoError(t, err)
		require.Equal(t, service.StatusDisabled, archived.Status)
		require.NotEqual(t, "legacy-hash", archived.PasswordHash)
	}

	require.NoError(t, store.DeleteMember(ctx, owner.ID, space.ID, legacy.ID))
	checkAccess(legacyToken, http.StatusUnauthorized)
}

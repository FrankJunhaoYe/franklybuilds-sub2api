//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestResearchWorkspaceMemberLifecycleAndBilling(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	suffix := uuid.NewString()
	owner := mustCreateUser(t, integrationEntClient, &service.User{
		Email: "research-owner-" + suffix + "@example.com", Balance: 20,
	})
	other := mustCreateUser(t, integrationEntClient, &service.User{
		Email: "research-other-" + suffix + "@example.com",
	})
	group := mustCreateGroup(t, integrationEntClient, &service.Group{
		Name: "research-" + suffix, Platform: service.PlatformOpenAI,
	})
	store := workspace.NewStore(integrationDB)
	space, err := store.Create(ctx, workspace.CreateInput{
		OwnerEmail: owner.Email, Name: "Research", MonthlyBudget: 10, ProjectBudget: 2,
		GroupIDs: []int64{group.ID},
	})
	require.NoError(t, err)
	memberID, err := store.SaveMember(ctx, owner.ID, space.ID, 0, workspace.MemberInput{
		Name: "Member", BaseLimit: 4, WeeklyLimit: 4, MonthlyLimit: 4,
	})
	require.NoError(t, err)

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

	key, err := store.IssueKey(ctx, owner.ID, space.ID, memberID, group.ID, "research test")
	require.NoError(t, err)
	reservationID := "research-reservation-" + suffix
	allowed, _, err := store.ReserveInflightBalance(ctx, memberID, reservationID, 3, 0, time.Minute)
	require.NoError(t, err)
	require.True(t, allowed)
	_, _, err = store.ReserveInflightBalance(ctx, memberID, "other-"+suffix, 2, 0, time.Minute)
	require.ErrorIs(t, err, workspace.ErrBalance)

	billing := NewUsageBillingRepository(integrationEntClient, integrationDB)
	charge := &service.UsageBillingCommand{
		RequestID: "research-usage-" + suffix, APIKeyID: key.ID, UserID: memberID,
		Model: "gpt-test", BalanceCost: 3, WorkspaceMember: true, WorkspaceReservationID: reservationID,
		InputTokens: 20, OutputTokens: 10, CacheCreationTokens: 4, CacheReadTokens: 6,
	}
	result, err := billing.Apply(ctx, charge)
	require.NoError(t, err)
	require.True(t, result.Applied)
	require.False(t, result.BalanceOverdrafted)
	duplicate, err := billing.Apply(ctx, charge)
	require.NoError(t, err)
	require.False(t, duplicate.Applied)
	require.NoError(t, store.ReleaseInflightBalance(ctx, memberID, reservationID))

	var balance float64
	require.NoError(t, integrationDB.QueryRowContext(ctx,
		"SELECT balance FROM users WHERE id = $1", owner.ID).Scan(&balance))
	require.Equal(t, 20.0, balance)
	overview, err := store.MemberWebOverview(ctx, login.AccessToken)
	require.NoError(t, err)
	require.Equal(t, 1.0, overview.Member.Available)
	require.EqualValues(t, 40, overview.Member.MonthTokens)
	usage, err := store.MemberWebUsage(ctx, login.AccessToken, 0, "gpt-test")
	require.NoError(t, err)
	require.Len(t, usage, 1)
	require.NotNil(t, usage[0].TotalTokens)
	require.EqualValues(t, 40, *usage[0].TotalTokens)

	require.NoError(t, store.SetActive(ctx, owner.ID, space.ID, memberID, false))
	_, err = store.MemberWebOverview(ctx, session.AccessToken)
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	_, err = store.MemberWebUsage(ctx, login.AccessToken, 0, "")
	require.ErrorIs(t, err, workspace.ErrMemberSession)
	_, err = store.Allowance(ctx, memberID, key.ID)
	require.ErrorIs(t, err, workspace.ErrInactive)
}

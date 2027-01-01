//go:build unit

package service

import (
	"context"
	"math"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestGroupMinimumBalanceAdmission(t *testing.T) {
	cache := &balanceEligibilityCacheStub{balance: 90}
	repo := &balanceLoadUserRepoStub{balance: 63}
	svc := NewBillingCacheService(cache, repo, nil, nil, nil, nil, &config.Config{}, nil)
	t.Cleanup(svc.Stop)
	auth := &APIKeyService{userRepo: repo}
	user := &User{ID: 1, Balance: 90}
	group := &Group{ID: 8, MinimumBalance: 50}
	key := &APIKey{User: user, UserID: user.ID, Group: group}
	ctx := context.Background()
	check := func() error {
		return svc.CheckBillingEligibility(ctx, user, key, group, nil, PlatformOpenAI)
	}
	require.NoError(t, auth.CheckGroupMinimumBalance(ctx, key))
	require.NoError(t, check())
	repo.balance = 49.99 // A settled turn, while both caches still show 90.
	require.Equal(t, "GROUP_MINIMUM_BALANCE", infraerrors.Reason(check()))
	require.ErrorContains(t, auth.CheckGroupMinimumBalance(ctx, key), "at least 50")
	require.ErrorContains(t, svc.CheckGroupMinimumBalance(ctx, user, key, group), "at least 50")
	group.MinimumBalance = 15.75
	require.NoError(t, check())
	group.MinimumBalance = 0
	before := repo.calls.Load()
	require.NoError(t, auth.CheckGroupMinimumBalance(ctx, key))
	require.NoError(t, check())
	require.Equal(t, before, repo.calls.Load())
}

func TestGroupMinimumBalanceValidation(t *testing.T) {
	for _, invalid := range []float64{-1, 1e12, 0.000000001, math.NaN(), math.Inf(1)} {
		require.Error(t, validateGroupMinimumBalance(invalid))
	}
	for _, valid := range []float64{0, 0.00000001, 34.99} {
		require.NoError(t, validateGroupMinimumBalance(valid))
	}
	key := &APIKey{User: &User{ID: 1}, Group: &Group{MinimumBalance: 5}}
	require.ErrorIs(t, (&APIKeyService{}).CheckGroupMinimumBalance(context.Background(), key), ErrBillingServiceUnavailable)
}

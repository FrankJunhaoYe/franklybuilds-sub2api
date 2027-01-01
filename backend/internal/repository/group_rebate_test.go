//go:build unit

package repository

import (
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupRebateFundedAmount(t *testing.T) {
	cmd := &service.UsageBillingCommand{BalanceCost: 3}
	for _, tc := range []struct{ balance, want float64 }{{1, 3}, {0, 3}, {-0.1, 2.9}, {-3, 0}, {-7, 0}} {
		got := fundedUsageAmount(cmd, &service.UsageBillingApplyResult{NewBalance: &tc.balance})
		require.Equal(t, tc.want, got.InexactFloat64())
	}
	paid := 1.5
	got := fundedUsageAmount(cmd, &service.UsageBillingApplyResult{SharedWalletDebit: &paid})
	require.Equal(t, paid, got.InexactFloat64())
}

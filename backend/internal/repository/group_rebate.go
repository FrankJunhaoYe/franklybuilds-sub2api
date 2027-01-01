package repository

import (
	"context"
	"database/sql"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/shopspring/decimal"
)

// Only the funded portion qualifies. An overdraft must not generate a reward.
func fundedUsageAmount(cmd *service.UsageBillingCommand, result *service.UsageBillingApplyResult) decimal.Decimal {
	if result.SharedWalletDebit != nil {
		return usageBillingAmount(*result.SharedWalletDebit)
	}
	amount := usageBillingAmount(cmd.BalanceCost)
	if result.NewBalance != nil && *result.NewBalance < 0 {
		return decimal.Max(decimal.Zero, amount.Add(usageBillingAmount(*result.NewBalance)))
	}
	return amount
}

func accrueGroupRebate(ctx context.Context, tx *sql.Tx, groupID, userID int64, amount decimal.Decimal) error {
	return accrueSplitRebate(ctx, tx, groupID, userID, amount, 0, decimal.Zero)
}

// Both parts of a split see the same settlement time. The shared lock makes
// closing the campaign wait for pending accruals before reading the totals.
func accrueSplitRebate(ctx context.Context, tx *sql.Tx, groupID, firstID int64, first decimal.Decimal, secondID int64, second decimal.Decimal) error {
	if groupID <= 0 || (!first.IsPositive() && !second.IsPositive()) {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		WITH active AS (
			SELECT id FROM group_rebate_campaigns
			WHERE group_id=$1 AND canceled_at IS NULL AND sealed_at IS NULL
			  AND starts_at <= statement_timestamp() AND ends_at > statement_timestamp()
			FOR SHARE
		)
		INSERT INTO group_rebate_totals(campaign_id,user_id,charged)
		SELECT active.id, wallet, SUM(amount)
		FROM active CROSS JOIN (VALUES ($2::bigint,$3::numeric), ($4::bigint,$5::numeric)) AS payments(wallet,amount)
		WHERE wallet>0 AND amount>0
		GROUP BY active.id, wallet ORDER BY wallet
		ON CONFLICT (campaign_id,user_id) DO UPDATE
		SET charged=group_rebate_totals.charged+EXCLUDED.charged
	`, groupID, firstID, first, secondID, second)
	return err
}

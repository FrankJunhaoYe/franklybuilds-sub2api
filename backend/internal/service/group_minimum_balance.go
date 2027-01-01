package service

import (
	"context"
	"fmt"
	"math"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/shopspring/decimal"
)

func validateGroupMinimumBalance(amount float64) error {
	if math.IsNaN(amount) || amount < 0 || amount >= 1e12 || decimal.NewFromFloat(amount).Exponent() < -8 {
		return infraerrors.BadRequest("INVALID_MINIMUM_BALANCE", "minimum_balance must be non-negative, below 1 trillion and have at most 8 decimal places")
	}
	return nil
}

// CheckGroupMinimumBalance covers authenticated gateway routes, including those
// that do not enter the ordinary token billing preflight.
func (s *APIKeyService) CheckGroupMinimumBalance(ctx context.Context, key *APIKey) error {
	if key == nil || key.Group == nil || key.Group.MinimumBalance == 0 {
		return nil
	}
	return checkGroupMinimumBalance(ctx, s.userRepo, s.workspaces, key.User, key, key.Group)
}

// CheckGroupMinimumBalance rechecks after a queue wait or on a new WS turn
// without incrementing RPM or reserving funds.
func (s *BillingCacheService) CheckGroupMinimumBalance(ctx context.Context, user *User, key *APIKey, group *Group) error {
	if group == nil || group.MinimumBalance == 0 || (s.cfg != nil && s.cfg.RunMode == config.RunModeSimple) {
		return nil
	}
	return checkGroupMinimumBalance(ctx, s.userRepo, s.workspaces, user, key, group)
}

func checkGroupMinimumBalance(ctx context.Context, users UserRepository, store *workspace.Store, user *User, key *APIKey, group *Group) error {
	if user == nil {
		return ErrBillingServiceUnavailable
	}
	balance, err := groupPaymentBalance(ctx, users, store, user, key)
	if err != nil {
		return err
	}
	if balance >= group.MinimumBalance {
		return nil
	}
	return infraerrors.Forbidden("GROUP_MINIMUM_BALANCE", fmt.Sprintf("This group requires an available balance of at least %s.", decimal.NewFromFloat(group.MinimumBalance)))
}

func groupPaymentBalance(ctx context.Context, users UserRepository, store *workspace.Store, user *User, key *APIKey) (float64, error) {
	if key.IsProjectKey() || user.IsWorkspaceMember() {
		if store == nil || key == nil {
			return 0, ErrBillingServiceUnavailable
		}
		if key.IsProjectKey() {
			amount, err := store.ProjectPaymentAvailable(ctx, key.projectKey())
			if err != nil {
				return 0, workspaceBillingError(err)
			}
			return amount, nil
		}
		allowance, err := store.Allowance(ctx, user.ID, key.ID)
		if err != nil {
			return 0, workspaceBillingError(err)
		}
		return allowance.Available(), nil
	}

	// Auth and Redis balances can lag a committed debit. Only configured
	// groups incur a live read. Subtract any pending shared-wallet holds.
	if store != nil {
		balance, err := store.OrdinaryPaymentAvailable(ctx, user.ID)
		if err != nil {
			return 0, workspaceBillingError(err)
		}
		return balance, nil
	}
	if users == nil {
		return 0, ErrBillingServiceUnavailable
	}
	current, err := users.GetByID(ctx, user.ID)
	if err != nil || current == nil {
		return 0, ErrBillingServiceUnavailable.WithCause(err)
	}
	return current.Balance, nil
}

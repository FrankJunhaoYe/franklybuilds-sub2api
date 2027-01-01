package workspace

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

const (
	BillingPersonal     = "personal"
	BillingProjectFirst = "project_first"
	BillingProjectOnly  = "project_only"
)

var ErrPersonalWallet = infraerrors.TooManyRequests("WORKSPACE_PERSONAL_BALANCE", "成员个人钱包余额不足")

type ProjectKey struct {
	WorkspaceID int64
	UserID      int64
	KeyID       int64
	GroupID     int64
	Mode        string
}

type ProjectPricing struct {
	Multiplier float64
	At         time.Time
}

const projectPricingQuery = `
	SELECT w.owner_id, COALESCE(rate.rate_multiplier, g.rate_multiplier)
	FROM research_workspaces w
	JOIN research_members m ON m.workspace_id=w.id AND m.user_id=$2
	JOIN users owner ON owner.id=w.owner_id
	JOIN users member ON member.id=m.user_id
	JOIN groups g ON g.id=$3
	LEFT JOIN research_workspace_group_rates rate ON rate.workspace_id=w.id AND rate.group_id=g.id
	WHERE w.id=$1 AND w.deleted_at IS NULL AND m.active AND m.deleted_at IS NULL
		AND NOT m.legacy_managed AND member.deleted_at IS NULL AND member.status='active'
		AND ` + supportedGroups + ` AND ` + workspaceGroupAccess

func projectPricing(ctx context.Context, db queryer, key ProjectKey) (int64, ProjectPricing, error) {
	var owner int64
	var pricing ProjectPricing
	err := db.QueryRowContext(ctx, projectPricingQuery, key.WorkspaceID, key.UserID, key.GroupID).Scan(&owner, &pricing.Multiplier)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, pricing, ErrGroup
	}
	pricing.At = time.Now()
	return owner, pricing, err
}

func (s *Store) ProjectPricing(ctx context.Context, key ProjectKey) (ProjectPricing, error) {
	_, pricing, err := projectPricing(ctx, s.db, key)
	return pricing, err
}

func (s *Store) ProjectAvailable(ctx context.Context, key ProjectKey) (float64, error) {
	return s.projectAvailable(ctx, key, false)
}

// ProjectPaymentAvailable includes the personal fallback only for project-first keys.
func (s *Store) ProjectPaymentAvailable(ctx context.Context, key ProjectKey) (float64, error) {
	return s.projectAvailable(ctx, key, key.Mode == BillingProjectFirst)
}

func (s *Store) projectAvailable(ctx context.Context, key ProjectKey, includePersonal bool) (float64, error) {
	var amount float64
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		var locked int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM research_workspaces WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, key.WorkspaceID).Scan(&locked); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInactive
			}
			return err
		}
		ownerID, _, err := projectPricing(ctx, tx, key)
		if err != nil {
			return err
		}
		wallets, err := lockProjectWallets(ctx, tx, ownerID, key.UserID)
		if err != nil {
			return err
		}
		p := currentPeriods()
		if err := refreshGrants(ctx, tx, key.WorkspaceID, p); err != nil {
			return err
		}
		entitlement, _, _, err := projectEntitlement(ctx, tx, key, p)
		if err != nil {
			return err
		}
		spendable, err := spendableProjectWallet(ctx, tx, ownerID, key.UserID, "", wallets.owner)
		if err != nil {
			return err
		}
		available := decimal.Min(entitlement, spendable)
		if includePersonal {
			if ownerID == key.UserID {
				available = spendable
			} else {
				personal, err := spendableProjectWallet(ctx, tx, key.UserID, key.UserID, "", wallets.personal)
				if err != nil {
					return err
				}
				available = available.Add(personal)
			}
		}
		amount, _ = available.Float64()
		return nil
	})
	return amount, err
}

type projectWallets struct {
	owner, personal decimal.Decimal
}

// Project and legacy reservations use the same workspace-then-wallet lock order.
// A fixed wallet order also covers two users who sponsor each other's projects.
func lockProjectWallets(ctx context.Context, tx *sql.Tx, ownerID, userID int64) (projectWallets, error) {
	var out projectWallets
	rows, err := tx.QueryContext(ctx, `SELECT id, balance FROM users WHERE id IN ($1,$2) ORDER BY id FOR UPDATE`, ownerID, userID)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var balance decimal.Decimal
		if err := rows.Scan(&id, &balance); err != nil {
			return out, err
		}
		if id == ownerID {
			out.owner = balance
		}
		if id == userID {
			out.personal = balance
		}
	}
	return out, rows.Err()
}

// PendingProjectWallet includes project debits and personal payments reserved by
// project-first keys, across every project sharing the wallet.
func PendingProjectWallet(ctx context.Context, db queryer, userID int64, exclude string) (decimal.Decimal, error) {
	var out decimal.Decimal
	err := db.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(CASE WHEN owner_id=$1 THEN project_amount ELSE 0 END +
			CASE WHEN user_id=$1 THEN personal_amount ELSE 0 END),0)
			+ COALESCE((SELECT SUM(amount) FROM project_wallet_personal_reservations
				WHERE user_id=$1 AND id<>$2 AND expires_at>NOW()),0)
		FROM project_reservations WHERE (owner_id=$1 OR user_id=$1)
			AND id<>$2 AND expires_at>NOW()
	`, userID, exclude).Scan(&out)
	return out, err
}

// ProjectWalletFunds checks the wallet under lock before a competing debit.
func ProjectWalletFunds(ctx context.Context, tx *sql.Tx, userID int64) (balance, held decimal.Decimal, err error) {
	if err = tx.QueryRowContext(ctx, `
		SELECT balance FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE
	`, userID).Scan(&balance); err != nil {
		return balance, held, err
	}
	held, err = PendingProjectWallet(ctx, tx, userID, "")
	return balance, held, err
}

// OrdinaryPaymentAvailable always reads the wallet, even without pending holds.
func (s *Store) OrdinaryPaymentAvailable(ctx context.Context, userID int64) (float64, error) {
	held, err := PendingProjectWallet(ctx, s.db, userID, "")
	if err != nil {
		return 0, err
	}
	return s.ordinaryBalanceAfterHolds(ctx, userID, held)
}

// AvailableOrdinaryBalance reports cash outside live project holds. A wallet
// with no shared holds can continue to use the ordinary balance cache.
func (s *Store) AvailableOrdinaryBalance(ctx context.Context, userID int64) (float64, bool, error) {
	held, err := PendingProjectWallet(ctx, s.db, userID, "")
	if err != nil || !held.IsPositive() {
		return 0, false, err
	}
	amount, err := s.ordinaryBalanceAfterHolds(ctx, userID, held)
	return amount, true, err
}

func (s *Store) ordinaryBalanceAfterHolds(ctx context.Context, userID int64, held decimal.Decimal) (float64, error) {
	var balance decimal.Decimal
	if err := s.db.QueryRowContext(ctx, `SELECT balance FROM users WHERE id=$1 AND deleted_at IS NULL`, userID).Scan(&balance); err != nil {
		return 0, err
	}
	available, _ := decimal.Max(decimal.Zero, balance.Sub(held)).Float64()
	return available, nil
}

func addProjectHoldsToLegacy(ctx context.Context, tx *sql.Tx, ownerID int64, holds *reservations) error {
	wallet, err := PendingProjectWallet(ctx, tx, ownerID, "")
	if err != nil {
		return err
	}
	walletAmount, _ := wallet.Float64()
	holds.wallet += walletAmount
	return nil
}

type projectGrantHold struct {
	id        int64
	available decimal.Decimal
}

func availableProjectGrants(ctx context.Context, tx *sql.Tx, key ProjectKey, p periods) ([]projectGrantHold, decimal.Decimal, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, GREATEST(a.amount-a.spent-a.reclaimed-COALESCE((
			SELECT SUM(h.amount) FROM project_reservation_grants h
			JOIN project_reservations hold ON hold.id=h.reservation_id
			WHERE h.allocation_id=a.id AND hold.expires_at>NOW()
		),0),0)
		FROM research_grant_allocations a
		JOIN research_grant_rules r ON r.id=a.rule_id
		WHERE r.workspace_id=$1 AND r.user_id=$2 AND a.period_start BETWEEN $3::date AND $4::date AND NOT a.reclaim_pending
		ORDER BY a.period_start,a.id
	`, key.WorkspaceID, key.UserID, p.month, p.day)
	if err != nil {
		return nil, decimal.Zero, err
	}
	defer func() { _ = rows.Close() }()
	var grants []projectGrantHold
	total := decimal.Zero
	for rows.Next() {
		var g projectGrantHold
		if err := rows.Scan(&g.id, &g.available); err != nil {
			return nil, decimal.Zero, err
		}
		if g.available.IsPositive() {
			grants = append(grants, g)
			total = total.Add(g.available)
		}
	}
	return grants, total, rows.Err()
}

func projectEntitlement(ctx context.Context, tx *sql.Tx, key ProjectKey, p periods) (decimal.Decimal, decimal.Decimal, []projectGrantHold, error) {
	_, allow, err := scanAllowance(tx.QueryRowContext(ctx, allowanceQuery, key.WorkspaceID, key.UserID, p.monthAt, p.weekAt, p.month, p.day))
	if err != nil {
		return decimal.Zero, decimal.Zero, nil, err
	}
	grants, grantsAvailable, err := availableProjectGrants(ctx, tx, key, p)
	if err != nil {
		return decimal.Zero, decimal.Zero, nil, err
	}
	var heldBase, heldMemberMonth, heldMemberWeek decimal.Decimal
	err = tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(base_amount) FILTER (WHERE accepted_at >= $3),0),
			COALESCE(SUM(project_amount) FILTER (WHERE accepted_at >= $3),0),
			COALESCE(SUM(project_amount) FILTER (WHERE accepted_at >= $4),0)
		FROM project_reservations WHERE workspace_id=$1 AND user_id=$2 AND expires_at>NOW()
	`, key.WorkspaceID, key.UserID, p.monthAt, p.weekAt).Scan(&heldBase, &heldMemberMonth, &heldMemberWeek)
	if err != nil {
		return decimal.Zero, decimal.Zero, nil, err
	}
	base := decimal.Max(decimal.Zero, decimal.NewFromFloat(allow.Base).Sub(heldBase))
	entitlement := allow.limitMember(base.Add(grantsAvailable), heldMemberWeek, heldMemberMonth)
	return entitlement, base, grants, nil
}

func (s *Store) ReserveProject(ctx context.Context, key ProjectKey, id string, estimate float64, ttl time.Duration) error {
	if key.Mode != BillingProjectFirst && key.Mode != BillingProjectOnly {
		return ErrGroup
	}
	if estimate < 0 || math.IsNaN(estimate) || math.IsInf(estimate, 0) {
		return ErrUnpriced
	}
	return s.mutate(ctx, func(tx *sql.Tx) error {
		var locked int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM research_workspaces WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, key.WorkspaceID).Scan(&locked); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrInactive
			}
			return err
		}
		ownerID, _, err := projectPricing(ctx, tx, key)
		if err != nil {
			return err
		}
		var currentKey bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (SELECT 1 FROM api_keys
				WHERE id=$1 AND user_id=$2 AND project_workspace_id=$3 AND group_id=$4 AND project_billing_mode=$5
					AND status='active' AND deleted_at IS NULL AND (expires_at IS NULL OR expires_at>NOW()))
		`, key.KeyID, key.UserID, key.WorkspaceID, key.GroupID, key.Mode).Scan(&currentKey); err != nil {
			return err
		}
		if !currentKey {
			return ErrInactive
		}
		wallets, err := lockProjectWallets(ctx, tx, ownerID, key.UserID)
		if err != nil {
			return err
		}
		p := currentPeriods()
		if err := refreshGrants(ctx, tx, key.WorkspaceID, p); err != nil {
			return err
		}
		entitlement, base, grants, err := projectEntitlement(ctx, tx, key, p)
		if err != nil {
			return err
		}
		estimated := decimal.NewFromFloat(estimate).RoundCeil(8)
		project := decimal.Min(estimated, entitlement)
		personal := estimated.Sub(project)
		if key.Mode == BillingProjectOnly && personal.IsPositive() {
			return ErrBalance
		}
		if project.IsPositive() {
			held, err := PendingProjectWallet(ctx, tx, ownerID, "")
			if err != nil {
				return err
			}
			legacy, err := readReservations(ctx, tx, ownerID, key.UserID, "", p.now)
			if err != nil {
				return err
			}
			if wallets.owner.LessThan(project.Add(held).Add(decimal.NewFromFloat(legacy.wallet))) {
				return ErrWallet
			}
		}
		if personal.IsPositive() {
			held, err := PendingProjectWallet(ctx, tx, key.UserID, "")
			if err != nil {
				return err
			}
			legacy, err := readReservations(ctx, tx, key.UserID, key.UserID, "", p.now)
			if err != nil {
				return err
			}
			pending := held.Add(decimal.NewFromFloat(legacy.wallet))
			if ownerID == key.UserID {
				pending = pending.Add(project)
			}
			if wallets.personal.LessThan(personal.Add(pending)) {
				return ErrPersonalWallet
			}
		}
		base = decimal.Min(base, project)
		_, err = tx.ExecContext(ctx, `
			INSERT INTO project_reservations(id,workspace_id,owner_id,user_id,key_id,mode,entitlement,project_amount,personal_amount,base_amount,accepted_at,expires_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		`, id, key.WorkspaceID, ownerID, key.UserID, key.KeyID, key.Mode, entitlement, project, personal, base, p.now, p.now.Add(ttl))
		if err != nil {
			return err
		}
		remaining := project.Sub(base)
		for _, grant := range grants {
			if !remaining.IsPositive() {
				break
			}
			take := decimal.Min(remaining, grant.available)
			if _, err := tx.ExecContext(ctx, `INSERT INTO project_reservation_grants(reservation_id,allocation_id,amount) VALUES($1,$2,$3)`, id, grant.id, take); err != nil {
				return err
			}
			remaining = remaining.Sub(take)
		}
		return nil
	})
}

func (s *Store) ReleaseProject(ctx context.Context, userID int64, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM project_reservations WHERE user_id=$1 AND id=$2`, userID, id)
	return err
}

func (s *Store) RenewProject(ctx context.Context, userID int64, id string, ttl time.Duration) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE project_reservations SET expires_at=$3 WHERE user_id=$1 AND id=$2 AND expires_at>NOW()`, userID, id, time.Now().Add(ttl))
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	return affected > 0, err
}

// ReserveProjectWalletPersonal uses the same wallet lock and pending balance
// as project calls for ordinary keys owned by project members or managers.
func (s *Store) ReserveProjectWalletPersonal(ctx context.Context, userID int64, id string, estimate float64, ttl time.Duration) (bool, error) {
	var managed bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM research_workspaces WHERE owner_id=$1 AND deleted_at IS NULL)
			OR EXISTS (SELECT 1 FROM research_members WHERE user_id=$1 AND deleted_at IS NULL AND NOT legacy_managed)
	`, userID).Scan(&managed)
	if err != nil || !managed {
		return false, err
	}
	return true, s.mutate(ctx, func(tx *sql.Tx) error {
		wallet, err := lockProjectWallets(ctx, tx, userID, userID)
		if err != nil {
			return err
		}
		balance, err := spendableProjectWallet(ctx, tx, userID, userID, "", wallet.personal)
		if err != nil {
			return err
		}
		amount := decimal.NewFromFloat(estimate).RoundCeil(8)
		if balance.LessThan(amount) {
			return ErrPersonalWallet
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM project_wallet_personal_reservations WHERE user_id=$1 AND expires_at<=NOW()`, userID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO project_wallet_personal_reservations(id,user_id,amount,expires_at) VALUES($1,$2,$3,$4)`,
			id, userID, amount, time.Now().Add(ttl))
		return err
	})
}

func (s *Store) ReleaseProjectWalletPersonal(ctx context.Context, userID int64, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM project_wallet_personal_reservations WHERE user_id=$1 AND id=$2`, userID, id)
	return err
}

func (s *Store) RenewProjectWalletPersonal(ctx context.Context, userID int64, id string, ttl time.Duration) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE project_wallet_personal_reservations SET expires_at=$3 WHERE user_id=$1 AND id=$2 AND expires_at>NOW()`, userID, id, time.Now().Add(ttl))
	if err != nil {
		return false, err
	}
	affected, err := res.RowsAffected()
	return affected > 0, err
}

// DebitProjectWalletPersonal settles the reservation without consuming funds
// held by another call and reports the actual debit.
func DebitProjectWalletPersonal(ctx context.Context, tx *sql.Tx, userID int64, id string, cost float64) (float64, float64, bool, error) {
	wallets, err := lockProjectWallets(ctx, tx, userID, userID)
	if err != nil {
		return 0, 0, false, err
	}
	available, err := spendableProjectWallet(ctx, tx, userID, userID, id, wallets.personal)
	if err != nil {
		return 0, 0, false, err
	}
	quoted := decimal.NewFromFloat(cost)
	paid := decimal.Min(available, quoted)
	var balance float64
	err = tx.QueryRowContext(ctx, `UPDATE users SET balance=balance-$2,updated_at=NOW()
		WHERE id=$1 AND deleted_at IS NULL RETURNING balance`, userID, paid).Scan(&balance)
	if err != nil {
		return 0, 0, false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_wallet_personal_reservations WHERE user_id=$1 AND id=$2`, userID, id); err != nil {
		return 0, 0, false, err
	}
	amount, _ := paid.Float64()
	return balance, amount, paid.Equal(quoted), nil
}

type ProjectPayment struct {
	WorkspaceID  int64   `json:"workspace_id"`
	ProjectPaid  float64 `json:"project_paid"`
	PersonalPaid float64 `json:"personal_paid"`
	Unfunded     float64 `json:"unfunded"`
}

func SettleProject(ctx context.Context, tx *sql.Tx, charge Settlement) (int64, *float64, ProjectPayment, error) {
	var details ProjectPayment
	var ownerID int64
	var acceptedAt, expiresAt time.Time
	var mode string
	var entitlement, heldProject, heldPersonal, heldBase decimal.Decimal
	err := tx.QueryRowContext(ctx, `
		SELECT workspace_id,owner_id,accepted_at,mode,entitlement,project_amount,personal_amount,base_amount
		FROM project_reservations WHERE id=$1 AND user_id=$2 AND key_id=$3
	`, charge.ReservationID, charge.UserID, charge.APIKeyID).Scan(
		&details.WorkspaceID, &ownerID, &acceptedAt, &mode, &entitlement, &heldProject, &heldPersonal, &heldBase)
	if err != nil {
		return 0, nil, details, err
	}
	var locked int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM research_workspaces WHERE id=$1 FOR UPDATE`, details.WorkspaceID).Scan(&locked); err != nil {
		return 0, nil, details, err
	}
	wallets, err := lockProjectWallets(ctx, tx, ownerID, charge.UserID)
	if err != nil {
		return 0, nil, details, err
	}
	// Renewal and release lock only the reservation. Read its latest expiry
	// under the same row lock after acquiring the workspace and wallet locks.
	if err := tx.QueryRowContext(ctx, `SELECT expires_at FROM project_reservations WHERE id=$1 FOR UPDATE`, charge.ReservationID).Scan(&expiresAt); err != nil {
		return 0, nil, details, err
	}
	quoted := decimal.NewFromFloat(charge.Amount).Round(8)
	projectDue := decimal.Min(quoted, entitlement)
	projectCash, err := spendableProjectWallet(ctx, tx, ownerID, charge.UserID, charge.ReservationID, wallets.owner)
	if err != nil {
		return 0, nil, details, err
	}
	current := currentPeriods()
	var availableGrants []projectGrantHold
	if expiresAt.After(current.now) {
		availableGrants, err = heldProjectGrants(ctx, tx, charge.ReservationID)
		if err != nil {
			return 0, nil, details, err
		}
	} else {
		// Expired amounts are available to other requests. Only the unreserved
		// remainder of the original period is available for a late settlement.
		heldBase = decimal.Zero
	}
	maxProject := heldBase
	for _, grant := range availableGrants {
		maxProject = maxProject.Add(grant.available)
	}
	// Extend the hold only against still available funds in the original
	// accounting period. A member removal or quota change cannot revoke the
	// existing hold, but may prevent a subsequent increase.
	if projectDue.GreaterThan(maxProject) && !acceptedAt.Before(current.weekAt) && !acceptedAt.Before(current.monthAt) {
		key := ProjectKey{WorkspaceID: details.WorkspaceID, UserID: charge.UserID}
		var eligible bool
		err := tx.QueryRowContext(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM research_members m JOIN research_workspaces w ON w.id=m.workspace_id
				WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.active AND m.deleted_at IS NULL AND w.deleted_at IS NULL
			)
		`, key.WorkspaceID, key.UserID).Scan(&eligible)
		if err != nil {
			return 0, nil, details, err
		}
		if eligible {
			available, additionalBase, additionalGrants, err := projectEntitlement(ctx, tx, key, current)
			if err != nil {
				return 0, nil, details, err
			}
			increase := decimal.Min(projectDue.Sub(maxProject), available)
			takeBase := decimal.Min(increase, additionalBase)
			heldBase = heldBase.Add(takeBase)
			maxProject = maxProject.Add(increase)
			increase = increase.Sub(takeBase)
			for _, grant := range additionalGrants {
				if !increase.IsPositive() {
					break
				}
				take := decimal.Min(increase, grant.available)
				availableGrants = append(availableGrants, projectGrantHold{id: grant.id, available: take})
				increase = increase.Sub(take)
			}
		}
	}
	// An expired hold, lower quota or smaller cash balance never moves
	// the originally earmarked project share onto the member's wallet.
	project := decimal.Min(projectDue, projectCash, maxProject)
	base := decimal.Min(project, heldBase)
	grantsPaid := project.Sub(base)
	remaining := grantsPaid
	for _, grant := range availableGrants {
		if !remaining.IsPositive() {
			break
		}
		amount := decimal.Min(remaining, grant.available)
		if _, err := tx.ExecContext(ctx, `UPDATE research_grant_allocations SET spent=spent+$2 WHERE id=$1`, grant.id, amount); err != nil {
			return 0, nil, details, err
		}
		remaining = remaining.Sub(amount)
	}
	personal := decimal.Zero
	if mode == BillingProjectFirst && quoted.GreaterThan(projectDue) {
		personalCash, err := spendableProjectWallet(ctx, tx, charge.UserID, charge.UserID, charge.ReservationID, wallets.personal)
		if err != nil {
			return 0, nil, details, err
		}
		if ownerID == charge.UserID {
			personalCash = decimal.Max(decimal.Zero, personalCash.Sub(project))
		}
		personal = decimal.Min(personalCash, quoted.Sub(projectDue))
	}
	unfunded := quoted.Sub(project).Sub(personal)

	if project.IsPositive() {
		if err := updateProjectBalance(ctx, tx, ownerID, project); err != nil {
			return 0, nil, details, err
		}
	}
	var newPersonal *float64
	if personal.IsPositive() {
		if err := updateProjectBalance(ctx, tx, charge.UserID, personal); err != nil {
			return 0, nil, details, err
		}
		balance := wallets.personal.Sub(personal)
		if charge.UserID == ownerID {
			balance = balance.Sub(project)
		}
		value, _ := balance.Float64()
		newPersonal = &value
	}
	if project.IsPositive() {
		var input, output, create, read, images *int
		// Full usage can reveal a member's private spending on a split request.
		if quoted.Equal(project) {
			input, output, create, read, images = &charge.InputTokens, &charge.OutputTokens, &charge.CacheCreationTokens, &charge.CacheReadTokens, &charge.ImageCount
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO research_charges(workspace_id,user_id,api_key_id,model,request_id,base_charged,project_charged,quoted,created_at,
				input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,image_count)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		`, details.WorkspaceID, charge.UserID, charge.APIKeyID, charge.Model, charge.RequestID, base, grantsPaid, project, acceptedAt, input, output, create, read, images)
		if err != nil {
			return 0, nil, details, err
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO project_request_payments(api_key_id,request_id,workspace_id,user_id,estimated,quoted,project_paid,personal_paid,unfunded,accepted_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, charge.APIKeyID, charge.RequestID, details.WorkspaceID, charge.UserID, heldProject.Add(heldPersonal), quoted, project, personal, unfunded, acceptedAt)
	if err != nil {
		return 0, nil, details, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_reservations WHERE id=$1`, charge.ReservationID); err != nil {
		return 0, nil, details, err
	}
	details.ProjectPaid, _ = project.Float64()
	details.PersonalPaid, _ = personal.Float64()
	details.Unfunded, _ = unfunded.Float64()
	if !project.IsPositive() {
		ownerID = 0
	}
	return ownerID, newPersonal, details, nil
}

func heldProjectGrants(ctx context.Context, tx *sql.Tx, id string) ([]projectGrantHold, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, LEAST(r.amount,GREATEST(a.amount-a.spent-a.reclaimed,0))
		FROM project_reservation_grants r
		JOIN research_grant_allocations a ON a.id=r.allocation_id
		WHERE r.reservation_id=$1
		ORDER BY a.period_start,a.id
	`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var grants []projectGrantHold
	for rows.Next() {
		var g projectGrantHold
		if err := rows.Scan(&g.id, &g.available); err != nil {
			return nil, err
		}
		grants = append(grants, g)
	}
	return grants, rows.Err()
}

func spendableProjectWallet(ctx context.Context, tx *sql.Tx, walletID, userID int64, reservationID string, balance decimal.Decimal) (decimal.Decimal, error) {
	pending, err := PendingProjectWallet(ctx, tx, walletID, reservationID)
	if err != nil {
		return decimal.Zero, err
	}
	legacy, err := readReservations(ctx, tx, walletID, userID, "", time.Now())
	if err != nil {
		return decimal.Zero, err
	}
	return decimal.Max(decimal.Zero, balance.Sub(pending).Sub(decimal.NewFromFloat(legacy.wallet))), nil
}

func updateProjectBalance(ctx context.Context, tx *sql.Tx, userID int64, amount decimal.Decimal) error {
	res, err := tx.ExecContext(ctx, `UPDATE users SET balance=balance-$2,updated_at=NOW() WHERE id=$1 AND balance>=$2`, userID, amount)
	return requireChanged(res, err)
}

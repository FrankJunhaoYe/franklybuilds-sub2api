package workspace

import (
	"context"
	"database/sql"
	"errors"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/shopspring/decimal"
)

// Caller locks the workspace before materializing dated grant installments.
func refreshGrants(ctx context.Context, tx *sql.Tx, id int64, p periods) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO research_grant_allocations(rule_id, period_start, amount)
		SELECT r.id, d.day::date, r.amount
		FROM research_grant_rules r
		CROSS JOIN generate_series($2::date::timestamp,
			$2::date + INTERVAL '1 month' - INTERVAL '1 day', INTERVAL '1 day') d(day)
		WHERE r.workspace_id = $1 AND NOT r.cancelled AND d.day >= r.starts_on
		AND (
			(r.schedule = 'once' AND d.day = r.starts_on)
			OR (r.schedule = 'monthly' AND d.day = greatest(r.starts_on, $2::date))
			OR (r.schedule = 'weekly' AND (d.day::date - r.starts_on) % 7 = 0)
		)
		ON CONFLICT (rule_id, period_start) DO NOTHING
	`, id, p.month)
	return err
}

// A pending reclaim can finish once its in-flight grants settle or expire.
func finalizePendingReclaims(ctx context.Context, tx *sql.Tx, id int64, p periods) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE research_grant_allocations a
		SET reclaimed=greatest(a.reclaimed,a.amount-a.spent-(`+projectAllocationHolds+`))
		FROM research_grant_rules r
		WHERE r.id=a.rule_id AND r.workspace_id=$1 AND a.reclaim_pending
			AND a.period_start >= $2::date AND a.period_start < $2::date+interval '1 month'
			AND a.amount>a.spent+a.reclaimed
	`, id, p.month)
	return err
}

const projectAllocationHolds = `
	SELECT COALESCE(SUM(h.amount),0) FROM project_reservation_grants h
	JOIN project_reservations p ON p.id=h.reservation_id
	WHERE h.allocation_id=a.id AND p.expires_at>clock_timestamp()
`

func (s *Store) Grant(ctx context.Context, ownerID, id int64, in GrantInput) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, id, true); err != nil {
			return err
		}
		p := currentPeriods()
		result, err := tx.ExecContext(ctx, `
			INSERT INTO research_grant_rules(workspace_id,user_id,amount,schedule,note,starts_on)
			SELECT workspace_id,user_id,$3,$4,$5,$6::date FROM research_members
			WHERE workspace_id = $1 AND user_id = $2 AND active
		`, id, in.UserID, cents(in.Amount), in.Schedule, in.Note, p.day)
		if err := requireChanged(result, err); err != nil {
			return err
		}
		return refreshGrants(ctx, tx, id, p)
	})
}

func (s *Store) Reclaim(ctx context.Context, ownerID, id, allocationID int64) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, id, true); err != nil {
			return err
		}
		p := currentPeriods()
		result, err := tx.ExecContext(ctx, `
			UPDATE research_grant_allocations a
			SET reclaimed=greatest(a.reclaimed,a.amount-a.spent-(`+projectAllocationHolds+`)),reclaim_pending=TRUE
			FROM research_grant_rules r
			WHERE a.id = $1 AND a.rule_id = r.id AND r.workspace_id = $2
				AND a.period_start >= $3::date AND a.period_start < $3::date + INTERVAL '1 month'
				AND a.amount > a.spent + a.reclaimed
		`, allocationID, id, p.month)
		return requireChanged(result, err)
	})
}

var ErrGrantUnsettled = infraerrors.Conflict("WORKSPACE_GRANT_UNSETTLED", "请先停止周期计划并回收未用额度，待在途请求结算后再删除记录")

// DeleteAllocationRecord only changes the history view. The allocation itself
// prevents refreshGrants from issuing it again. Keep the last management path
// to a live recurring rule, even if its current installment has been spent.
func (s *Store) DeleteAllocationRecord(ctx context.Context, ownerID, id, allocationID int64) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, id, true); err != nil {
			return err
		}
		var settled bool
		err := tx.QueryRowContext(ctx, `
			SELECT (r.schedule='once' OR r.cancelled)
				AND a.amount=a.spent+a.reclaimed AND (`+projectAllocationHolds+`)=0
			FROM research_grant_allocations a JOIN research_grant_rules r ON r.id=a.rule_id
			WHERE a.id=$1 AND r.workspace_id=$2 FOR UPDATE OF a
		`, allocationID, id).Scan(&settled)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !settled {
			return ErrGrantUnsettled
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE research_grant_allocations SET history_deleted_at=NOW()
			WHERE id=$1 AND history_deleted_at IS NULL
		`, allocationID)
		return err
	})
}

func (s *Store) CancelRule(ctx context.Context, ownerID, id, ruleID int64) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, id, true); err != nil {
			return err
		}
		p := currentPeriods()
		result, err := tx.ExecContext(ctx, `
			UPDATE research_grant_rules SET cancelled = TRUE
			WHERE id = $1 AND workspace_id = $2 AND NOT cancelled AND schedule <> 'once'
		`, ruleID, id)
		if err := requireChanged(result, err); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE research_grant_allocations a
			SET reclaimed=greatest(a.reclaimed,a.amount-a.spent-(`+projectAllocationHolds+`)),reclaim_pending=TRUE
			WHERE rule_id=$1 AND period_start>$2::date
		`, ruleID, p.day)
		return err
	})
}

func requireChanged(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}

func memberWorkspace(ctx context.Context, tx *sql.Tx, userID int64) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `
		SELECT w.id FROM research_members m JOIN research_workspaces w ON w.id = m.workspace_id
		WHERE m.user_id=$1 AND m.legacy_managed FOR UPDATE OF w
	`, userID).Scan(&id)
	return id, err
}

const allowanceQuery = `
	SELECT m.user_id, m.name, u.deleted_at IS NULL AND u.status = 'active' AND m.active
			AND owner.deleted_at IS NULL AND owner.status = 'active',
		m.legacy_managed, m.base_limit, m.weekly_limit, m.monthly_limit, x.week_used, x.month_used,
		CASE WHEN m.deleted_at IS NULL THEN greatest(m.base_limit-x.month_base,0) ELSE 0 END,
		COALESCE((
			SELECT SUM(a.amount-a.spent-a.reclaimed) FROM research_grant_rules r
			JOIN research_grant_allocations a ON a.rule_id = r.id
			WHERE r.workspace_id=m.workspace_id AND r.user_id=m.user_id
				AND NOT a.reclaim_pending AND a.period_start BETWEEN $5::date AND $6::date
		),0),
		CASE WHEN m.weekly_limit > 0 THEN greatest(m.weekly_limit-x.week_used,0) END,
		CASE WHEN m.monthly_limit > 0 THEN greatest(m.monthly_limit-x.month_used,0) END,
		CASE WHEN owner.deleted_at IS NULL THEN owner.balance ELSE 0 END
	FROM research_members m JOIN users u ON u.id = m.user_id
	JOIN research_workspaces w ON w.id = m.workspace_id
	JOIN users owner ON owner.id = w.owner_id
	CROSS JOIN LATERAL (
		SELECT COALESCE(SUM(base_charged) FILTER (WHERE created_at >= $3),0) AS month_base,
			COALESCE(SUM(base_charged+project_charged) FILTER (WHERE created_at >= $3),0) AS month_used,
			COALESCE(SUM(base_charged+project_charged) FILTER (WHERE created_at >= $4),0) AS week_used
		FROM research_charges WHERE workspace_id=m.workspace_id AND user_id=m.user_id AND created_at >= least($3,$4)
	) x
	WHERE m.workspace_id = $1 AND ($2 = 0 OR m.user_id = $2)
`

type scanner interface{ Scan(...any) error }

func scanAllowance(row scanner) (Member, Allowance, error) {
	var m Member
	var a Allowance
	err := row.Scan(&m.ID, &m.Name, &m.Active, &m.LegacyManaged, &m.BaseLimit, &m.WeeklyLimit, &m.MonthlyLimit,
		&m.WeekUsed, &m.MonthUsed, &a.Base, &a.Project, &a.Weekly, &a.Monthly, &a.Wallet)
	if err == nil && m.LegacyManaged {
		m.LoginCode = loginCode(m.ID)
	}
	a.Active = m.Active
	if m.Active {
		m.Available = a.Available()
	}
	return m, a, err
}

func keyAllowed(ctx context.Context, tx *sql.Tx, id, userID, keyID int64) (bool, error) {
	var allowed bool
	err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM api_keys k
			JOIN groups g ON g.id = k.group_id
			JOIN research_workspaces w ON w.id = $1
			JOIN users owner ON owner.id = w.owner_id
			WHERE k.id = $2 AND k.user_id = $3 AND k.deleted_at IS NULL AND k.status = 'active'
				AND (k.expires_at IS NULL OR k.expires_at > NOW()) AND `+supportedGroups+` AND `+workspaceGroupAccess+`
		)
	`, id, keyID, userID).Scan(&allowed)
	return allowed, err
}

func (s *Store) Allowance(ctx context.Context, userID, keyID int64) (Allowance, error) {
	var out Allowance
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		id, err := memberWorkspace(ctx, tx, userID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInactive
		}
		if err != nil {
			return err
		}
		if keyID > 0 {
			ok, err := keyAllowed(ctx, tx, id, userID, keyID)
			if err != nil {
				return err
			}
			if !ok {
				return ErrGroup
			}
		}
		p := currentPeriods()
		if err := refreshGrants(ctx, tx, id, p); err != nil {
			return err
		}
		_, out, err = scanAllowance(tx.QueryRowContext(ctx, allowanceQuery, id, userID, p.monthAt, p.weekAt, p.month, p.day))
		if err == nil && !out.Active {
			return ErrInactive
		}
		return err
	})
	return out, err
}

// Take the workspace lock before the owner lock in both reserve and settle.
func lockOwnerWallet(ctx context.Context, tx *sql.Tx, workspaceID int64) (int64, error) {
	var ownerID int64
	err := tx.QueryRowContext(ctx, `
		SELECT owner.id FROM research_workspaces w
		JOIN users owner ON owner.id = w.owner_id
		WHERE w.id = $1 FOR UPDATE OF owner
	`, workspaceID).Scan(&ownerID)
	return ownerID, err
}

type reservations struct {
	member, wallet float64
}

// Apply only configured period limits. A week may span two calendar months.
func (a Allowance) limitMember(amount, heldWeek, heldMonth decimal.Decimal) decimal.Decimal {
	if a.Weekly.Valid {
		amount = decimal.Min(amount, decimal.NewFromFloat(a.Weekly.Float64).Sub(heldWeek))
	}
	if a.Monthly.Valid {
		amount = decimal.Min(amount, decimal.NewFromFloat(a.Monthly.Float64).Sub(heldMonth))
	}
	return decimal.Max(decimal.Zero, amount)
}

func (a Allowance) availableAfterReservations(pending reservations) decimal.Decimal {
	held := decimal.NewFromFloat(pending.member)
	member := decimal.NewFromFloat(a.Base).Add(decimal.NewFromFloat(a.Project)).Sub(held)
	wallet := decimal.NewFromFloat(a.Wallet).Sub(decimal.NewFromFloat(pending.wallet))
	return a.limitMember(decimal.Min(member, wallet), held, held)
}

func readReservations(ctx context.Context, tx *sql.Tx, ownerID, userID int64, excludedID string, now time.Time) (reservations, error) {
	var out reservations
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(r.amount) FILTER (WHERE m.user_id = $2),0),
			COALESCE(SUM(r.amount),0)
		FROM research_reservations r
		JOIN research_members m ON m.user_id = r.user_id AND m.legacy_managed
		JOIN research_workspaces w ON w.id = m.workspace_id
		WHERE w.owner_id = $1 AND r.id <> $3 AND r.expires_at > $4
	`, ownerID, userID, excludedID, now).Scan(&out.member, &out.wallet)
	return out, err
}

func (s *Store) ReserveInflightBalance(ctx context.Context, userID int64, requestID string, amount, _ float64, ttl time.Duration) (bool, float64, error) {
	var allowed bool
	var pending float64
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		id, err := memberWorkspace(ctx, tx, userID)
		if err != nil {
			return err
		}
		ownerID, err := lockOwnerWallet(ctx, tx, id)
		if err != nil {
			return err
		}
		p := currentPeriods()
		if err := refreshGrants(ctx, tx, id, p); err != nil {
			return err
		}
		_, allowance, err := scanAllowance(tx.QueryRowContext(ctx, allowanceQuery, id, userID, p.monthAt, p.weekAt, p.month, p.day))
		if err != nil {
			return err
		}
		if err := allowance.Check(); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM research_reservations WHERE user_id = $1 AND expires_at <= $2`, userID, p.now); err != nil {
			return err
		}
		holds, err := readReservations(ctx, tx, ownerID, userID, "", p.now)
		if err != nil {
			return err
		}
		if err := addProjectHoldsToLegacy(ctx, tx, ownerID, &holds); err != nil {
			return err
		}
		pending = holds.member
		estimate := decimal.NewFromFloat(amount).RoundCeil(8)
		if estimate.Add(decimal.NewFromFloat(holds.wallet)).GreaterThan(decimal.NewFromFloat(allowance.Wallet)) {
			return ErrWallet
		}
		if estimate.GreaterThan(allowance.availableAfterReservations(holds)) {
			return ErrBalance
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO research_reservations(id,user_id,amount,expires_at) VALUES ($1,$2,$3,$4)
		`, requestID, userID, estimate, p.now.Add(ttl))
		allowed = err == nil
		return err
	})
	return allowed, pending, err
}

func (s *Store) ReleaseInflightBalance(ctx context.Context, userID int64, requestID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM research_reservations WHERE user_id = $1 AND id = $2`, userID, requestID)
	return err
}

func (s *Store) RenewInflightBalance(ctx context.Context, userID int64, requestID string, ttl time.Duration) (bool, error) {
	now := time.Now()
	result, err := s.db.ExecContext(ctx, `UPDATE research_reservations SET expires_at = $3 WHERE user_id = $1 AND id = $2 AND expires_at > $4`, userID, requestID, now.Add(ttl), now)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

type Settlement struct {
	UserID              int64
	APIKeyID            int64
	Model               string
	RequestID           string
	ReservationID       string
	Amount              float64
	InputTokens         int
	OutputTokens        int
	CacheCreationTokens int
	CacheReadTokens     int
	ImageCount          int
}

// Settle applies the workspace debit in the existing idempotent billing transaction.
// A request's final cost may exceed its estimate. The site absorbs any unfunded remainder.
func Settle(ctx context.Context, tx *sql.Tx, charge Settlement) (int64, bool, error) {
	id, err := memberWorkspace(ctx, tx, charge.UserID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, ErrInactive
	}
	if err != nil {
		return 0, false, err
	}
	ownerID, err := lockOwnerWallet(ctx, tx, id)
	if err != nil {
		return 0, false, err
	}
	p := currentPeriods()
	if err := refreshGrants(ctx, tx, id, p); err != nil {
		return 0, false, err
	}
	_, allowance, err := scanAllowance(tx.QueryRowContext(ctx, allowanceQuery, id, charge.UserID, p.monthAt, p.weekAt, p.month, p.day))
	if err != nil {
		return 0, false, err
	}
	holds, err := readReservations(ctx, tx, ownerID, charge.UserID, charge.ReservationID, p.now)
	if err != nil {
		return 0, false, err
	}
	if err := addProjectHoldsToLegacy(ctx, tx, ownerID, &holds); err != nil {
		return 0, false, err
	}
	quoted := decimal.NewFromFloat(charge.Amount)
	debit := decimal.Min(quoted, allowance.availableAfterReservations(holds))
	if debit.IsPositive() {
		if _, err := tx.ExecContext(ctx, `UPDATE users SET balance = balance - $1, updated_at = NOW() WHERE id = $2`,
			debit, ownerID); err != nil {
			return 0, false, err
		}
	}
	base := decimal.Min(debit, decimal.NewFromFloat(allowance.Base))
	project := debit.Sub(base)
	if project.IsPositive() {
		_, err = tx.ExecContext(ctx, `
			WITH ranked AS (
				SELECT a.id, a.amount-a.spent-a.reclaimed AS available,
					COALESCE(sum(a.amount-a.spent-a.reclaimed) OVER (
						ORDER BY a.period_start,a.id ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING
					),0) AS earlier
				FROM research_grant_allocations a JOIN research_grant_rules r ON r.id = a.rule_id
				WHERE r.user_id=$1 AND r.workspace_id=$5 AND a.period_start BETWEEN $2::date AND $3::date
					AND NOT a.reclaim_pending AND a.amount>a.spent+a.reclaimed
			)
			UPDATE research_grant_allocations a SET spent = spent + least(r.available,$4::numeric-r.earlier)
			FROM ranked r WHERE a.id = r.id AND r.earlier < $4::numeric
		`, charge.UserID, p.month, p.day, project, id)
		if err != nil {
			return 0, false, err
		}
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO research_charges(
			workspace_id,user_id,api_key_id,model,request_id,base_charged,project_charged,quoted,created_at,
			input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,image_count
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
	`, id, charge.UserID, charge.APIKeyID, charge.Model, charge.RequestID, base, project, quoted, p.now,
		charge.InputTokens, charge.OutputTokens, charge.CacheCreationTokens, charge.CacheReadTokens, charge.ImageCount)
	if err != nil {
		return 0, false, err
	}
	if charge.ReservationID != "" {
		if _, err := tx.ExecContext(ctx, `DELETE FROM research_reservations WHERE user_id = $1 AND id = $2`,
			charge.UserID, charge.ReservationID); err != nil {
			return 0, false, err
		}
	}
	if !debit.IsPositive() {
		ownerID = 0
	}
	return ownerID, debit.Equal(quoted), nil
}

var ErrUnpriced = infraerrors.BadRequest("WORKSPACE_UNPRICED", "暂时无法预估该请求的额度")

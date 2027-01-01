package service

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/shopspring/decimal"
)

type GroupRebateService struct {
	db    *sql.DB
	cache *BillingCacheService
	auth  APIKeyAuthCacheInvalidator
}

type GroupRebateInput struct {
	GroupID  int64      `json:"group_id"`
	Percent  float64    `json:"percent"`
	StartsAt *time.Time `json:"starts_at"`
	EndsAt   time.Time  `json:"ends_at"`
}

type GroupRebateCampaign struct {
	ID        int64     `json:"id"`
	GroupID   int64     `json:"group_id"`
	GroupName string    `json:"group_name"`
	Percent   float64   `json:"percent"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	Status    string    `json:"status"`
	Wallets   int64     `json:"wallets"`
	Charged   float64   `json:"charged"`
	Expected  float64   `json:"expected"`
	Paid      float64   `json:"paid"`
	Skipped   int64     `json:"skipped"`
}

func NewGroupRebateService(db *sql.DB, cache *BillingCacheService, auth APIKeyAuthCacheInvalidator, wheel *TimingWheelService, cfg *config.Config) *GroupRebateService {
	s := &GroupRebateService{db: db, cache: cache, auth: auth}
	if wheel != nil && (cfg == nil || cfg.RunMode != config.RunModeSimple) {
		wheel.ScheduleRecurring("group-usage-rebates", 30*time.Second, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			if err := s.SettleDue(ctx); err != nil {
				logger.LegacyPrintf("service.group_rebate", "group rebate settlement will retry: %v", err)
			}
		})
	}
	return s
}

func (in GroupRebateInput) validate() error {
	if in.GroupID <= 0 || math.IsNaN(in.Percent) || in.Percent <= 0 || in.Percent > 100 || decimal.NewFromFloat(in.Percent).Exponent() < -2 {
		return infraerrors.BadRequest("INVALID_REBATE_RATE", "Select a group and a percentage from 0.01 to 100 with at most two decimals.")
	}
	if in.EndsAt.IsZero() || (in.StartsAt != nil && !in.EndsAt.After(*in.StartsAt)) {
		return infraerrors.BadRequest("INVALID_REBATE_TIME", "The end must be later than the start.")
	}
	return nil
}

// Create serializes schedule changes per group. The second statement gets a
// fresh READ COMMITTED snapshot after any other creator has committed.
func (s *GroupRebateService) Create(ctx context.Context, in GroupRebateInput) (int64, error) {
	if err := in.validate(); err != nil {
		return 0, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	var name string
	err = tx.QueryRowContext(ctx, `SELECT name FROM groups WHERE id=$1 AND deleted_at IS NULL AND status='active'
		AND subscription_type='standard' FOR UPDATE`, in.GroupID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, infraerrors.BadRequest("INVALID_REBATE_GROUP", "Select an active balance-billed group.")
	}
	if err != nil {
		return 0, err
	}
	var start, now time.Time
	err = tx.QueryRowContext(ctx, `SELECT COALESCE($1::timestamptz,statement_timestamp()), statement_timestamp()`, in.StartsAt).Scan(&start, &now)
	if err != nil {
		return 0, err
	}
	end := in.EndsAt.Truncate(time.Microsecond)
	if start.Before(now) || !end.After(start) {
		return 0, infraerrors.BadRequest("INVALID_REBATE_TIME", "Use a future start time or choose start now.")
	}
	var id int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO group_rebate_campaigns(group_id,group_name,percent,starts_at,ends_at)
		SELECT $1,$2,$3,$4,$5 WHERE NOT EXISTS (
			SELECT 1 FROM group_rebate_campaigns WHERE group_id=$1 AND canceled_at IS NULL AND starts_at<$5 AND ends_at>$4
		) RETURNING id`, in.GroupID, name, in.Percent, start, end).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, infraerrors.Conflict("REBATE_OVERLAP", "This group already has a campaign during that period.")
	}
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func (s *GroupRebateService) Cancel(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE group_rebate_campaigns SET canceled_at=statement_timestamp()
		WHERE id=$1 AND canceled_at IS NULL AND starts_at>statement_timestamp()`, id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return infraerrors.Conflict("REBATE_NOT_SCHEDULED", "Only scheduled campaigns can be canceled.")
	}
	return nil
}

func (s *GroupRebateService) List(ctx context.Context) ([]GroupRebateCampaign, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT c.id,c.group_id,c.group_name,c.percent,c.starts_at,c.ends_at,
			CASE WHEN c.canceled_at IS NOT NULL THEN 'canceled'
			     WHEN c.settled_at IS NOT NULL THEN 'settled'
			     WHEN c.ends_at<=statement_timestamp() THEN 'settling'
			     WHEN c.starts_at>statement_timestamp() THEN 'scheduled' ELSE 'active' END,
			count(t.user_id),COALESCE(sum(t.charged),0),COALESCE(sum(round(t.charged*c.percent/100,8)),0),
			COALESCE(sum(t.paid),0),count(*) FILTER (WHERE t.skipped)
		FROM group_rebate_campaigns c LEFT JOIN group_rebate_totals t ON t.campaign_id=c.id
		GROUP BY c.id ORDER BY (c.settled_at IS NULL AND c.canceled_at IS NULL) DESC,c.starts_at DESC,c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	items := make([]GroupRebateCampaign, 0)
	for rows.Next() {
		var item GroupRebateCampaign
		if err := rows.Scan(&item.ID, &item.GroupID, &item.GroupName, &item.Percent, &item.StartsAt, &item.EndsAt, &item.Status, &item.Wallets, &item.Charged, &item.Expected, &item.Paid, &item.Skipped); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// Seal separately so no payout holds a campaign lock while waiting on a
// wallet involved in the last in-flight charge. A restart resumes sealed rows.
func (s *GroupRebateService) SettleDue(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE group_rebate_campaigns SET sealed_at=statement_timestamp()
		WHERE ends_at<=statement_timestamp() AND canceled_at IS NULL AND sealed_at IS NULL`); err != nil {
		return err
	}
	for i := 0; i < 25; i++ {
		more, err := s.payBatch(ctx)
		if err != nil || !more {
			return err
		}
	}
	return nil
}

func (s *GroupRebateService) payBatch(ctx context.Context) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM group_rebate_campaigns
		WHERE sealed_at IS NOT NULL AND settled_at IS NULL AND canceled_at IS NULL
		ORDER BY ends_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	// One rounded credit per wallet, never per request. Lock wallets in the
	// same order as project settlement. Do not classify a rebate as a top-up.
	rows, err := tx.QueryContext(ctx, `
		WITH recipients AS MATERIALIZED (
			SELECT t.user_id,round(t.charged*c.percent/100,8) AS amount
			FROM group_rebate_totals t JOIN group_rebate_campaigns c ON c.id=t.campaign_id
			WHERE t.campaign_id=$1 AND t.processed_at IS NULL ORDER BY t.user_id LIMIT 100
		), locked AS MATERIALIZED (
			SELECT u.id,r.amount FROM users u JOIN recipients r ON r.user_id=u.id
			WHERE u.deleted_at IS NULL ORDER BY u.id FOR UPDATE OF u
		), credited AS (
			UPDATE users u SET balance=u.balance+l.amount,updated_at=now()
			FROM locked l WHERE u.id=l.id AND l.amount>0 RETURNING u.id,l.amount
		), history AS (
			INSERT INTO redeem_codes(code,type,value,status,used_by,used_at,notes,created_at)
			SELECT replace(gen_random_uuid()::text,'-',''),'group_rebate',p.amount,'used',p.id,now(),
				c.group_name || ' · ' || c.percent::text || '% · #' || c.id::text,now()
			FROM credited p CROSS JOIN group_rebate_campaigns c WHERE c.id=$1
			RETURNING used_by
		)
		UPDATE group_rebate_totals t SET processed_at=now(),paid=COALESCE(p.amount,0),
			skipped=(p.id IS NULL AND r.amount>0)
		FROM recipients r LEFT JOIN credited p ON p.id=r.user_id
		WHERE t.campaign_id=$1 AND t.user_id=r.user_id RETURNING t.user_id,t.paid>0`, id)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	var credited []int64
	for rows.Next() {
		var uid int64
		var paid bool
		if err := rows.Scan(&uid, &paid); err != nil {
			return false, err
		}
		if paid {
			credited = append(credited, uid)
		}
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE group_rebate_campaigns SET settled_at=now() WHERE id=$1
		AND NOT EXISTS (SELECT 1 FROM group_rebate_totals WHERE campaign_id=$1 AND processed_at IS NULL)`, id); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	for _, uid := range credited {
		if s.cache != nil {
			_ = s.cache.InvalidateUserBalance(ctx, uid)
		}
		if s.auth != nil {
			s.auth.InvalidateAuthCacheByUserID(ctx, uid)
		}
	}
	return true, nil
}

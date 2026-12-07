package workspace

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"math"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var (
	ErrNotFound = infraerrors.NotFound("WORKSPACE_NOT_FOUND", "项目组或组内资源不存在")
	ErrBudget   = infraerrors.Conflict("WORKSPACE_BUDGET_EXCEEDED", "额度超出可分配预算")
	ErrWeekly   = infraerrors.TooManyRequests("WORKSPACE_WEEKLY_LIMIT", "成员已达到本周限额")
	ErrMonthly  = infraerrors.TooManyRequests("WORKSPACE_MONTHLY_LIMIT", "成员已达到本月限额")
	ErrWallet   = infraerrors.TooManyRequests("WORKSPACE_OWNER_BALANCE", "项目组负责人余额不足，请先充值")
	ErrBalance  = infraerrors.TooManyRequests("WORKSPACE_BALANCE", "成员可用额度不足")
	ErrPool     = infraerrors.TooManyRequests("WORKSPACE_POOL_EXHAUSTED", "项目组本月预算已用完")
	ErrInactive = infraerrors.Forbidden("WORKSPACE_MEMBER_INACTIVE", "项目组成员或项目密钥已停用")
	ErrGroup    = infraerrors.Forbidden("WORKSPACE_GROUP", "该项目组无法使用这个模型分组")
)

const emailSuffix = "@research-workspace.invalid"

func IsMemberEmail(email string) bool {
	return strings.HasSuffix(email, emailSuffix)
}

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

type Workspace struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	MonthlyBudget float64 `json:"monthly_budget"`
	ProjectBudget float64 `json:"project_budget"`
}

type AdminWorkspace struct {
	Workspace
	OwnerID    int64  `json:"owner_id"`
	OwnerEmail string `json:"owner_email"`
}

type CreateInput struct {
	OwnerEmail    string  `json:"owner_email" binding:"required,email,max=255"`
	Name          string  `json:"name" binding:"required,max=80"`
	MonthlyBudget float64 `json:"monthly_budget" binding:"gt=0,lte=1000000"`
	ProjectBudget float64 `json:"project_budget" binding:"gte=0"`
	GroupIDs      []int64 `json:"group_ids" binding:"max=30,dive,gt=0"`
}

type Group struct {
	ID                    int64   `json:"id"`
	Name                  string  `json:"name"`
	Platform              string  `json:"platform"`
	Images                bool    `json:"images"`
	RateMultiplier        float64 `json:"rate_multiplier"`
	DefaultRateMultiplier float64 `json:"default_rate_multiplier"`
}

type MemberInput struct {
	Name         string  `json:"name" binding:"required,max=60"`
	BaseLimit    float64 `json:"base_limit" binding:"gte=0,lte=1000000"`
	WeeklyLimit  float64 `json:"weekly_limit" binding:"gte=0,lte=1000000"`
	MonthlyLimit float64 `json:"monthly_limit" binding:"gte=0,lte=1000000"`
}

type Member struct {
	ID int64 `json:"id"`
	MemberInput
	LegacyManaged             bool    `json:"legacy_managed"`
	LoginCode                 string  `json:"login_code"`
	Active                    bool    `json:"active"`
	WeekUsed                  float64 `json:"week_used"`
	MonthUsed                 float64 `json:"month_used"`
	Available                 float64 `json:"available"`
	WeekTokens                int64   `json:"week_tokens"`
	MonthTokens               int64   `json:"month_tokens"`
	MonthRequests             int64   `json:"month_requests"`
	WeekMissingTokenRequests  int64   `json:"week_missing_token_requests"`
	MonthMissingTokenRequests int64   `json:"month_missing_token_requests"`
}

type Allowance struct {
	Base    float64
	Project float64
	Weekly  float64
	Monthly float64
	Pool    float64
	Wallet  float64
	Active  bool
}

func (a Allowance) Available() float64 {
	available, _ := a.availableAfterReservations(reservations{}).Float64()
	return available
}

func (a Allowance) Check() error {
	switch {
	case !a.Active:
		return ErrInactive
	case a.Wallet <= 0:
		return ErrWallet
	case a.Pool <= 0:
		return ErrPool
	case a.Weekly <= 0:
		return ErrWeekly
	case a.Monthly <= 0:
		return ErrMonthly
	case a.Base+a.Project <= 0:
		return ErrBalance
	default:
		return nil
	}
}

type GrantInput struct {
	UserID   int64   `json:"user_id" binding:"gt=0"`
	Amount   float64 `json:"amount" binding:"gte=0.01,lte=1000000"`
	Schedule string  `json:"schedule" binding:"required,oneof=once weekly monthly"`
	Note     string  `json:"note" binding:"max=120"`
}

type Grant struct {
	ID          int64   `json:"id"`
	RuleID      int64   `json:"rule_id"`
	UserID      int64   `json:"user_id"`
	Member      string  `json:"member"`
	Schedule    string  `json:"schedule"`
	Note        string  `json:"note"`
	PeriodStart string  `json:"period_start"`
	Amount      float64 `json:"amount"`
	Available   float64 `json:"available"`
	Issued      bool    `json:"issued"`
	Cancelled   bool    `json:"cancelled"`
}

type Overview struct {
	Workspace
	Month                     string   `json:"month"`
	Used                      float64  `json:"used"`
	OwnerBalance              float64  `json:"owner_balance"`
	Remaining                 float64  `json:"remaining"`
	BaseUnallocated           float64  `json:"base_unallocated"`
	ProjectUnallocated        float64  `json:"project_unallocated"`
	MonthTokens               int64    `json:"month_tokens"`
	MonthRequests             int64    `json:"month_requests"`
	MonthMissingTokenRequests int64    `json:"month_missing_token_requests"`
	Members                   []Member `json:"members"`
	Groups                    []Group  `json:"groups"`
	Grants                    []Grant  `json:"grants"`
}

type Charge struct {
	ID                  int64     `json:"id"`
	UserID              int64     `json:"user_id"`
	Member              string    `json:"member"`
	Model               string    `json:"model"`
	KeyName             string    `json:"key_name"`
	RequestID           string    `json:"request_id"`
	Amount              float64   `json:"amount"`
	CreatedAt           time.Time `json:"created_at"`
	InputTokens         *int64    `json:"input_tokens"`
	OutputTokens        *int64    `json:"output_tokens"`
	CacheCreationTokens *int64    `json:"cache_creation_tokens"`
	CacheReadTokens     *int64    `json:"cache_read_tokens"`
	TotalTokens         *int64    `json:"total_tokens"`
	ImageCount          *int64    `json:"image_count"`
}

type Key struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	GroupID int64  `json:"group_id"`
	Status  string `json:"status"`
	Key     string `json:"key,omitempty"`
}

type periods struct {
	now     time.Time
	day     string
	month   string
	monthAt time.Time
	weekAt  time.Time
}

var cnTime = time.FixedZone("Asia/Shanghai", 8*60*60)

func currentPeriods() periods {
	now := time.Now().In(cnTime)
	date := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, cnTime)
	month := date.AddDate(0, 0, 1-date.Day())
	week := date.AddDate(0, 0, -(int(date.Weekday())+6)%7)
	return periods{now: now, day: date.Format(time.DateOnly), month: month.Format(time.DateOnly), monthAt: month, weekAt: week}
}

func (s *Store) mutate(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type workspaceRowsQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

type queryer interface {
	workspaceRowsQueryer
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func owned(ctx context.Context, q queryer, ownerID, id int64, lock bool) (Workspace, error) {
	var out Workspace
	query := `SELECT id, name, monthly_budget, project_budget FROM research_workspaces WHERE id = $1 AND owner_id = $2 AND deleted_at IS NULL`
	if lock {
		query += ` FOR UPDATE`
	}
	err := q.QueryRowContext(ctx, query, id, ownerID).Scan(&out.ID, &out.Name, &out.MonthlyBudget, &out.ProjectBudget)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return out, err
}

func (s *Store) List(ctx context.Context, ownerID int64) ([]Workspace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, monthly_budget, project_budget FROM research_workspaces WHERE owner_id = $1 AND deleted_at IS NULL ORDER BY id`, ownerID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Workspace{}
	for rows.Next() {
		var item Workspace
		if err := rows.Scan(&item.ID, &item.Name, &item.MonthlyBudget, &item.ProjectBudget); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) ListAll(ctx context.Context) ([]AdminWorkspace, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT w.id, w.name, w.monthly_budget, w.project_budget, w.owner_id, u.email
		FROM research_workspaces w JOIN users u ON u.id = w.owner_id
		WHERE w.deleted_at IS NULL ORDER BY w.id
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []AdminWorkspace{}
	for rows.Next() {
		var item AdminWorkspace
		if err := rows.Scan(&item.ID, &item.Name, &item.MonthlyBudget, &item.ProjectBudget, &item.OwnerID, &item.OwnerEmail); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) OwnerID(ctx context.Context, id int64) (int64, error) {
	var ownerID int64
	err := s.db.QueryRowContext(ctx, `SELECT owner_id FROM research_workspaces WHERE id = $1 AND deleted_at IS NULL`, id).Scan(&ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return ownerID, err
}

func (s *Store) Delete(ctx context.Context, id int64) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE research_workspaces SET deleted_at = NOW() WHERE id = $1 AND deleted_at IS NULL`, id)
		if err := requireChanged(result, err); err != nil {
			return err
		}
		// The workspace lock serializes deletion with owner mutations and reservations.
		// Keep the membership and billing records so accepted requests can still settle.
		if _, err := tx.ExecContext(ctx, `
			UPDATE research_members SET active=FALSE,
				deleted_at=CASE WHEN legacy_managed THEN deleted_at ELSE COALESCE(deleted_at,now()) END
			WHERE workspace_id=$1
		`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE api_keys SET status='disabled',updated_at=now()
			WHERE project_workspace_id=$1 AND deleted_at IS NULL
		`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE research_project_invitations SET revoked_at=now()
			WHERE workspace_id=$1 AND accepted_at IS NULL AND revoked_at IS NULL
		`, id); err != nil {
			return err
		}
		if err := softDeleteMemberAccounts(ctx, tx, id, 0); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE research_member_credentials c SET invite_digest = NULL, invite_expires_at = NULL
			FROM research_members m WHERE c.user_id = m.user_id AND m.workspace_id = $1 AND m.legacy_managed
		`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			DELETE FROM research_member_sessions s USING research_members m
			WHERE s.user_id = m.user_id AND m.workspace_id = $1 AND m.legacy_managed
		`, id)
		return err
	})
}

const supportedGroups = `g.deleted_at IS NULL AND g.status = 'active' AND g.subscription_type = 'standard'`

// Match User.CanBindGroup for the owner. An explicit workspace list can further
// restrict the owner's group permissions. An empty list follows them dynamically.
const workspaceGroupAccess = `owner.deleted_at IS NULL AND owner.status = 'active'
	AND (
		(NOT g.is_exclusive AND NOT owner.restrict_public_groups) OR EXISTS (
			SELECT 1 FROM user_allowed_groups ag WHERE ag.user_id = owner.id AND ag.group_id = g.id
		)
	)
	AND (
		NOT EXISTS (SELECT 1 FROM research_workspace_groups wg WHERE wg.workspace_id = w.id) OR EXISTS (
			SELECT 1 FROM research_workspace_groups wg WHERE wg.workspace_id = w.id AND wg.group_id = g.id
		)
	)`

func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	return listGroups(ctx, s.db, 0)
}

func listGroups(ctx context.Context, q workspaceRowsQueryer, id int64) ([]Group, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT g.id, g.name, g.platform, g.allow_image_generation,
			COALESCE(wr.rate_multiplier,g.rate_multiplier),g.rate_multiplier
		FROM groups g
		LEFT JOIN research_workspace_group_rates wr ON wr.group_id=g.id AND wr.workspace_id=$1
		WHERE `+supportedGroups+` AND ($1 = 0 OR EXISTS(
			SELECT 1 FROM research_workspaces w JOIN users owner ON owner.id = w.owner_id
			WHERE w.id = $1 AND `+workspaceGroupAccess+`
		)) ORDER BY g.name, g.id
	`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Group{}
	for rows.Next() {
		var item Group
		if err := rows.Scan(&item.ID, &item.Name, &item.Platform, &item.Images, &item.RateMultiplier, &item.DefaultRateMultiplier); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func cents(amount float64) float64 {
	return math.Round(amount*100) / 100
}

func (s *Store) Create(ctx context.Context, in CreateInput) (Workspace, error) {
	out := Workspace{Name: strings.TrimSpace(in.Name), MonthlyBudget: cents(in.MonthlyBudget), ProjectBudget: cents(in.ProjectBudget)}
	if out.Name == "" || out.MonthlyBudget <= 0 || out.ProjectBudget > out.MonthlyBudget {
		return Workspace{}, infraerrors.BadRequest("WORKSPACE_INPUT", "请输入名称，项目预算不得超过月预算")
	}
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		var owner int64
		err := tx.QueryRowContext(ctx, `
			SELECT id FROM users WHERE lower(email) = lower($1) AND deleted_at IS NULL AND status = 'active'
				AND NOT EXISTS (SELECT 1 FROM research_members WHERE user_id = users.id AND legacy_managed)
			ORDER BY id LIMIT 1
		`, strings.TrimSpace(in.OwnerEmail)).Scan(&owner)
		if errors.Is(err, sql.ErrNoRows) {
			return infraerrors.BadRequest("WORKSPACE_OWNER", "未找到可作为主账号的站点用户")
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `
			INSERT INTO research_workspaces(owner_id,name,monthly_budget,project_budget)
			VALUES ($1,$2,$3,$4) RETURNING id
		`, owner, out.Name, out.MonthlyBudget, out.ProjectBudget).Scan(&out.ID); err != nil {
			return err
		}
		for _, groupID := range in.GroupIDs {
			if _, err := bindGroup(ctx, tx, out.ID, groupID); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

func bindGroup(ctx context.Context, tx *sql.Tx, id, groupID int64) (int64, error) {
	var found int64
	err := tx.QueryRowContext(ctx, `
		SELECT g.id FROM groups g WHERE g.id = $1 AND `+supportedGroups+` FOR SHARE
	`, groupID).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrGroup
	}
	if err != nil {
		return 0, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO research_workspace_groups(workspace_id,group_id) VALUES ($1,$2) ON CONFLICT DO NOTHING
	`, id, found)
	return found, err
}

func randomToken() (string, error) {
	var binary [32]byte
	if _, err := rand.Read(binary[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(binary[:]), nil
}

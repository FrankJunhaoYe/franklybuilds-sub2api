package workspace

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

func (s *Store) SaveMember(ctx context.Context, ownerID, id, userID int64, in MemberInput) (int64, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return 0, infraerrors.BadRequest("WORKSPACE_MEMBER_NAME", "请输入成员名称")
	}
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		w, err := owned(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		var duplicate bool
		var baseCommitted, usedBase float64
		err = tx.QueryRowContext(ctx, `
			SELECT EXISTS(SELECT 1 FROM research_members WHERE workspace_id=$1 AND name=$2 AND user_id <> $3 AND deleted_at IS NULL),
				COALESCE((SELECT SUM(base_limit) FROM research_members WHERE workspace_id=$1 AND user_id <> $3 AND deleted_at IS NULL),0)
					+ COALESCE((SELECT SUM(c.base_charged) FROM research_charges c JOIN research_members m USING(workspace_id,user_id)
						WHERE c.workspace_id=$1 AND c.created_at >= $4 AND m.deleted_at IS NOT NULL),0)
					+ COALESCE((SELECT SUM(p.base_amount) FROM project_reservations p JOIN research_members m USING(workspace_id,user_id)
						WHERE p.workspace_id=$1 AND p.accepted_at >= $4 AND p.expires_at > clock_timestamp()
							AND m.deleted_at IS NOT NULL),0),
				COALESCE((SELECT SUM(base_charged) FROM research_charges WHERE workspace_id=$1 AND user_id=$3 AND created_at >= $4),0)
					+ COALESCE((SELECT SUM(base_amount) FROM project_reservations
						WHERE workspace_id=$1 AND user_id=$3 AND accepted_at >= $4 AND expires_at > clock_timestamp()),0)
		`, id, in.Name, userID, currentPeriods().monthAt).Scan(&duplicate, &baseCommitted, &usedBase)
		if err != nil {
			return err
		}
		if duplicate {
			return infraerrors.Conflict("WORKSPACE_MEMBER_NAME", "组内已有同名成员")
		}
		in.BaseLimit = cents(in.BaseLimit)
		if in.BaseLimit < usedBase || cents(baseCommitted+in.BaseLimit) > cents(w.MonthlyBudget-w.ProjectBudget) {
			return ErrBudget
		}
		in.WeeklyLimit, in.MonthlyLimit = cents(in.WeeklyLimit), cents(in.MonthlyLimit)
		if userID > 0 {
			result, err := tx.ExecContext(ctx, `
				UPDATE research_members SET name=$3,base_limit=$4,weekly_limit=$5,monthly_limit=$6
				WHERE workspace_id=$1 AND user_id=$2 AND deleted_at IS NULL
			`, id, userID, in.Name, in.BaseLimit, in.WeeklyLimit, in.MonthlyLimit)
			return requireChanged(result, err)
		}
		token, err := randomToken()
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `
			WITH member_id AS (
				SELECT nextval(pg_get_serial_sequence('users','id')) AS id
			), identity AS (
				SELECT id, 'rw-' || id || $1::text AS email FROM member_id
			)
			INSERT INTO users(id,email,password_hash,username,role,concurrency,restrict_public_groups,balance_notify_enabled)
			SELECT id,
				CASE WHEN EXISTS (SELECT 1 FROM users WHERE email=identity.email AND deleted_at IS NULL)
					THEN $3 ELSE email END,
				'!', $2, 'user', 50, TRUE, FALSE
			FROM identity RETURNING id
		`, emailSuffix, in.Name, token+emailSuffix).Scan(&userID)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO research_members(workspace_id,user_id,name,base_limit,weekly_limit,monthly_limit)
			VALUES ($1,$2,$3,$4,$5,$6)
		`, id, userID, in.Name, in.BaseLimit, in.WeeklyLimit, in.MonthlyLimit)
		return err
	})
	return userID, err
}

func (s *Store) SetActive(ctx context.Context, ownerID, id, userID int64, active bool) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, id, true); err != nil {
			return err
		}
		var legacy bool
		err := tx.QueryRowContext(ctx, `
			UPDATE research_members SET active=$3 WHERE workspace_id=$1 AND user_id=$2 AND deleted_at IS NULL
			RETURNING legacy_managed
		`, id, userID, active).Scan(&legacy)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || active || !legacy {
			return err
		}
		return clearMemberAccess(ctx, tx, userID)
	})
}

func clearMemberAccess(ctx context.Context, tx *sql.Tx, userID int64) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE research_member_credentials SET invite_digest = NULL, invite_expires_at = NULL WHERE user_id = $1
	`, userID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM research_member_sessions WHERE user_id = $1`, userID)
	return err
}

// A zero user ID retires every member account in the workspace.
func softDeleteMemberAccounts(ctx context.Context, tx *sql.Tx, workspaceID, userID int64) error {
	token, err := randomToken()
	if err != nil {
		return err
	}
	// Ordinary session versions derive from the email and password hash. The
	// unusable replacement also invalidates sessions issued before deletion.
	_, err = tx.ExecContext(ctx, `
		UPDATE users AS u
		SET status = 'disabled', deleted_at = NOW(), updated_at = NOW(), password_hash = $3
		FROM research_members AS m
		WHERE u.id = m.user_id AND m.workspace_id = $1 AND ($2::bigint = 0 OR m.user_id = $2)
			AND m.legacy_managed AND u.deleted_at IS NULL
	`, workspaceID, userID, "!"+token)
	return err
}

func (s *Store) DeleteMember(ctx context.Context, ownerID, id, userID int64) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, id, true); err != nil {
			return err
		}
		return removeMember(ctx, tx, id, userID)
	})
}

// Caller locks the workspace before editing membership and assignments.
func removeMember(ctx context.Context, tx *sql.Tx, id, userID int64) error {
	var legacy bool
	err := tx.QueryRowContext(ctx, `
		UPDATE research_members SET active=FALSE, deleted_at=NOW()
		WHERE workspace_id=$1 AND user_id=$2 AND deleted_at IS NULL
		RETURNING legacy_managed
	`, id, userID).Scan(&legacy)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if legacy {
		if err := clearMemberAccess(ctx, tx, userID); err != nil {
			return err
		}
		if err := softDeleteMemberAccounts(ctx, tx, id, userID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE api_keys SET status='disabled', updated_at=NOW()
		WHERE user_id=$1 AND deleted_at IS NULL AND ($3 OR project_workspace_id=$2)
	`, userID, id, legacy); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE research_grant_rules SET cancelled=TRUE WHERE workspace_id=$1 AND user_id=$2 AND NOT cancelled
	`, id, userID); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE research_grant_allocations a
		SET reclaimed=greatest(a.reclaimed,a.amount-a.spent-(`+projectAllocationHolds+`)),reclaim_pending=TRUE
		FROM research_grant_rules r
		WHERE r.id=a.rule_id AND r.workspace_id=$1 AND r.user_id=$2
			AND a.period_start >= $3::date AND a.amount > a.spent+a.reclaimed
	`, id, userID, currentPeriods().month)
	return err
}

func (s *Store) Keys(ctx context.Context, ownerID, id, userID int64) ([]Key, error) {
	if _, err := owned(ctx, s.db, ownerID, id, false); err != nil {
		return nil, err
	}
	return listMemberKeys(ctx, s.db, id, userID)
}

func listMemberKeys(ctx context.Context, q queryer, id, userID int64) ([]Key, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT k.id,k.name,k.group_id,k.status FROM api_keys k JOIN research_members m ON m.user_id=k.user_id
		WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.legacy_managed
			AND k.deleted_at IS NULL AND k.group_id IS NOT NULL ORDER BY k.id DESC
	`, id, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Key{}
	for rows.Next() {
		var key Key
		if err := rows.Scan(&key.ID, &key.Name, &key.GroupID, &key.Status); err != nil {
			return nil, err
		}
		out = append(out, key)
	}
	return out, rows.Err()
}

func (s *Store) IssueKey(ctx context.Context, ownerID, id, userID, groupID int64, name string) (Key, error) {
	var out Key
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, id, true); err != nil {
			return err
		}
		var err error
		out, err = issueMemberKey(ctx, tx, id, userID, groupID, name)
		return err
	})
	if err != nil {
		return Key{}, err
	}
	return out, nil
}

func issueMemberKey(ctx context.Context, tx *sql.Tx, id, userID, groupID int64, name string) (Key, error) {
	out := Key{GroupID: groupID, Name: strings.TrimSpace(name), Status: "active"}
	if out.Name == "" {
		return Key{}, infraerrors.BadRequest("WORKSPACE_KEY_NAME", "请输入密钥名称")
	}
	token, err := randomToken()
	if err != nil {
		return Key{}, err
	}
	out.Key = "sk-rw-" + token
	err = tx.QueryRowContext(ctx, `
			INSERT INTO api_keys(user_id,key,name,group_id)
			SELECT m.user_id,$4,$5,g.id
			FROM research_members m JOIN research_workspaces w ON w.id = m.workspace_id
			JOIN users owner ON owner.id = w.owner_id
			JOIN groups g ON g.id = $3
			WHERE m.workspace_id=$1 AND m.user_id=$2 AND m.active AND m.legacy_managed
				AND `+supportedGroups+` AND `+workspaceGroupAccess+`
			RETURNING id
	`, id, userID, groupID, out.Key, out.Name).Scan(&out.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	if err != nil {
		return Key{}, err
	}
	return out, nil
}

func (s *Store) RevokeKey(ctx context.Context, ownerID, id, userID, keyID int64) (string, error) {
	var key string
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, id, true); err != nil {
			return err
		}
		err := tx.QueryRowContext(ctx, `
			UPDATE api_keys k SET status='disabled', updated_at=NOW()
			FROM research_members m WHERE k.id=$3 AND k.user_id=m.user_id AND m.workspace_id=$1 AND m.user_id=$2
				AND m.legacy_managed AND k.deleted_at IS NULL
			RETURNING k.key
		`, id, userID, keyID).Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	})
	return key, err
}

func (s *Store) Overview(ctx context.Context, ownerID, id int64) (Overview, error) {
	out := Overview{Members: []Member{}, Grants: []Grant{}}
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		w, err := owned(ctx, tx, ownerID, id, true)
		if err != nil {
			return err
		}
		p := currentPeriods()
		out.Workspace, out.Month = w, p.month[:7]
		if err := refreshGrants(ctx, tx, id, p); err != nil {
			return err
		}
		committed, err := projectCommitted(ctx, tx, id, p)
		if err != nil {
			return err
		}
		out.ProjectUnallocated = cents(w.ProjectBudget - committed)
		var baseCommitted float64
		err = tx.QueryRowContext(ctx, `
			SELECT COALESCE(SUM(c.base_charged+c.project_charged),0),
				COALESCE(SUM(c.base_charged) FILTER (WHERE m.deleted_at IS NOT NULL),0)
				+ COALESCE((SELECT SUM(p.base_amount) FROM project_reservations p JOIN research_members a USING(workspace_id,user_id)
					WHERE p.workspace_id=$1 AND p.accepted_at >= $2 AND p.expires_at > clock_timestamp()
						AND a.deleted_at IS NOT NULL),0)
			FROM research_charges c JOIN research_members m USING(workspace_id,user_id)
			WHERE c.workspace_id=$1 AND c.created_at >= $2
		`, id, p.monthAt).Scan(&out.Used, &baseCommitted)
		if err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, `SELECT balance FROM users WHERE id = $1`, ownerID).Scan(&out.OwnerBalance); err != nil {
			return err
		}
		out.Remaining = max(0, min(w.MonthlyBudget-out.Used, out.OwnerBalance))
		out.Groups, err = listGroups(ctx, tx, id)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, allowanceQuery+` AND m.deleted_at IS NULL ORDER BY m.user_id`, id, 0, p.monthAt, p.weekAt, p.month, p.day)
		if err != nil {
			return err
		}
		for rows.Next() {
			m, _, err := scanAllowance(rows)
			if err != nil {
				_ = rows.Close()
				return err
			}
			out.Members = append(out.Members, m)
			baseCommitted += m.BaseLimit
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		out.BaseUnallocated = cents(w.MonthlyBudget - w.ProjectBudget - baseCommitted)
		if err := readOverviewUsage(ctx, tx, id, p, &out); err != nil {
			return err
		}
		out.Grants, err = grantsForMonth(ctx, tx, id, p)
		return err
	})
	return out, err
}

func readOverviewUsage(ctx context.Context, tx *sql.Tx, workspaceID int64, p periods, out *Overview) error {
	totals, err := readMemberUsageTotals(ctx, tx, workspaceID, 0, p)
	if err != nil {
		return err
	}
	members := make(map[int64]*Member, len(out.Members))
	for i := range out.Members {
		member := &out.Members[i]
		members[member.ID] = member
	}
	for _, usage := range totals {
		out.MonthTokens += usage.MonthTokens
		out.MonthRequests += usage.MonthRequests
		out.MonthMissingTokenRequests += usage.MonthMissingTokenRequests
		if member := members[usage.ID]; member != nil {
			member.applyUsageTotals(usage)
		}
	}
	return nil
}

func (m *Member) applyUsageTotals(usage Member) {
	m.WeekTokens = usage.WeekTokens
	m.MonthTokens = usage.MonthTokens
	m.MonthRequests = usage.MonthRequests
	m.WeekMissingTokenRequests = usage.WeekMissingTokenRequests
	m.MonthMissingTokenRequests = usage.MonthMissingTokenRequests
}

func readMemberUsageTotals(ctx context.Context, q queryer, workspaceID, userID int64, p periods) ([]Member, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT user_id,
			COALESCE(SUM(total_tokens) FILTER (WHERE created_at >= $2), 0),
			COALESCE(SUM(total_tokens) FILTER (WHERE created_at >= $3), 0),
			COUNT(*) FILTER (WHERE created_at >= $2),
			COUNT(*) FILTER (WHERE created_at >= $2 AND total_tokens IS NULL),
			COUNT(*) FILTER (WHERE created_at >= $3 AND total_tokens IS NULL)
		FROM research_charges
		WHERE workspace_id = $1 AND created_at >= least($2, $3) AND ($4 = 0 OR user_id = $4)
			AND base_charged+project_charged>0
		GROUP BY user_id
	`, workspaceID, p.monthAt, p.weekAt, userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var totals []Member
	for rows.Next() {
		var usage Member
		if err := rows.Scan(&usage.ID, &usage.MonthTokens, &usage.WeekTokens, &usage.MonthRequests,
			&usage.MonthMissingTokenRequests, &usage.WeekMissingTokenRequests); err != nil {
			return nil, err
		}
		totals = append(totals, usage)
	}
	return totals, rows.Err()
}

func grantsForMonth(ctx context.Context, tx *sql.Tx, id int64, p periods) ([]Grant, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id,r.id,m.user_id,m.name,r.schedule,r.note,a.period_start::text,
			a.amount,a.amount-a.spent-a.reclaimed,a.period_start <= $3::date,r.cancelled
		FROM research_grant_allocations a JOIN research_grant_rules r ON r.id=a.rule_id
		JOIN research_members m USING(workspace_id,user_id)
		WHERE r.workspace_id=$1 AND a.period_start >= $2::date AND a.period_start < $2::date + INTERVAL '1 month'
		ORDER BY a.period_start DESC,a.id DESC
	`, id, p.month, p.day)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Grant{}
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.ID, &g.RuleID, &g.UserID, &g.Member, &g.Schedule, &g.Note, &g.PeriodStart, &g.Amount, &g.Available, &g.Issued, &g.Cancelled); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (s *Store) Usage(ctx context.Context, ownerID, id, userID, beforeID int64, model string) ([]Charge, error) {
	if _, err := owned(ctx, s.db, ownerID, id, false); err != nil {
		return nil, err
	}
	return readCharges(ctx, s.db, id, userID, beforeID, model)
}

func readCharges(ctx context.Context, q queryer, id, userID, beforeID int64, model string) ([]Charge, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT c.id,c.user_id,m.name,c.model,COALESCE(k.name,''),c.request_id,c.base_charged+c.project_charged,c.created_at,
			c.input_tokens,c.output_tokens,c.cache_creation_tokens,c.cache_read_tokens,c.total_tokens,c.image_count
		FROM research_charges c JOIN research_members m USING(workspace_id,user_id)
		LEFT JOIN api_keys k ON k.id=c.api_key_id
		WHERE c.workspace_id=$1 AND ($2=0 OR c.user_id=$2) AND ($3=0 OR c.id<$3)
			AND c.base_charged+c.project_charged>0
			AND ($4='' OR position(lower($4) in lower(c.model))>0)
		ORDER BY c.id DESC LIMIT 50
	`, id, userID, beforeID, strings.TrimSpace(model))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []Charge{}
	for rows.Next() {
		var c Charge
		if err := rows.Scan(&c.ID, &c.UserID, &c.Member, &c.Model, &c.KeyName, &c.RequestID, &c.Amount, &c.CreatedAt,
			&c.InputTokens, &c.OutputTokens, &c.CacheCreationTokens, &c.CacheReadTokens, &c.TotalTokens, &c.ImageCount); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

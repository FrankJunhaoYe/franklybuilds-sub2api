package workspace

import (
	"context"
	"database/sql"
	"errors"
	"math"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/lib/pq"
)

type MyProjectWorkspace struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Active      bool    `json:"active"`
	Entitlement float64 `json:"entitlement"`
	Available   float64 `json:"available"`
	Groups      []Group `json:"groups"`
}

type MyProject struct {
	Workspace *MyProjectWorkspace `json:"workspace"`
	Invites   []ProjectInvitation `json:"invites"`
}

func (s *Store) MyProject(ctx context.Context, userID int64) (MyProject, error) {
	var out MyProject
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		invites, err := readProjectInvitations(ctx, tx, `
			JOIN users u ON u.id=$1 AND lower(u.email)=i.email
			WHERE i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>now()
				AND w.deleted_at IS NULL AND u.deleted_at IS NULL AND u.status='active'
		`, userID)
		if err != nil {
			return err
		}
		out.Invites = invites
		p := MyProjectWorkspace{Groups: []Group{}}
		var ownerID int64
		err = tx.QueryRowContext(ctx, `
			SELECT w.id,w.name,w.owner_id
			FROM research_members m JOIN research_workspaces w ON w.id=m.workspace_id
			WHERE m.user_id=$1 AND NOT m.legacy_managed AND m.deleted_at IS NULL AND w.deleted_at IS NULL
			FOR UPDATE OF w
		`, userID).Scan(&p.ID, &p.Name, &ownerID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		period := currentPeriods()
		if err := refreshGrants(ctx, tx, p.ID, period); err != nil {
			return err
		}
		member, allowance, err := scanAllowance(tx.QueryRowContext(ctx, allowanceQuery+` AND m.deleted_at IS NULL`,
			p.ID, userID, period.monthAt, period.weekAt, period.month, period.day))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		p.Active = member.Active
		if p.Active {
			entitlement, _, _, err := projectEntitlement(ctx, tx, ProjectKey{WorkspaceID: p.ID, UserID: userID}, period)
			if err != nil {
				return err
			}
			p.Entitlement, _ = entitlement.Float64()
			projectHold, err := PendingProjectWallet(ctx, tx, ownerID, "")
			if err != nil {
				return err
			}
			legacyHold, err := readReservations(ctx, tx, ownerID, p.ID, userID, "", period.now)
			if err != nil {
				return err
			}
			held, _ := projectHold.Float64()
			p.Available = max(0, min(p.Entitlement, allowance.Wallet-held-legacyHold.wallet))
			p.Groups, err = listGroups(ctx, tx, p.ID)
			if err != nil {
				return err
			}
		}
		out.Workspace = &p
		return nil
	})
	return out, err
}

func (s *Store) MyProjectUsage(ctx context.Context, userID, beforeID int64, model string) ([]Charge, error) {
	var id int64
	err := s.db.QueryRowContext(ctx, `
		SELECT w.id FROM research_members m JOIN research_workspaces w ON w.id=m.workspace_id
		WHERE m.user_id=$1 AND NOT m.legacy_managed AND m.deleted_at IS NULL AND w.deleted_at IS NULL
	`, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return []Charge{}, nil
	}
	if err != nil {
		return nil, err
	}
	return readCharges(ctx, s.db, id, userID, beforeID, model)
}

func (s *Store) LeaveProject(ctx context.Context, userID int64) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, `
			SELECT w.id FROM research_members m JOIN research_workspaces w ON w.id=m.workspace_id
			WHERE m.user_id=$1 AND NOT m.legacy_managed AND m.deleted_at IS NULL AND w.deleted_at IS NULL
			FOR UPDATE OF w
		`, userID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		return removeMember(ctx, tx, id, userID)
	})
}

type ProjectRate struct {
	GroupID        int64    `json:"group_id" binding:"gt=0"`
	RateMultiplier *float64 `json:"rate_multiplier" binding:"required,gte=0,lte=1000000"`
}

func (s *Store) ProjectRates(ctx context.Context, workspaceID int64) ([]ProjectRate, error) {
	if _, err := s.OwnerID(ctx, workspaceID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT group_id,rate_multiplier FROM research_workspace_group_rates WHERE workspace_id=$1 ORDER BY group_id
	`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ProjectRate{}
	for rows.Next() {
		var r ProjectRate
		if err := rows.Scan(&r.GroupID, &r.RateMultiplier); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) SetProjectRates(ctx context.Context, workspaceID int64, rates []ProjectRate) error {
	invalid := infraerrors.BadRequest("PROJECT_RATE_INVALID", "请检查项目组分组倍率")
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(rates))
	for _, rate := range rates {
		if rate.GroupID <= 0 || rate.RateMultiplier == nil || seen[rate.GroupID] {
			return invalid
		}
		multiplier := *rate.RateMultiplier
		if math.IsNaN(multiplier) || math.IsInf(multiplier, 0) || multiplier < 0 || multiplier > 1000000 {
			return invalid
		}
		seen[rate.GroupID] = true
		ids = append(ids, rate.GroupID)
	}
	return s.mutate(ctx, func(tx *sql.Tx) error {
		var ownerID int64
		err := tx.QueryRowContext(ctx, `
			SELECT owner_id FROM research_workspaces WHERE id=$1 AND deleted_at IS NULL FOR UPDATE
		`, workspaceID).Scan(&ownerID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		for _, rate := range rates {
			result, err := tx.ExecContext(ctx, `
				INSERT INTO research_workspace_group_rates(workspace_id,group_id,rate_multiplier)
				SELECT $1,g.id,$3 FROM groups g WHERE g.id=$2 AND ((`+supportedGroups+`) OR EXISTS(
					SELECT 1 FROM research_workspace_group_rates r WHERE r.workspace_id=$1 AND r.group_id=g.id
				))
				ON CONFLICT(workspace_id,group_id) DO UPDATE SET rate_multiplier=EXCLUDED.rate_multiplier
			`,
				workspaceID, rate.GroupID, *rate.RateMultiplier)
			if err := requireChanged(result, err); err != nil {
				if errors.Is(err, ErrNotFound) {
					return ErrGroup
				}
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `
			DELETE FROM research_workspace_group_rates WHERE workspace_id=$1 AND NOT (group_id=ANY($2::bigint[]))
		`, workspaceID, pq.Array(ids))
		return err
	})
}

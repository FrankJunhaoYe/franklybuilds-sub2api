package workspace

import (
	"context"
	"database/sql"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
)

type MemberWebOverview struct {
	WorkspaceName string `json:"workspace_name"`
	LoginCode     string `json:"login_code"`
	Member        Member `json:"member"`
}

func (s *Store) MemberWebKeyOptions(ctx context.Context, token string) (int64, []Group, error) {
	identity, err := s.memberFromSession(ctx, token)
	if err != nil {
		return 0, nil, err
	}
	groups, err := listGroups(ctx, s.db, identity.workspaceID)
	return identity.userID, groups, err
}

// LockMemberWebKeyAccess serializes key management with member and workspace removal.
func (s *Store) LockMemberWebKeyAccess(ctx context.Context, tx *dbent.Tx, token string) (userID, workspaceID int64, err error) {
	client := tx.Client()
	identity, err := memberFromSession(ctx, client, token)
	if err != nil {
		return 0, 0, err
	}
	var locked int64
	err = scanWorkspaceRow(ctx, client, `SELECT id FROM research_workspaces WHERE id = $1 FOR UPDATE`, []any{identity.workspaceID}, &locked)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, ErrMemberSession
	}
	if err != nil {
		return 0, 0, err
	}
	// Read the session again after taking the lock. A preceding removal may
	// have changed the member and session without updating the workspace row.
	identity, err = lookupMemberSession(ctx, client, token, true)
	return identity.userID, identity.workspaceID, err
}

func (s *Store) CheckMemberWebKeyGroup(ctx context.Context, tx *dbent.Tx, workspaceID, groupID int64) error {
	if groupID <= 0 {
		return ErrGroup
	}
	var id int64
	err := scanWorkspaceRow(ctx, tx.Client(), `
		SELECT g.id FROM groups g
		JOIN research_workspaces w ON w.id = $1
		JOIN users owner ON owner.id = w.owner_id
		WHERE g.id = $2 AND `+supportedGroups+` AND `+workspaceGroupAccess+`
		FOR SHARE OF g, owner
	`, []any{workspaceID, groupID}, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrGroup
	}
	return err
}

func scanWorkspaceRow(ctx context.Context, q workspaceRowsQueryer, query string, args []any, dst ...any) error {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	return rows.Scan(dst...)
}

func (s *Store) MemberWebOverview(ctx context.Context, token string) (MemberWebOverview, error) {
	identity, err := s.memberFromSession(ctx, token)
	if err != nil {
		return MemberWebOverview{}, err
	}
	out := MemberWebOverview{WorkspaceName: identity.workspaceName, LoginCode: loginCode(identity.userID)}
	err = s.mutate(ctx, func(tx *sql.Tx) error {
		workspaceID, err := memberWorkspace(ctx, tx, identity.userID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMemberSession
		}
		if err != nil {
			return err
		}
		p := currentPeriods()
		if err := refreshGrants(ctx, tx, workspaceID, p); err != nil {
			return err
		}
		member, _, err := scanAllowance(tx.QueryRowContext(ctx, allowanceQuery, workspaceID, identity.userID, p.monthAt, p.weekAt, p.month, p.day))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMemberSession
		}
		if err != nil {
			return err
		}
		if !member.Active {
			return ErrMemberSession
		}
		totals, err := readMemberUsageTotals(ctx, tx, workspaceID, identity.userID, p)
		if err != nil {
			return err
		}
		if len(totals) > 0 {
			member.applyUsageTotals(totals[0])
		}
		out.Member = member
		return nil
	})
	return out, err
}

func (s *Store) MemberWebUsage(ctx context.Context, token string, beforeID int64, model string) ([]Charge, error) {
	identity, err := s.memberFromSession(ctx, token)
	if err != nil {
		return nil, err
	}
	return readCharges(ctx, s.db, identity.workspaceID, identity.userID, beforeID, model)
}

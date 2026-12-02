package workspace

import (
	"context"
	"database/sql"
	"errors"
)

type MemberWebOverview struct {
	WorkspaceName string `json:"workspace_name"`
	LoginCode     string `json:"login_code"`
	Member        Member `json:"member"`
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

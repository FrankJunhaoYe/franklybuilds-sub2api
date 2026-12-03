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

type MemberWebKeys struct {
	Groups []Group `json:"groups"`
	Keys   []Key   `json:"keys"`
}

func (s *Store) ListMemberWebKeys(ctx context.Context, token string) (MemberWebKeys, error) {
	identity, err := s.memberFromSession(ctx, token)
	if err != nil {
		return MemberWebKeys{}, err
	}
	groups, err := listGroups(ctx, s.db, identity.workspaceID)
	if err != nil {
		return MemberWebKeys{}, err
	}
	keys, err := listMemberKeys(ctx, s.db, identity.workspaceID, identity.userID)
	return MemberWebKeys{Groups: groups, Keys: keys}, err
}

func (s *Store) IssueMemberWebKey(ctx context.Context, token string, groupID int64, name string) (Key, error) {
	identity, err := s.memberFromSession(ctx, token)
	if err != nil {
		return Key{}, err
	}
	var key Key
	err = s.mutate(ctx, func(tx *sql.Tx) error {
		// Serialize issuance with removal or suspension, then revalidate the session.
		if _, err := memberWorkspace(ctx, tx, identity.userID); err != nil {
			return err
		}
		member, err := memberFromSession(ctx, tx, token)
		if err != nil {
			return err
		}
		key, err = issueMemberKey(ctx, tx, member.workspaceID, member.userID, groupID, name)
		if errors.Is(err, ErrNotFound) {
			return ErrGroup
		}
		return err
	})
	if err != nil {
		return Key{}, err
	}
	return key, nil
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

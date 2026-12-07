package service

import (
	"context"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

var ErrWorkspaceMemberSiteAccount = infraerrors.Forbidden(
	"WORKSPACE_MEMBER_SITE_ACCOUNT",
	"项目组旧子账户请使用成员登录入口",
)

type workspaceMembershipReader interface {
	HasWorkspaceMembership(ctx context.Context, userID int64) (bool, error)
}

func isWorkspaceMemberAccount(ctx context.Context, repo UserRepository, user *User) (bool, error) {
	if user == nil {
		return false, ErrUserNotFound
	}
	if membership, ok := repo.(workspaceMembershipReader); ok {
		member, err := membership.HasWorkspaceMembership(ctx, user.ID)
		if err != nil {
			return false, ErrServiceUnavailable.WithCause(err)
		}
		return member, nil
	}
	return user.IsWorkspaceMember(), nil
}

// RequireSiteAccount keeps ordinary site sessions separate from member sessions.
func (s *AuthService) RequireSiteAccount(ctx context.Context, user *User) error {
	member, err := isWorkspaceMemberAccount(ctx, s.userRepo, user)
	if err != nil {
		return err
	}
	if member {
		return ErrWorkspaceMemberSiteAccount
	}
	return nil
}

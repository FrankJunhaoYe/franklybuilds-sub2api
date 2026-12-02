package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
)

var ErrWorkspaceEndpoint = infraerrors.Forbidden("WORKSPACE_ENDPOINT", "该接口暂未向课题组密钥开放")

func (u *User) IsWorkspaceMember() bool {
	return u != nil && workspace.IsMemberEmail(u.Email)
}

func (s *APIKeyService) CheckWorkspaceKey(ctx context.Context, key *APIKey, readOnly bool) error {
	allowance, err := s.WorkspaceAllowance(ctx, key)
	if err != nil {
		return err
	}
	if readOnly {
		return nil
	}
	return allowance.Check()
}

func (s *APIKeyService) WorkspaceAllowance(ctx context.Context, key *APIKey) (workspace.Allowance, error) {
	if s.workspaces == nil || (s.cfg != nil && s.cfg.RunMode == config.RunModeSimple) {
		return workspace.Allowance{}, ErrBillingServiceUnavailable
	}
	allowance, err := s.workspaces.Allowance(ctx, key.User.ID, key.ID)
	if err != nil {
		return workspace.Allowance{}, workspaceBillingError(err)
	}
	return allowance, nil
}

func workspaceBillingError(err error) error {
	if infraerrors.Reason(err) != "" {
		return err
	}
	return ErrBillingServiceUnavailable.WithCause(err)
}

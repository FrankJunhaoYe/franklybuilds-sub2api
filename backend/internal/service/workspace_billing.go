package service

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
)

var ErrWorkspaceEndpoint = infraerrors.Forbidden("WORKSPACE_ENDPOINT", "该接口暂未向项目组密钥开放")
var ErrProjectKeyConfig = infraerrors.BadRequest("WORKSPACE_KEY_CONFIG", "请选择有效的项目组和付款方式")

func (k *APIKey) BillingMode() string {
	if k == nil || k.ProjectBillingMode == "" {
		return workspace.BillingPersonal
	}
	return k.ProjectBillingMode
}

func (k *APIKey) IsProjectKey() bool {
	return k != nil && k.ProjectWorkspaceID != nil && k.BillingMode() != workspace.BillingPersonal
}

func (k *APIKey) UsesWorkspaceBilling() bool {
	return k != nil && (k.IsProjectKey() || k.User.IsWorkspaceMember())
}

func (k *APIKey) projectKey() workspace.ProjectKey {
	return workspace.ProjectKey{WorkspaceID: valueOrZero(k.ProjectWorkspaceID), UserID: k.UserID, KeyID: k.ID,
		GroupID: valueOrZero(k.GroupID), Mode: k.BillingMode()}
}

func (s *APIKeyService) resolveProjectKeyConfig(ctx context.Context, userID int64, mode string, workspaceID, groupID *int64, legacyWorkspaceID int64) (string, *int64, error) {
	if mode == "" || mode == workspace.BillingPersonal {
		if workspaceID != nil {
			return "", nil, ErrProjectKeyConfig
		}
		return workspace.BillingPersonal, nil, nil
	}
	if legacyWorkspaceID > 0 || workspaceID == nil || *workspaceID <= 0 || groupID == nil ||
		(mode != workspace.BillingProjectFirst && mode != workspace.BillingProjectOnly) {
		return "", nil, ErrProjectKeyConfig
	}
	if s.workspaces == nil || (s.cfg != nil && s.cfg.RunMode == config.RunModeSimple) {
		return "", nil, ErrBillingServiceUnavailable
	}
	if _, err := s.workspaces.ProjectPricing(ctx, workspace.ProjectKey{WorkspaceID: *workspaceID, UserID: userID, GroupID: *groupID, Mode: mode}); err != nil {
		return "", nil, workspaceBillingError(err)
	}
	return mode, workspaceID, nil
}

type projectPricingContextKey struct{}

func (s *APIKeyService) WithProjectPricing(ctx context.Context, key *APIKey) (context.Context, error) {
	if !key.IsProjectKey() {
		return ctx, nil
	}
	if s.workspaces == nil || (s.cfg != nil && s.cfg.RunMode == config.RunModeSimple) {
		return ctx, ErrBillingServiceUnavailable
	}
	pricing, err := s.workspaces.ProjectPricing(ctx, key.projectKey())
	if err != nil {
		return ctx, workspaceBillingError(err)
	}
	return context.WithValue(ctx, projectPricingContextKey{}, pricing), nil
}

func ProjectPricingFromContext(ctx context.Context) (multiplier float64, at time.Time, ok bool) {
	if ctx == nil {
		return 0, time.Time{}, false
	}
	if pricing, ok := ctx.Value(projectPricingContextKey{}).(workspace.ProjectPricing); ok {
		return pricing.Multiplier, pricing.At, true
	}
	if reservation := InflightReservationFromContext(ctx); reservation != nil && !reservation.projectPricing.At.IsZero() {
		return reservation.projectPricing.Multiplier, reservation.projectPricing.At, true
	}
	return 0, time.Time{}, false
}

func WithInflightProjectPricing(ctx context.Context, reservation *InflightReservation) context.Context {
	if reservation == nil || reservation.projectPricing.At.IsZero() {
		return ctx
	}
	return context.WithValue(ctx, projectPricingContextKey{}, reservation.projectPricing)
}

func (u *User) IsWorkspaceMember() bool {
	return u != nil && workspace.IsMemberEmail(u.Email)
}

func (s *APIKeyService) CheckWorkspaceKey(ctx context.Context, key *APIKey, readOnly bool) error {
	if key.IsProjectKey() {
		_, err := s.WithProjectPricing(ctx, key)
		return err
	}
	allowance, err := s.WorkspaceAllowance(ctx, key)
	if err != nil {
		return err
	}
	if readOnly {
		return nil
	}
	return allowance.Check()
}

func (s *APIKeyService) ProjectAvailable(ctx context.Context, key *APIKey) (float64, error) {
	if s.workspaces == nil {
		return 0, ErrBillingServiceUnavailable
	}
	amount, err := s.workspaces.ProjectAvailable(ctx, key.projectKey())
	if err != nil {
		return 0, workspaceBillingError(err)
	}
	return amount, nil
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

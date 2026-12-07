package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/workspace"
)

func (s *APIKeyService) OwnProjectPayments(ctx context.Context, userID int64, usageIDs []int64) (map[int64]workspace.ProjectPayment, error) {
	if s == nil || s.workspaces == nil || len(usageIDs) == 0 {
		return nil, nil
	}
	return s.workspaces.OwnProjectPayments(ctx, userID, usageIDs)
}

package service

import (
	"context"
	"errors"

	dbent "github.com/Wei-Shaw/sub2api/ent"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
)

var ErrWorkspaceKeyRevoked = infraerrors.Forbidden("WORKSPACE_KEY_REVOKED", "该密钥已由课题组负责人撤销")

type apiKeyTransactionRepository interface {
	WithAPIKeyTransaction(context.Context, func(context.Context) error) error
}

func (s *APIKeyService) ListWorkspaceMemberKeys(ctx context.Context, token string) ([]workspace.Group, []APIKey, error) {
	if s == nil || s.workspaces == nil {
		return nil, nil, ErrBillingServiceUnavailable
	}
	userID, groups, err := s.workspaces.MemberWebKeyOptions(ctx, token)
	if err != nil {
		return nil, nil, err
	}
	lister, ok := s.apiKeyRepo.(apiKeyAllByUserIDLister)
	if !ok {
		return nil, nil, ErrBillingServiceUnavailable
	}
	keys, err := lister.ListAllByUserID(ctx, userID, APIKeyListFilters{})
	if err != nil {
		return nil, nil, err
	}
	for i := range keys {
		keys[i].Key = ""
	}
	s.fillCurrentConcurrency(ctx, keys)
	return groups, keys, nil
}

func (s *APIKeyService) GetWorkspaceMemberKey(ctx context.Context, token string, id int64) (*APIKey, error) {
	var key *APIKey
	err := s.withWorkspaceMemberKeySession(ctx, token, func(ctx context.Context, userID, workspaceID int64) error {
		owned, err := s.GetByID(ctx, id)
		if err != nil {
			return err
		}
		if owned.UserID != userID {
			return ErrAPIKeyNotFound
		}
		if owned.Status == StatusAPIKeyDisabled {
			return ErrWorkspaceKeyRevoked
		}
		if err := s.checkWorkspaceMemberKeyGroup(ctx, workspaceID, owned.GroupID); err != nil {
			return err
		}
		key = owned
		return nil
	})
	return key, err
}

func (s *APIKeyService) CreateWorkspaceMemberKey(ctx context.Context, token string, req CreateAPIKeyRequest) (*APIKey, error) {
	var key *APIKey
	err := s.withWorkspaceMemberKeySession(ctx, token, func(ctx context.Context, userID, workspaceID int64) error {
		var err error
		key, err = s.create(ctx, userID, workspaceID, req)
		return err
	})
	return key, err
}

func (s *APIKeyService) UpdateWorkspaceMemberKey(ctx context.Context, token string, id int64, req UpdateAPIKeyRequest) (*APIKey, error) {
	var key *APIKey
	err := s.withWorkspaceMemberKeySession(ctx, token, func(ctx context.Context, userID, workspaceID int64) error {
		if _, err := s.update(ctx, id, userID, workspaceID, req); err != nil {
			return err
		}
		var err error
		key, err = s.GetByID(ctx, id)
		return err
	})
	if key != nil {
		key.Key = ""
	}
	return key, err
}

func (s *APIKeyService) DeleteWorkspaceMemberKey(ctx context.Context, token string, id int64) error {
	return s.withWorkspaceMemberKeySession(ctx, token, func(ctx context.Context, userID, _ int64) error {
		return s.Delete(ctx, id, userID)
	})
}

func (s *APIKeyService) withWorkspaceMemberKeySession(ctx context.Context, token string, fn func(context.Context, int64, int64) error) error {
	if s == nil || s.workspaces == nil {
		return ErrBillingServiceUnavailable
	}
	repo, ok := s.apiKeyRepo.(apiKeyTransactionRepository)
	if !ok {
		return ErrBillingServiceUnavailable
	}
	err := repo.WithAPIKeyTransaction(ctx, func(ctx context.Context) error {
		userID, workspaceID, err := s.workspaces.LockMemberWebKeyAccess(ctx, dbent.TxFromContext(ctx), token)
		if err != nil {
			return err
		}
		return fn(ctx, userID, workspaceID)
	})
	if errors.Is(err, ErrInsufficientPerms) {
		return ErrAPIKeyNotFound
	}
	return err
}

func (s *APIKeyService) checkWorkspaceMemberKeyGroup(ctx context.Context, workspaceID int64, groupID *int64) error {
	if groupID == nil {
		return workspace.ErrGroup
	}
	return s.workspaces.CheckMemberWebKeyGroup(ctx, dbent.TxFromContext(ctx), workspaceID, *groupID)
}

func afterAPIKeyCommit(ctx context.Context, fn func(context.Context)) {
	if tx := dbent.TxFromContext(ctx); tx != nil {
		tx.OnCommit(func(next dbent.Committer) dbent.Committer {
			return dbent.CommitFunc(func(commitCtx context.Context, tx *dbent.Tx) error {
				if err := next.Commit(commitCtx, tx); err != nil {
					return err
				}
				fn(dbent.NewTxContext(ctx, nil))
				return nil
			})
		})
		return
	}
	fn(ctx)
}

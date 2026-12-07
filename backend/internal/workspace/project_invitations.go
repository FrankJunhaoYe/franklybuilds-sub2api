package workspace

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strconv"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const projectInvitePrefix = "rwp_"

var (
	ErrProjectInvitation     = infraerrors.BadRequest("PROJECT_INVITATION_INVALID", "项目组邀请已失效或邮箱不匹配")
	ErrProjectInviteEmail    = infraerrors.BadRequest("PROJECT_INVITATION_EMAIL", "请输入有效的 QQ 邮箱")
	ErrProjectInviteCooldown = infraerrors.TooManyRequests("PROJECT_INVITATION_COOLDOWN", "请稍后再发送项目组邀请")
	ErrProjectMembership     = infraerrors.Conflict("PROJECT_ALREADY_JOINED", "请先退出当前项目组")
)

type ProjectInvitation struct {
	ID            int64     `json:"id"`
	WorkspaceID   int64     `json:"workspace_id"`
	WorkspaceName string    `json:"workspace_name"`
	Email         string    `json:"email,omitempty"`
	ExpiresAt     time.Time `json:"expires_at"`
}

func qqEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email || !strings.HasSuffix(email, "@qq.com") || len(email) > 255 {
		return "", ErrProjectInviteEmail
	}
	return email, nil
}

func (s *Store) CreateProjectInvitation(ctx context.Context, ownerID, workspaceID int64, rawEmail string) (ProjectInvitation, string, error) {
	email, err := qqEmail(rawEmail)
	if err != nil {
		return ProjectInvitation{}, "", err
	}
	random, err := randomToken()
	if err != nil {
		return ProjectInvitation{}, "", err
	}
	token := projectInvitePrefix + random
	invite := ProjectInvitation{WorkspaceID: workspaceID, Email: email}
	err = s.mutate(ctx, func(tx *sql.Tx) error {
		w, err := owned(ctx, tx, ownerID, workspaceID, true)
		if err != nil {
			return err
		}
		invite.WorkspaceName = w.Name
		var recent int
		if err := tx.QueryRowContext(ctx, `
			SELECT count(*) FROM research_project_invitations
			WHERE workspace_id = $1 AND last_sent_at > now() - interval '1 hour'
		`, workspaceID).Scan(&recent); err != nil {
			return err
		}
		if recent >= 30 {
			return ErrProjectInviteCooldown
		}
		return tx.QueryRowContext(ctx, `
			INSERT INTO research_project_invitations(workspace_id,email,token_digest,expires_at)
			VALUES ($1,$2,$3,now()+interval '72 hours')
			ON CONFLICT (workspace_id,email) WHERE accepted_at IS NULL AND revoked_at IS NULL
			DO UPDATE SET token_digest=EXCLUDED.token_digest, expires_at=EXCLUDED.expires_at, last_sent_at=now()
			WHERE research_project_invitations.last_sent_at <= now()-interval '1 minute'
			RETURNING id,expires_at
		`, workspaceID, email, digestMemberToken(token, projectInvitePrefix)).Scan(&invite.ID, &invite.ExpiresAt)
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrProjectInviteCooldown
	}
	return invite, token, err
}

func (s *Store) ResendProjectInvitation(ctx context.Context, userID, inviteID int64) (ProjectInvitation, string, error) {
	random, err := randomToken()
	if err != nil {
		return ProjectInvitation{}, "", err
	}
	token := projectInvitePrefix + random
	invite := ProjectInvitation{ID: inviteID}
	err = s.db.QueryRowContext(ctx, `
		UPDATE research_project_invitations i SET token_digest=$3, last_sent_at=now()
		FROM research_workspaces w, users u
		WHERE i.id=$1 AND w.id=i.workspace_id AND w.deleted_at IS NULL AND u.id=$2
			AND lower(u.email)=i.email AND u.deleted_at IS NULL AND u.status='active'
			AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND i.expires_at>now()
			AND i.last_sent_at<=now()-interval '1 minute'
		RETURNING i.workspace_id,w.name,i.email,i.expires_at
	`, inviteID, userID, digestMemberToken(token, projectInvitePrefix)).Scan(&invite.WorkspaceID, &invite.WorkspaceName, &invite.Email, &invite.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrProjectInviteCooldown
	}
	return invite, token, err
}

func (s *Store) ProjectInvitationByToken(ctx context.Context, token string) (ProjectInvitation, error) {
	digest := digestMemberToken(token, projectInvitePrefix)
	if digest == nil {
		return ProjectInvitation{}, ErrProjectInvitation
	}
	var invite ProjectInvitation
	err := s.db.QueryRowContext(ctx, `
		SELECT i.id, i.workspace_id, w.name, i.email, i.expires_at
		FROM research_project_invitations i JOIN research_workspaces w ON w.id=i.workspace_id
		WHERE i.token_digest=$1 AND i.expires_at>now() AND i.revoked_at IS NULL
			AND i.accepted_at IS NULL AND w.deleted_at IS NULL
	`, digest).Scan(&invite.ID, &invite.WorkspaceID, &invite.WorkspaceName, &invite.Email, &invite.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrProjectInvitation
	}
	return invite, err
}

func (s *Store) AcceptProjectInvitation(ctx context.Context, userID, inviteID int64, token string) (Workspace, error) {
	digest := digestMemberToken(token, projectInvitePrefix)
	if digest == nil {
		return Workspace{}, ErrProjectInvitation
	}
	var w Workspace
	err := s.mutate(ctx, func(tx *sql.Tx) error {
		// Keep the workspace lock order consistent with other member changes.
		var ownerID int64
		if err := tx.QueryRowContext(ctx, `
			SELECT w.id,w.name,w.monthly_budget,w.project_budget,w.owner_id
			FROM research_workspaces w JOIN research_project_invitations i ON i.workspace_id=w.id
			WHERE i.id=$1 AND i.token_digest=$2 AND i.revoked_at IS NULL AND w.deleted_at IS NULL
			FOR UPDATE OF w
		`, inviteID, digest).Scan(&w.ID, &w.Name, &w.MonthlyBudget, &w.ProjectBudget, &ownerID); err != nil {
			return err
		}
		if ownerID == userID {
			return infraerrors.Conflict("PROJECT_OWNER_ALREADY_IN_PROJECT", "项目组负责人无需接受本组邀请")
		}
		var email string
		var acceptedBy sql.NullInt64
		if err := tx.QueryRowContext(ctx, `
			SELECT email,accepted_by FROM research_project_invitations
			WHERE id=$1 AND token_digest=$2 AND revoked_at IS NULL
				AND (accepted_by=$3 OR (accepted_by IS NULL AND expires_at>now()))
			FOR UPDATE
		`, inviteID, digest, userID).Scan(&email, &acceptedBy); err != nil {
			return err
		}
		var name string
		if err := tx.QueryRowContext(ctx, `
			SELECT left(COALESCE(NULLIF(trim(username),''),email),60) FROM users
			WHERE id=$1 AND lower(email)=$2 AND status='active' AND deleted_at IS NULL
			FOR UPDATE
		`, userID, email).Scan(&name); err != nil {
			return err
		}
		var current int64
		err := tx.QueryRowContext(ctx, `
			SELECT workspace_id FROM research_members WHERE user_id=$1 AND deleted_at IS NULL
		`, userID).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if acceptedBy.Valid {
			if current == w.ID {
				return nil
			}
			return ErrProjectInvitation
		}
		if current != 0 {
			return ErrProjectMembership
		}
		// Member labels are unique within a project. The generated suffix is
		// private to this project and need not be the account username.
		for suffix := 0; ; suffix++ {
			var duplicate bool
			if err := tx.QueryRowContext(ctx, `
				SELECT EXISTS(SELECT 1 FROM research_members WHERE workspace_id=$1 AND name=$2 AND deleted_at IS NULL)
			`, w.ID, name).Scan(&duplicate); err != nil {
				return err
			}
			if !duplicate {
				break
			}
			name = "成员 " + strconv.FormatInt(userID, 10) + "-" + strconv.Itoa(suffix+1)
		}
		err = tx.QueryRowContext(ctx, `
			INSERT INTO research_members(workspace_id,user_id,name,legacy_managed) VALUES ($1,$2,$3,FALSE)
			ON CONFLICT (workspace_id,user_id) DO UPDATE SET name=EXCLUDED.name,active=TRUE,deleted_at=NULL,
				base_limit=(SELECT COALESCE(SUM(c.base_charged),0) FROM research_charges c
					WHERE c.workspace_id=$1 AND c.user_id=$2 AND c.created_at >= $4)
					+ (SELECT COALESCE(SUM(p.base_amount),0) FROM project_reservations p
						WHERE p.workspace_id=$1 AND p.user_id=$2 AND p.accepted_at >= $4
							AND p.expires_at > clock_timestamp()),
				weekly_limit=0,monthly_limit=0
			WHERE NOT research_members.legacy_managed
			RETURNING user_id
		`, w.ID, userID, name, currentPeriods().monthAt).Scan(&current)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE research_project_invitations SET accepted_by=$2, accepted_at=now() WHERE id=$1
		`, inviteID, userID)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrProjectInvitation
	}
	return w, err
}

func (s *Store) OwnerProjectInvitations(ctx context.Context, ownerID, workspaceID int64) ([]ProjectInvitation, error) {
	if _, err := owned(ctx, s.db, ownerID, workspaceID, false); err != nil {
		return nil, err
	}
	return readProjectInvitations(ctx, s.db, `
		WHERE i.workspace_id=$1 AND i.accepted_at IS NULL AND i.revoked_at IS NULL AND w.deleted_at IS NULL
	`, workspaceID)
}

func readProjectInvitations(ctx context.Context, q queryer, where string, id int64) ([]ProjectInvitation, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT i.id,i.workspace_id,w.name,i.email,i.expires_at
		FROM research_project_invitations i JOIN research_workspaces w ON w.id=i.workspace_id
	`+where+` ORDER BY i.id DESC`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []ProjectInvitation{}
	for rows.Next() {
		var invite ProjectInvitation
		if err := rows.Scan(&invite.ID, &invite.WorkspaceID, &invite.WorkspaceName, &invite.Email, &invite.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, invite)
	}
	return out, rows.Err()
}

func (s *Store) RevokeProjectInvitation(ctx context.Context, ownerID, workspaceID, inviteID int64) error {
	return s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, workspaceID, true); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `
			UPDATE research_project_invitations SET revoked_at=now()
			WHERE id=$1 AND workspace_id=$2 AND accepted_at IS NULL AND revoked_at IS NULL
		`, inviteID, workspaceID)
		return requireChanged(result, err)
	})
}

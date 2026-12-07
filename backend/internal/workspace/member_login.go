package workspace

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrMemberInvite   = infraerrors.BadRequest("WORKSPACE_MEMBER_INVITE_INVALID", "邀请链接已失效，请联系项目组管理员重新生成")
	ErrMemberLogin    = infraerrors.Unauthorized("WORKSPACE_MEMBER_LOGIN_INVALID", "子账户登录编号或密码不正确")
	ErrMemberSession  = infraerrors.Unauthorized("WORKSPACE_MEMBER_SESSION_INVALID", "请重新登录项目组旧子账户")
	ErrMemberPassword = infraerrors.BadRequest("WORKSPACE_MEMBER_PASSWORD_INVALID", "密码至少 8 个字符，最多 72 个 UTF-8 字节")
)

const (
	memberCodePrefix   = "RW-"
	inviteTokenPrefix  = "rwi_"
	sessionTokenPrefix = "rws_"
	memberInviteTTL    = 24 * time.Hour
	memberSessionTTL   = 8 * time.Hour
	// Use the same bcrypt work factor for a failed lookup as for a real account.
	memberDummyHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
)

type MemberInvite struct {
	LoginCode   string    `json:"login_code"`
	InviteToken string    `json:"invite_token"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type MemberWebSession struct {
	LoginCode   string    `json:"login_code"`
	AccessToken string    `json:"access_token"`
	ExpiresAt   time.Time `json:"expires_at"`
	UserID      int64     `json:"-"`
}

func loginCode(userID int64) string {
	return memberCodePrefix + strconv.FormatInt(userID, 10)
}

func parseLoginCode(code string) int64 {
	id, ok := strings.CutPrefix(strings.ToUpper(strings.TrimSpace(code)), memberCodePrefix)
	if !ok {
		return 0
	}
	userID, err := strconv.ParseInt(id, 10, 64)
	if err != nil || userID <= 0 || strconv.FormatInt(userID, 10) != id {
		return 0
	}
	return userID
}

func digestMemberToken(token, prefix string) []byte {
	if !strings.HasPrefix(token, prefix) || len(token) != len(prefix)+64 {
		return nil
	}
	if _, err := hex.DecodeString(token[len(prefix):]); err != nil {
		return nil
	}
	digest := sha256.Sum256([]byte(token))
	return digest[:]
}

func (s *Store) InviteMember(ctx context.Context, ownerID, workspaceID, userID int64) (MemberInvite, error) {
	random, err := randomToken()
	if err != nil {
		return MemberInvite{}, err
	}
	invite := MemberInvite{LoginCode: loginCode(userID), InviteToken: inviteTokenPrefix + random}
	err = s.mutate(ctx, func(tx *sql.Tx) error {
		if _, err := owned(ctx, tx, ownerID, workspaceID, true); err != nil {
			return err
		}
		// Pause, invite rotation, activation, and login all lock the member
		// row before replacing credentials or writing sessions.
		var activeID int64
		err := tx.QueryRowContext(ctx, `
			SELECT m.user_id FROM research_members m JOIN users u ON u.id = m.user_id
			WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.active AND m.legacy_managed
				AND u.status = 'active' AND u.deleted_at IS NULL
			FOR UPDATE OF m
		`, workspaceID, userID).Scan(&activeID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		invite.ExpiresAt = time.Now().UTC().Add(memberInviteTTL)
		_, err = tx.ExecContext(ctx, `
			INSERT INTO research_member_credentials(user_id, invite_digest, invite_expires_at)
			VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET
				invite_digest = excluded.invite_digest, invite_expires_at = excluded.invite_expires_at
		`, activeID, digestMemberToken(invite.InviteToken, inviteTokenPrefix), invite.ExpiresAt)
		return err
	})
	return invite, err
}

func (s *Store) ActivateMember(ctx context.Context, token, password string) (MemberWebSession, error) {
	digest := digestMemberToken(token, inviteTokenPrefix)
	if digest == nil {
		return MemberWebSession{}, ErrMemberInvite
	}
	if utf8.RuneCountInString(password) < 8 || len(password) > 72 {
		return MemberWebSession{}, ErrMemberPassword
	}
	var userID int64
	err := s.db.QueryRowContext(ctx, `
		SELECT user_id FROM research_member_credentials WHERE invite_digest = $1 AND invite_expires_at > now()
	`, digest).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return MemberWebSession{}, ErrMemberInvite
	}
	if err != nil {
		return MemberWebSession{}, err
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return MemberWebSession{}, err
	}
	var session MemberWebSession
	err = s.mutate(ctx, func(tx *sql.Tx) error {
		err := lockActiveMember(ctx, tx, userID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMemberInvite
		}
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `
			UPDATE research_member_credentials SET password_hash = $3, invite_digest = NULL, invite_expires_at = NULL
			WHERE user_id = $1 AND invite_digest = $2 AND invite_expires_at > clock_timestamp()
		`, userID, digest, string(passwordHash))
		if err := requireChanged(result, err); err != nil {
			if errors.Is(err, ErrNotFound) {
				return ErrMemberInvite
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM research_member_sessions WHERE user_id = $1`, userID); err != nil {
			return err
		}
		session, err = createMemberSession(ctx, tx, userID)
		return err
	})
	return session, err
}

func (s *Store) LoginMember(ctx context.Context, code, password string) (MemberWebSession, error) {
	if len(password) == 0 || len(password) > 72 {
		return MemberWebSession{}, ErrMemberLogin
	}
	userID := parseLoginCode(code)
	var passwordHash sql.NullString
	err := s.db.QueryRowContext(ctx, memberCredentialQuery, userID).Scan(&passwordHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return MemberWebSession{}, err
	}
	hash := memberDummyHash
	if passwordHash.Valid {
		hash = passwordHash.String
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil || !passwordHash.Valid {
		return MemberWebSession{}, ErrMemberLogin
	}
	var session MemberWebSession
	err = s.mutate(ctx, func(tx *sql.Tx) error {
		err := lockActiveMember(ctx, tx, userID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMemberLogin
		}
		if err != nil {
			return err
		}
		// A concurrent password reset may have changed the hash while this
		// login was verifying it. Read a new snapshot after taking the lock.
		var currentHash sql.NullString
		if err := tx.QueryRowContext(ctx, memberCredentialQuery, userID).Scan(&currentHash); err != nil {
			return err
		}
		if currentHash != passwordHash {
			return ErrMemberLogin
		}
		session, err = createMemberSession(ctx, tx, userID)
		return err
	})
	return session, err
}

const memberCredentialQuery = `
	SELECT c.password_hash
	FROM research_member_credentials c JOIN research_members m ON m.user_id = c.user_id
	JOIN users u ON u.id = m.user_id
	WHERE m.user_id = $1 AND m.active AND m.legacy_managed AND u.status = 'active' AND u.deleted_at IS NULL
`

func lockActiveMember(ctx context.Context, tx *sql.Tx, userID int64) error {
	var activeID int64
	return tx.QueryRowContext(ctx, `
		SELECT m.user_id FROM research_members m JOIN users u ON u.id = m.user_id
		WHERE m.user_id = $1 AND m.active AND m.legacy_managed AND u.status = 'active' AND u.deleted_at IS NULL
		FOR UPDATE OF m
	`, userID).Scan(&activeID)
}

func createMemberSession(ctx context.Context, tx *sql.Tx, userID int64) (MemberWebSession, error) {
	random, err := randomToken()
	if err != nil {
		return MemberWebSession{}, err
	}
	now := time.Now().UTC()
	session := MemberWebSession{
		LoginCode: loginCode(userID), AccessToken: sessionTokenPrefix + random,
		ExpiresAt: now.Add(memberSessionTTL), UserID: userID,
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM research_member_sessions WHERE user_id = $1 AND expires_at <= $2`, userID, now); err != nil {
		return MemberWebSession{}, err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO research_member_sessions(session_digest, user_id, expires_at) VALUES ($1, $2, $3)
	`, digestMemberToken(session.AccessToken, sessionTokenPrefix), userID, session.ExpiresAt)
	return session, err
}

type memberIdentity struct {
	userID, workspaceID int64
	workspaceName       string
}

func (s *Store) memberFromSession(ctx context.Context, token string) (memberIdentity, error) {
	return memberFromSession(ctx, s.db, token)
}

func memberFromSession(ctx context.Context, q workspaceRowsQueryer, token string) (memberIdentity, error) {
	return lookupMemberSession(ctx, q, token, false)
}

func lookupMemberSession(ctx context.Context, q workspaceRowsQueryer, token string, lock bool) (memberIdentity, error) {
	digest := digestMemberToken(token, sessionTokenPrefix)
	if digest == nil {
		return memberIdentity{}, ErrMemberSession
	}
	var identity memberIdentity
	query := `
		SELECT m.user_id, w.id, w.name
		FROM research_member_sessions s
		JOIN research_members m ON m.user_id = s.user_id
		JOIN research_workspaces w ON w.id = m.workspace_id
		JOIN users u ON u.id = m.user_id
		WHERE s.session_digest = $1 AND s.expires_at > now() AND m.active AND m.legacy_managed AND w.deleted_at IS NULL
			AND u.status = 'active' AND u.deleted_at IS NULL
	`
	if lock {
		query += ` AND s.expires_at > clock_timestamp() FOR SHARE OF s, u`
	}
	err := scanWorkspaceRow(ctx, q, query, []any{digest}, &identity.userID, &identity.workspaceID, &identity.workspaceName)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrMemberSession
	}
	return identity, err
}

func (s *Store) LogoutMember(ctx context.Context, token string) error {
	digest := digestMemberToken(token, sessionTokenPrefix)
	if digest == nil {
		return ErrMemberSession
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM research_member_sessions WHERE session_digest = $1`, digest)
	return err
}

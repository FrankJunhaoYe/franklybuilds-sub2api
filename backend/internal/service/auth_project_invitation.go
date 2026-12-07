package service

import (
	"context"
	"html"
	"net/url"
	"strings"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
)

// SetProjectInvitations is called once during router construction.
func (s *AuthService) SetProjectInvitations(store *workspace.Store) {
	s.projectInvitations = store
}

func (s *AuthService) ProjectInvitation(ctx context.Context, token string) (workspace.ProjectInvitation, error) {
	if s.projectInvitations == nil {
		return workspace.ProjectInvitation{}, ErrServiceUnavailable
	}
	return s.projectInvitations.ProjectInvitationByToken(ctx, token)
}

// RegisterWithProjectInvitation verifies mailbox possession without changing the
// normal registration policy. Joining the project is a separate authenticated action.
func (s *AuthService) RegisterWithProjectInvitation(ctx context.Context, email, password, verifyCode, promoCode, invitationCode, affiliateCode, token string) (string, *User, error) {
	if token == "" {
		return s.RegisterWithVerification(ctx, email, password, verifyCode, promoCode, invitationCode, affiliateCode)
	}
	if s.projectInvitations == nil {
		return "", nil, ErrServiceUnavailable
	}
	invitation, err := s.projectInvitations.ProjectInvitationByToken(ctx, token)
	if err != nil {
		return "", nil, err
	}
	if !strings.EqualFold(strings.TrimSpace(email), invitation.Email) {
		return "", nil, infraerrors.BadRequest("PROJECT_INVITATION_EMAIL", "请使用收到项目邀请的邮箱注册")
	}
	return s.registerWithVerification(ctx, invitation.Email, password, "", promoCode, invitationCode, affiliateCode, true)
}

func (s *AuthService) SendProjectInvitationEmail(ctx context.Context, email, projectName, token string) error {
	if s.emailService == nil || s.settingService == nil {
		return ErrServiceUnavailable
	}
	base, err := url.Parse(strings.TrimSpace(s.settingService.GetFrontendURL(ctx)))
	if err != nil || base == nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") || base.User != nil {
		return infraerrors.ServiceUnavailable("PROJECT_INVITATION_URL", "请先配置站点前端地址")
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/register"
	base.RawPath = ""
	base.RawQuery = ""
	base.Fragment = url.Values{"project_invite": []string{token}}.Encode()
	body := "<p>你收到加入项目组「" + html.EscapeString(projectName) + "」的邀请。</p>" +
		"<p><a href=\"" + html.EscapeString(base.String()) + "\">验证邮箱并查看邀请</a></p>" +
		"<p>已有账户请登录后确认加入；没有账户可按正常流程注册。请在邀请过期前完成确认。</p>" +
		"<p>若你不认识这个项目组，请忽略此邮件。请勿转发此链接。</p>"
	return s.emailService.SendEmail(ctx, email, "项目组加入邀请", body)
}

package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/gin-gonic/gin"
)

// ConfigureProjectInvitations connects invitation proof and email delivery at startup.
func (h *AuthHandler) ConfigureProjectInvitations(w *WorkspaceHandler) {
	if w == nil {
		return
	}
	h.authService.SetProjectInvitations(w.ProjectInvitationStore())
	w.SetProjectInvitationSender(h.authService.SendProjectInvitationEmail)
}

func (h *AuthHandler) ProjectInvitation(c *gin.Context) {
	var req struct {
		Token string `json:"token" binding:"required,max=256"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid invitation")
		return
	}
	c.Header("Cache-Control", "no-store")
	invitation, err := h.authService.ProjectInvitation(c.Request.Context(), req.Token)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, projectInvitationResponse(invitation))
}

func projectInvitationResponse(invitation workspace.ProjectInvitation) gin.H {
	return gin.H{
		"id": invitation.ID, "email": invitation.Email,
		"workspace_id": invitation.WorkspaceID, "workspace_name": invitation.WorkspaceName,
		"expires_at": invitation.ExpiresAt,
	}
}

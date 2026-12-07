package handler

import (
	"context"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/gin-gonic/gin"
)

func (h *WorkspaceHandler) ProjectInvitationStore() *workspace.Store {
	return h.store
}

func (h *WorkspaceHandler) SetProjectInvitationSender(sender func(context.Context, string, string, string) error) {
	h.sendProjectInvitation = sender
}

func (h *WorkspaceHandler) deliverProjectInvitation(c *gin.Context, invite workspace.ProjectInvitation, token string, err error) {
	if err == nil {
		err = h.sendProjectInvitation(c.Request.Context(), invite.Email, invite.WorkspaceName, token)
	}
	workspaceResult(c, invite, err)
}

func (h *WorkspaceHandler) projectInvitationSenderReady(c *gin.Context) bool {
	if h.sendProjectInvitation != nil {
		return true
	}
	workspaceResult(c, nil, infraerrors.ServiceUnavailable("PROJECT_INVITATION_EMAIL_UNAVAILABLE", "项目组邀请邮件暂时无法发送"))
	return false
}

func (h *WorkspaceHandler) createProjectInvitation(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 || !h.projectInvitationSenderReady(c) {
		return
	}
	var in struct {
		Email string `json:"email" binding:"required,email,max=255"`
	}
	if workspaceInput(c, &in) {
		invite, token, err := h.store.CreateProjectInvitation(c.Request.Context(), workspaceOwner(c), id, in.Email)
		h.deliverProjectInvitation(c, invite, token, err)
	}
}

func (h *WorkspaceHandler) listProjectInvitations(c *gin.Context) {
	if id := workspaceParam(c, "workspaceID"); id != 0 {
		invites, err := h.store.OwnerProjectInvitations(c.Request.Context(), workspaceOwner(c), id)
		workspaceResult(c, invites, err)
	}
}

func (h *WorkspaceHandler) revokeProjectInvitation(c *gin.Context) {
	if id := workspaceParam(c, "workspaceID"); id != 0 {
		if inviteID := workspaceParam(c, "inviteID"); inviteID != 0 {
			workspaceResult(c, nil, h.store.RevokeProjectInvitation(c.Request.Context(), workspaceOwner(c), id, inviteID))
		}
	}
}

func (h *WorkspaceHandler) resendProjectInvitation(c *gin.Context) {
	id := workspaceParam(c, "inviteID")
	if id == 0 || !h.projectInvitationSenderReady(c) {
		return
	}
	invite, token, err := h.store.ResendProjectInvitation(c.Request.Context(), workspaceOwner(c), id)
	h.deliverProjectInvitation(c, invite, token, err)
}

func (h *WorkspaceHandler) acceptProjectInvitation(c *gin.Context) {
	id := workspaceParam(c, "inviteID")
	if id == 0 {
		return
	}
	var in struct {
		Token string `json:"token" binding:"required,max=80"`
	}
	if workspaceInput(c, &in) {
		w, err := h.store.AcceptProjectInvitation(c.Request.Context(), workspaceOwner(c), id, in.Token)
		workspaceResult(c, w, err)
	}
}

func (h *WorkspaceHandler) myProject(c *gin.Context) {
	out, err := h.store.MyProject(c.Request.Context(), workspaceOwner(c))
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) myProjectUsage(c *gin.Context) {
	before, model := workspaceQueryID(c, "before"), c.Query("model")
	if before < 0 || len(model) > 150 {
		response.BadRequest(c, "筛选条件无效")
		return
	}
	out, err := h.store.MyProjectUsage(c.Request.Context(), workspaceOwner(c), before, model)
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) leaveProject(c *gin.Context) {
	userID := workspaceOwner(c)
	err := h.store.LeaveProject(c.Request.Context(), userID)
	if err == nil {
		h.keys.InvalidateAuthCacheByUserID(c.Request.Context(), userID)
	}
	workspaceResult(c, nil, err)
}

func (h *WorkspaceHandler) getProjectRates(c *gin.Context) {
	if id := workspaceParam(c, "workspaceID"); id != 0 {
		out, err := h.store.ProjectRates(c.Request.Context(), id)
		workspaceResult(c, out, err)
	}
}

func (h *WorkspaceHandler) setProjectRates(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	var in struct {
		Rates []workspace.ProjectRate `json:"rates" binding:"required,max=100,dive"`
	}
	if workspaceInput(c, &in) {
		workspaceResult(c, nil, h.store.SetProjectRates(c.Request.Context(), id, in.Rates))
	}
}

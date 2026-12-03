package handler

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/gin-gonic/gin"
)

// Member web sessions are only consumed by these routes.
func (h *WorkspaceHandler) RegisterMemberWeb(group *gin.RouterGroup, activateLimit, loginLimit gin.HandlerFunc) {
	group.POST("/activate", activateLimit, h.activateWorkspaceMember)
	group.POST("/login", loginLimit, h.loginWorkspaceMember)
	group.GET("/me", h.workspaceMemberOverview)
	group.GET("/usage", h.workspaceMemberUsage)
	group.GET("/keys", h.listMemberWebKeys)
	group.POST("/keys", h.issueMemberWebKey)
	group.POST("/logout", h.logoutWorkspaceMember)
}

func (h *WorkspaceHandler) inviteWorkspaceMember(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	if member := workspaceParam(c, "memberID"); member != 0 {
		out, err := h.store.InviteMember(c.Request.Context(), workspaceOwner(c), id, member)
		workspaceResult(c, out, err)
	}
}

func workspaceMemberInput(c *gin.Context, out any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(out); err != nil {
		response.BadRequest(c, "请检查子账户登录信息")
		return false
	}
	return true
}

func workspaceMemberSessionResult(c *gin.Context, session workspace.MemberWebSession, err error) {
	if err == nil {
		middleware.SetAuditActor(c, session.UserID, "")
	}
	workspaceResult(c, session, err)
}

func (h *WorkspaceHandler) activateWorkspaceMember(c *gin.Context) {
	var input struct {
		Token    string `json:"invite_token" binding:"required,max=72"`
		Password string `json:"password" binding:"required,max=72"`
	}
	if workspaceMemberInput(c, &input) {
		out, err := h.store.ActivateMember(c.Request.Context(), input.Token, input.Password)
		workspaceMemberSessionResult(c, out, err)
	}
}

func (h *WorkspaceHandler) loginWorkspaceMember(c *gin.Context) {
	var input struct {
		LoginCode string `json:"login_code" binding:"required,max=32"`
		Password  string `json:"password" binding:"required,max=72"`
	}
	if workspaceMemberInput(c, &input) {
		out, err := h.store.LoginMember(c.Request.Context(), input.LoginCode, input.Password)
		workspaceMemberSessionResult(c, out, err)
	}
}

func workspaceMemberBearer(c *gin.Context) string {
	scheme, token, ok := strings.Cut(c.GetHeader("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

func (h *WorkspaceHandler) workspaceMemberOverview(c *gin.Context) {
	out, err := h.store.MemberWebOverview(c.Request.Context(), workspaceMemberBearer(c))
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) workspaceMemberUsage(c *gin.Context) {
	before, model := workspaceQueryID(c, "before"), c.Query("model")
	if before < 0 || len(model) > 150 {
		response.BadRequest(c, "筛选条件无效")
		return
	}
	out, err := h.store.MemberWebUsage(c.Request.Context(), workspaceMemberBearer(c), before, model)
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) logoutWorkspaceMember(c *gin.Context) {
	err := h.store.LogoutMember(c.Request.Context(), workspaceMemberBearer(c))
	workspaceResult(c, gin.H{}, err)
}

func (h *WorkspaceHandler) listMemberWebKeys(c *gin.Context) {
	out, err := h.store.ListMemberWebKeys(c.Request.Context(), workspaceMemberBearer(c))
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) issueMemberWebKey(c *gin.Context) {
	var in workspaceKeyInput
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if workspaceInput(c, &in) {
		out, err := h.store.IssueMemberWebKey(c.Request.Context(), workspaceMemberBearer(c), in.GroupID, in.Name)
		workspaceResult(c, out, err)
	}
}

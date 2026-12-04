package handler

import (
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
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
	group.GET("/keys/:id", h.getMemberWebKey)
	group.PUT("/keys/:id", h.updateMemberWebKey)
	group.DELETE("/keys/:id", h.deleteMemberWebKey)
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
	c.Header("Cache-Control", "no-store")
	groups, keys, err := h.keys.ListWorkspaceMemberKeys(c.Request.Context(), workspaceMemberBearer(c))
	if response.ErrorFrom(c, err) {
		return
	}
	out := make([]*dto.APIKey, 0, len(keys))
	for i := range keys {
		out = append(out, workspaceMemberKeyDTO(c, &keys[i]))
	}
	response.Success(c, gin.H{"groups": groups, "keys": out})
}

func (h *WorkspaceHandler) issueMemberWebKey(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req CreateAPIKeyRequest
	if !workspaceInput(c, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || validateAPIKeyCreateRequest(req) != nil {
		response.BadRequest(c, "请检查密钥名称、额度和到期设置")
		return
	}
	key, err := h.keys.CreateWorkspaceMemberKey(c.Request.Context(), workspaceMemberBearer(c), req.serviceRequest())
	workspaceMemberKeyResult(c, key, err)
}

func (h *WorkspaceHandler) getMemberWebKey(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if id := workspaceParam(c, "id"); id != 0 {
		key, err := h.keys.GetWorkspaceMemberKey(c.Request.Context(), workspaceMemberBearer(c), id)
		workspaceMemberKeyResult(c, key, err)
	}
}

func (h *WorkspaceHandler) updateMemberWebKey(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id := workspaceParam(c, "id")
	if id == 0 {
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	var req UpdateAPIKeyRequest
	if !workspaceInput(c, &req) {
		return
	}
	if req.Name != "" {
		req.Name = strings.TrimSpace(req.Name)
		if req.Name == "" {
			response.BadRequest(c, "请输入密钥名称")
			return
		}
	}
	if validateAPIKeyUpdateRequest(req) != nil {
		response.BadRequest(c, "请检查密钥额度设置")
		return
	}
	svcReq, err := req.serviceRequest()
	if err != nil {
		response.BadRequest(c, "到期时间格式无效")
		return
	}
	key, err := h.keys.UpdateWorkspaceMemberKey(c.Request.Context(), workspaceMemberBearer(c), id, svcReq)
	workspaceMemberKeyResult(c, key, err)
}

func (h *WorkspaceHandler) deleteMemberWebKey(c *gin.Context) {
	if id := workspaceParam(c, "id"); id != 0 {
		err := h.keys.DeleteWorkspaceMemberKey(c.Request.Context(), workspaceMemberBearer(c), id)
		workspaceResult(c, gin.H{"message": "API key deleted successfully"}, err)
	}
}

func workspaceMemberKeyResult(c *gin.Context, key *service.APIKey, err error) {
	if !response.ErrorFrom(c, err) {
		response.Success(c, workspaceMemberKeyDTO(c, key))
	}
}

func workspaceMemberKeyDTO(c *gin.Context, key *service.APIKey) *dto.APIKey {
	out := dto.APIKeyFromService(key).Localized(c.GetHeader("Accept-Language"))
	out.User = nil
	out.Group = nil
	return out
}

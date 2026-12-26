package handler

import (
	"context"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/workspace"
	"github.com/gin-gonic/gin"
)

type WorkspaceHandler struct {
	store                 *workspace.Store
	keys                  *service.APIKeyService
	sendProjectInvitation func(context.Context, string, string, string) error
}

func NewWorkspaceHandler(store *workspace.Store, keys *service.APIKeyService) *WorkspaceHandler {
	return &WorkspaceHandler{store: store, keys: keys}
}

// The caller's JWT supplies the owner. No endpoint accepts an owner ID.
func (h *WorkspaceHandler) Register(group *gin.RouterGroup) {
	group.GET("", h.list)
	group.GET("/me", h.myProject)
	group.GET("/me/usage", h.myProjectUsage)
	group.DELETE("/me", h.leaveProject)
	group.POST("/invitations/:inviteID/accept", h.acceptProjectInvitation)
	group.POST("/invitations/:inviteID/resend", h.resendProjectInvitation)
	group.GET("/:workspaceID", h.overview(false))
	group.GET("/:workspaceID/usage", h.usage(false))
	group.GET("/:workspaceID/invitations", h.listProjectInvitations)
	group.POST("/:workspaceID/invitations", h.createProjectInvitation)
	group.DELETE("/:workspaceID/invitations/:inviteID", h.revokeProjectInvitation)
	group.PUT("/:workspaceID/members/:memberID", h.saveMember)
	group.PUT("/:workspaceID/members/:memberID/status", h.setStatus)
	group.DELETE("/:workspaceID/members/:memberID", h.deleteMember(false))
	group.POST("/:workspaceID/members/:memberID/invite", h.inviteWorkspaceMember)
	group.GET("/:workspaceID/members/:memberID/keys", h.listKeys)
	group.POST("/:workspaceID/members/:memberID/keys", h.issueKey)
	group.DELETE("/:workspaceID/members/:memberID/keys/:keyID", h.revokeKey)
	group.POST("/:workspaceID/grants", h.grant)
	group.DELETE("/:workspaceID/allocations/:allocationID", h.reclaim)
	group.DELETE("/:workspaceID/allocations/:allocationID/history", h.deleteAllocationRecord)
	group.DELETE("/:workspaceID/rules/:ruleID", h.cancelRule)
}

func (h *WorkspaceHandler) RegisterAdmin(group *gin.RouterGroup) {
	group.Use(h.requireAdmin)
	group.GET("", h.adminList)
	group.POST("", h.create)
	group.GET("/groups", h.groups)
	group.GET("/:workspaceID", h.overview(true))
	group.GET("/:workspaceID/usage", h.usage(true))
	group.GET("/:workspaceID/rates", h.getProjectRates)
	group.PUT("/:workspaceID/rates", h.setProjectRates)
	group.DELETE("/:workspaceID", h.deleteWorkspace)
	group.DELETE("/:workspaceID/members/:memberID", h.deleteMember(true))
}

func (h *WorkspaceHandler) requireAdmin(c *gin.Context) {
	role, _ := middleware.GetUserRoleFromContext(c)
	if role != service.RoleAdmin || c.GetString("auth_method") != service.AuditAuthMethodJWT {
		response.Forbidden(c, "仅通过账号登录的站点管理员可管理项目组")
		c.Abort()
		return
	}
	c.Next()
}

func workspaceOwner(c *gin.Context) int64 {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	return subject.UserID
}

func workspaceParam(c *gin.Context, name string) int64 {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "ID 无效")
		return 0
	}
	return id
}

func workspaceQueryID(c *gin.Context, name string) int64 {
	raw := c.Query(name)
	if raw == "" {
		return 0
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return -1
	}
	return id
}

func workspaceInput(c *gin.Context, value any) bool {
	if err := c.ShouldBindJSON(value); err != nil {
		response.BadRequest(c, "请检查填写的字段和额度")
		return false
	}
	return true
}

func workspaceResult(c *gin.Context, out any, err error) {
	if !response.ErrorFrom(c, err) {
		response.Success(c, out)
	}
}

func (h *WorkspaceHandler) list(c *gin.Context) {
	out, err := h.store.List(c.Request.Context(), workspaceOwner(c))
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) adminList(c *gin.Context) {
	out, err := h.store.ListAll(c.Request.Context())
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) groups(c *gin.Context) {
	out, err := h.store.Groups(c.Request.Context())
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) create(c *gin.Context) {
	var in workspace.CreateInput
	if !workspaceInput(c, &in) {
		return
	}
	out, err := h.store.Create(c.Request.Context(), in)
	workspaceResult(c, out, err)
}

func (h *WorkspaceHandler) readOwner(c *gin.Context, id int64, admin bool) (int64, error) {
	if admin {
		return h.store.OwnerID(c.Request.Context(), id)
	}
	return workspaceOwner(c), nil
}

func (h *WorkspaceHandler) overview(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := workspaceParam(c, "workspaceID")
		if id == 0 {
			return
		}
		ownerID, err := h.readOwner(c, id, admin)
		if response.ErrorFrom(c, err) {
			return
		}
		out, err := h.store.Overview(c.Request.Context(), ownerID, id)
		workspaceResult(c, out, err)
	}
}

func (h *WorkspaceHandler) usage(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := workspaceParam(c, "workspaceID")
		if id == 0 {
			return
		}
		member, before := workspaceQueryID(c, "member"), workspaceQueryID(c, "before")
		model := c.Query("model")
		if member < 0 || before < 0 || len(model) > 150 {
			response.BadRequest(c, "筛选条件无效")
			return
		}
		ownerID, err := h.readOwner(c, id, admin)
		if response.ErrorFrom(c, err) {
			return
		}
		out, err := h.store.Usage(c.Request.Context(), ownerID, id, member, before, model)
		workspaceResult(c, out, err)
	}
}

func (h *WorkspaceHandler) deleteWorkspace(c *gin.Context) {
	if id := workspaceParam(c, "workspaceID"); id != 0 {
		workspaceResult(c, nil, h.store.Delete(c.Request.Context(), id))
	}
}

func (h *WorkspaceHandler) saveMember(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	var member int64
	if c.Request.Method == http.MethodPut {
		member = workspaceParam(c, "memberID")
		if member == 0 {
			return
		}
	}
	var in workspace.MemberInput
	if !workspaceInput(c, &in) {
		return
	}
	out, err := h.store.SaveMember(c.Request.Context(), workspaceOwner(c), id, member, in)
	workspaceResult(c, gin.H{"id": out}, err)
}

func (h *WorkspaceHandler) setStatus(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	member := workspaceParam(c, "memberID")
	if member == 0 {
		return
	}
	var in struct {
		Active *bool `json:"active" binding:"required"`
	}
	if workspaceInput(c, &in) {
		workspaceResult(c, nil, h.store.SetActive(c.Request.Context(), workspaceOwner(c), id, member, *in.Active))
	}
}

func (h *WorkspaceHandler) listKeys(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	if member := workspaceParam(c, "memberID"); member != 0 {
		out, err := h.store.Keys(c.Request.Context(), workspaceOwner(c), id, member)
		workspaceResult(c, out, err)
	}
}

func (h *WorkspaceHandler) deleteMember(admin bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		id := workspaceParam(c, "workspaceID")
		if id == 0 {
			return
		}
		member := workspaceParam(c, "memberID")
		if member == 0 {
			return
		}
		ownerID, err := h.readOwner(c, id, admin)
		if response.ErrorFrom(c, err) {
			return
		}
		err = h.store.DeleteMember(c.Request.Context(), ownerID, id, member)
		if err == nil {
			h.keys.InvalidateAuthCacheByUserID(c.Request.Context(), member)
		}
		workspaceResult(c, nil, err)
	}
}

type workspaceKeyInput struct {
	GroupID int64  `json:"group_id" binding:"gt=0"`
	Name    string `json:"name" binding:"required,max=100"`
}

func (h *WorkspaceHandler) issueKey(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	member := workspaceParam(c, "memberID")
	if member == 0 {
		return
	}
	var in workspaceKeyInput
	if workspaceInput(c, &in) {
		out, err := h.store.IssueKey(c.Request.Context(), workspaceOwner(c), id, member, in.GroupID, in.Name)
		c.Header("Cache-Control", "no-store")
		workspaceResult(c, out, err)
	}
}

func (h *WorkspaceHandler) revokeKey(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	member := workspaceParam(c, "memberID")
	if member == 0 {
		return
	}
	keyID := workspaceParam(c, "keyID")
	if keyID == 0 {
		return
	}
	key, err := h.store.RevokeKey(c.Request.Context(), workspaceOwner(c), id, member, keyID)
	if err == nil {
		h.keys.InvalidateAuthCacheByKey(c.Request.Context(), key)
	}
	workspaceResult(c, nil, err)
}

func (h *WorkspaceHandler) grant(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	var in workspace.GrantInput
	if workspaceInput(c, &in) {
		workspaceResult(c, nil, h.store.Grant(c.Request.Context(), workspaceOwner(c), id, in))
	}
}

func (h *WorkspaceHandler) reclaim(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	if allocation := workspaceParam(c, "allocationID"); allocation != 0 {
		workspaceResult(c, nil, h.store.Reclaim(c.Request.Context(), workspaceOwner(c), id, allocation))
	}
}

func (h *WorkspaceHandler) deleteAllocationRecord(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	if allocation := workspaceParam(c, "allocationID"); allocation != 0 {
		workspaceResult(c, nil, h.store.DeleteAllocationRecord(c.Request.Context(), workspaceOwner(c), id, allocation))
	}
}

func (h *WorkspaceHandler) cancelRule(c *gin.Context) {
	id := workspaceParam(c, "workspaceID")
	if id == 0 {
		return
	}
	if rule := workspaceParam(c, "ruleID"); rule != 0 {
		workspaceResult(c, nil, h.store.CancelRule(c.Request.Context(), workspaceOwner(c), id, rule))
	}
}

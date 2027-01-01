package admin

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type GroupRebateHandler struct {
	rebates *service.GroupRebateService
	simple  bool
}

func NewGroupRebateHandler(rebates *service.GroupRebateService, cfg *config.Config) *GroupRebateHandler {
	return &GroupRebateHandler{rebates: rebates, simple: cfg != nil && cfg.RunMode == config.RunModeSimple}
}

func (h *GroupRebateHandler) Register(r *gin.RouterGroup) {
	if h.simple {
		return
	}
	r.GET("", h.List)
	r.POST("", h.Create)
	r.POST("/:id/cancel", h.Cancel)
}

func (h *GroupRebateHandler) List(c *gin.Context) {
	items, err := h.rebates.List(c.Request.Context())
	if response.ErrorFrom(c, err) {
		return
	}
	response.Success(c, items)
}

func (h *GroupRebateHandler) Create(c *gin.Context) {
	var in service.GroupRebateInput
	if err := c.ShouldBindJSON(&in); err != nil {
		response.BadRequest(c, "Invalid rebate campaign")
		return
	}
	id, err := h.rebates.Create(c.Request.Context(), in)
	if response.ErrorFrom(c, err) {
		return
	}
	response.Created(c, gin.H{"id": id})
}

func (h *GroupRebateHandler) Cancel(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid campaign ID")
		return
	}
	if response.ErrorFrom(c, h.rebates.Cancel(c.Request.Context(), id)) {
		return
	}
	response.Success(c, gin.H{"id": id})
}

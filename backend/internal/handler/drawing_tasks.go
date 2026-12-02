package handler

import (
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

func (h *DrawingHandler) Tasks(c *gin.Context) {
	user, ok := drawingUser(c)
	if !ok {
		return
	}
	status := c.Query("status")
	before, err := strconv.ParseInt(c.DefaultQuery("before", "0"), 10, 64)
	if err != nil || before < 0 || (status != "" && status != "processing" && status != "completed" && status != "failed") {
		response.BadRequest(c, "无效的任务筛选参数")
		return
	}
	page, err := h.store.Tasks(c.Request.Context(), user, status, before)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, page)
}

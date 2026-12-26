package handlers

import (
	"errors"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

type PluginHandler struct{ Service *service.PluginService }

func pluginResult(c *gin.Context, v any, err error) {
	c.Header("Cache-Control", "no-store")
	switch {
	case err == nil:
		utils.ApiSuccess(c, v, "")
	case errors.Is(err, service.ErrPluginChanged):
		utils.ApiError(c, 409, err.Error())
	case errors.Is(err, service.ErrPluginMissing):
		utils.ApiError(c, 404, err.Error())
	case errors.Is(err, service.ErrPluginInvalid):
		utils.ApiError(c, 400, err.Error())
	default:
		utils.ApiError(c, 503, "plugin registry is unavailable")
	}
}
func (h PluginHandler) List(c *gin.Context) {
	data, err := h.Service.List(c.Request.Context(), c.GetString("user_role"))
	pluginResult(c, data, err)
}
func (h PluginHandler) Catalog(c *gin.Context) {
	data, err := h.Service.Catalog(c.Request.Context())
	pluginResult(c, data, err)
}
func (h PluginHandler) Entry(c *gin.Context) {
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Security-Policy", "default-src 'none'; sandbox")
	html, err := h.Service.Entry(c.Request.Context(), c.Param("id"), c.GetString("user_role"), c.Query("digest"))
	pluginResult(c, gin.H{"html": html}, err)
}
func (h PluginHandler) Set(c *gin.Context) {
	var change service.PluginSwitch
	if !strictBody(c, &change, 2048) {
		pluginResult(c, nil, service.ErrPluginInvalid)
		return
	}
	uid, _, _, _ := auth.GetCurrentUser(c)
	data, err := h.Service.Set(c.Request.Context(), uid, c.Param("id"), change)
	if err == nil {
		c.Set("audit.object_name", data.ID)
		c.Set("audit.object_uid", data.Digest)
		decision := "disable"
		if data.Active {
			decision = "enable"
		}
		c.Set("audit.decision", decision)
	}
	pluginResult(c, data, err)
}

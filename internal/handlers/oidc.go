package handlers

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/ciliverse/cilikube/internal/service"
	"github.com/ciliverse/cilikube/pkg/auth"
	"github.com/ciliverse/cilikube/pkg/utils"
	"github.com/gin-gonic/gin"
)

type OIDCHandler struct {
	Service     *service.OIDCService
	RevokeToken string
}

func oidcResult(c *gin.Context, data any, err error) {
	c.Header("Cache-Control", "no-store")
	switch {
	case err == nil:
		utils.ApiSuccess(c, data, "")
	case errors.Is(err, service.ErrOIDCRule):
		utils.ApiError(c, 400, service.ErrOIDCRule.Error())
	case errors.Is(err, service.ErrOIDCRejected):
		utils.ApiError(c, 401, service.ErrOIDCRejected.Error())
	case errors.Is(err, service.ErrOIDCMapping):
		utils.ApiError(c, 403, service.ErrOIDCMapping.Error())
	case errors.Is(err, service.ErrOIDCRevision):
		utils.ApiError(c, 409, service.ErrOIDCRevision.Error())
	default:
		utils.ApiError(c, 503, service.ErrOIDCUnavailable.Error())
	}
}

func (h OIDCHandler) Info(c *gin.Context) {
	enabled, name := h.Service.Public()
	oidcResult(c, gin.H{"enabled": enabled, "name": name}, nil)
}

func (h OIDCHandler) SetCookie(c *gin.Context, value string, age int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("ck_oidc", value, age, "/api/v1/auth/oidc/callback", "", strings.HasPrefix(h.Service.Origin(), "https://"), true)
}

func (h OIDCHandler) Start(c *gin.Context) {
	if origin := c.GetHeader("Origin"); origin != "" && origin != h.Service.Origin() {
		oidcResult(c, nil, service.ErrOIDCRejected)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	target, browser, err := h.Service.Start(ctx)
	if err == nil {
		h.SetCookie(c, browser, 300)
	}
	oidcResult(c, gin.H{"url": target}, err)
}
func (h OIDCHandler) Callback(c *gin.Context) {
	var input service.OIDCResponse
	browser, err := c.Cookie("ck_oidc")
	if err != nil || (c.GetHeader("Origin") != "" && c.GetHeader("Origin") != h.Service.Origin()) ||
		c.ContentType() != "application/json" || !strictBody(c, &input, 16384) {
		oidcResult(c, nil, service.ErrOIDCRejected)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 18*time.Second)
	defer cancel()
	data, err := h.Service.Login(ctx, input, browser, auth.AuditClientIP(c), c.GetHeader("User-Agent"))
	h.SetCookie(c, "", -1)
	oidcResult(c, data, err)
}
func (h OIDCHandler) Settings(c *gin.Context) {
	result, err := h.Service.Settings(c.Request.Context())
	oidcResult(c, result, err)
}
func (h OIDCHandler) Check(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
	defer cancel()
	oidcResult(c, gin.H{"discovered": true}, h.Service.Check(ctx))
}
func (h OIDCHandler) Replace(c *gin.Context) {
	var input service.OIDCMappingInput
	if !strictBody(c, &input, 131072) {
		oidcResult(c, nil, service.ErrOIDCRule)
		return
	}
	err := h.Service.Replace(c.Request.Context(), input)
	if err != nil {
		oidcResult(c, nil, err)
		return
	}
	h.Settings(c)
}
func (h OIDCHandler) Revoke(c *gin.Context) {
	header := c.GetHeader("Authorization")
	var in struct {
		Issuer  string `json:"iss"`
		Subject string `json:"sub"`
	}
	if len(h.RevokeToken) < 32 || subtle.ConstantTimeCompare([]byte(header), []byte("Bearer "+h.RevokeToken)) != 1 ||
		!strictBody(c, &in, 4096) {
		oidcResult(c, nil, service.ErrOIDCRejected)
		return
	}
	oidcResult(c, gin.H{"accepted": true}, h.Service.Revoke(c.Request.Context(), in.Issuer, in.Subject))
}

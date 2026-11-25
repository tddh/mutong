package oauth2

import (
	"net/http"
	"net/url"

	"gitee.com/tddh/mutong/services/auth"
	"github.com/gin-gonic/gin"
	"github.com/ory/fosite"
)

type AuthorizeHandler struct {
	OAuth2 fosite.OAuth2Provider
}

func getUserIdentifier(c *gin.Context) string {
	if v, exists := c.Get("user_uuid"); exists {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	if v, exists := c.Get("user_id"); exists {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func (h *AuthorizeHandler) HandleAuthorize(c *gin.Context) {
	// 授权端点必须认证资源所有者（RFC 6749 §3.1）：GET（浏览器）跳登录页并保留
	// 原始 URL；匿名 POST 直接 401，杜绝空 subject 授权码签发。
	userID := getUserIdentifier(c)
	if userID == "" {
		if c.Request.Method == http.MethodGet {
			c.Redirect(http.StatusFound, "/view/login.html?redirect="+url.QueryEscape(c.Request.URL.String()))
			return
		}
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return
	}
	h.handleAuthorizeResponse(c, userID)
}

func (h *AuthorizeHandler) handleAuthorizeResponse(c *gin.Context, userID string) {
	ctx := c.Request.Context()
	ar, err := h.OAuth2.NewAuthorizeRequest(ctx, c.Request)
	if err != nil {
		h.OAuth2.WriteAuthorizeError(ctx, c.Writer, ar, err)
		return
	}

	// fosite 不自动授予 scope：请求 scope 已按客户端预注册白名单校验通过，
	// 这里显式授予（首方客户端隐式同意；交互式 consent 为后续功能）。
	// 不授予则 token 恒为空 scope、offline_access 缺失导致永不签发 refresh token。
	for _, scope := range ar.GetRequestedScopes() {
		ar.GrantScope(scope)
	}

	session := auth.NewMutongSession(userID)
	resp, err := h.OAuth2.NewAuthorizeResponse(ctx, ar, session)
	if err != nil {
		h.OAuth2.WriteAuthorizeError(ctx, c.Writer, ar, err)
		return
	}
	h.OAuth2.WriteAuthorizeResponse(ctx, c.Writer, ar, resp)
}

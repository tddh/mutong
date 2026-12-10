package controllers

import (
	"fmt"
	"net/http"
	"strings"

	auth "gitee.com/tddh/mutong/services/auth"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

// actionForRequest maps an HTTP request to the policy action vocabulary.
// Destructive surfaces are treated as execute even when they use GET (the
// terminal WebSocket is the notable case).
func actionForRequest(ctx *gin.Context) string {
	path := ctx.Request.URL.Path
	switch {
	case strings.HasPrefix(path, "/api/v1/terminal/ws"),
		strings.HasPrefix(path, "/api/v1/executor/"),
		strings.HasPrefix(path, "/api/v1/diagnosis/mcp/tool/"):
		return "execute"
	}
	// Grafana 看板取数走 POST /api/ds/query（及 datasource 代理查询），语义是只读；
	// 按方法判 write 会把 viewer 角色挡成 403 → 看板"无数据"（2026-12-10 线上实测）。
	if strings.HasPrefix(path, "/grafana/api/ds/query") ||
		strings.HasPrefix(path, "/grafana/api/datasources/proxy/") {
		return "read"
	}

	switch ctx.Request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return "read"
	default:
		return "write"
	}
}

// CasbinMiddleware enforces role-based access control. In shadow mode it only
// logs denials, which allows a safe rollout; enforce mode aborts with 403.
func CasbinMiddleware(logger *zap.Logger) gin.HandlerFunc {
	return func(ctx *gin.Context) {
		if auth.GetRBACMode() == auth.RBACOff {
			ctx.Next()
			return
		}

		// Public routes carry no identity by design (RequireAuthMiddleware lets
		// them through); RBAC does not apply to them.
		if isPublicPath(ctx.Request.URL.Path) {
			ctx.Next()
			return
		}

		uid := GetUserUUID(ctx)
		if uid == "" {
			// A non-public route without a verified user_uuid must never be
			// allowed through, regardless of shadow/enforce mode: this is a
			// missing identity, not a policy decision.
			if logger != nil {
				logger.Warn("RBAC denied: missing user identity",
					zap.String("path", ctx.Request.URL.Path))
			}
			ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "permission denied"})
			return
		}

		action := actionForRequest(ctx)
		allowed, err := auth.Enforce(uid, ctx.Request.URL.Path, action)
		if err == nil && allowed {
			ctx.Next()
			return
		}

		if logger != nil {
			logger.Warn("RBAC denied",
				zap.String("user", uid),
				zap.String("path", ctx.Request.URL.Path),
				zap.String("action", action),
				zap.String("mode", auth.GetRBACMode()),
				zap.Error(err))
		}

		if auth.GetRBACMode() == auth.RBACShadow {
			ctx.Next()
			return
		}

		ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "permission denied"})
	}
}

// RequireRole aborts unless the authenticated user has one of the given roles.
// It complements Casbin for surfaces where a role check is clearer than a
// path-based policy.
func RequireRole(roles ...string) gin.HandlerFunc {
	allowed := make(map[string]bool, len(roles))
	for _, r := range roles {
		allowed[r] = true
	}
	return func(ctx *gin.Context) {
		if auth.GetRBACMode() == auth.RBACOff {
			ctx.Next()
			return
		}
		role := GetUserRole(ctx)
		if !allowed[role] {
			ctx.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"error": fmt.Sprintf("role %q is not permitted for this operation", role),
			})
			return
		}
		ctx.Next()
	}
}

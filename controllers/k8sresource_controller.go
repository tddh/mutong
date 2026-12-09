package controllers

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"gitee.com/tddh/mutong/interfaces"
	"github.com/gin-gonic/gin"
)

type K8sResourceController struct {
	K8sResourceSvc interfaces.K8sResourceInterface
	// AllowSecretReveal 由配置注入（kubernetes.allowSecretReveal，默认 false）。
	AllowSecretReveal bool

	revealMu   sync.Mutex
	revealHits map[string][]time.Time
}

func NewK8sResourceController(K8sResourceSvc interfaces.K8sResourceInterface) *K8sResourceController {
	return &K8sResourceController{K8sResourceSvc: K8sResourceSvc, revealHits: map[string][]time.Time{}}
}

// allowRevealRate 每用户 10 次/分（规划 N2 独立限流桶）。
func (ct *K8sResourceController) allowRevealRate(user string) bool {
	ct.revealMu.Lock()
	defer ct.revealMu.Unlock()
	now := time.Now()
	hits := ct.revealHits[user]
	kept := hits[:0]
	for _, t := range hits {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	if len(kept) >= 10 {
		ct.revealHits[user] = kept
		return false
	}
	ct.revealHits[user] = append(kept, now)
	return true
}

func (ct *K8sResourceController) RegisterK8sResourceRoutes(app *gin.Engine) {
	// 具体路径必须在通配符之前注册，否则会被覆盖
	app.GET("/api/v1/k8s/resources/graph/nodes", ct.GetAllResources)
	app.GET("/api/v1/k8s/resources/graph/edges", ct.GetAllRelationships)
	app.GET("/api/v1/k8s/resources/graph/metadata", ct.GetKindsAndNamespaces)
	app.GET("/api/v1/k8s/resources/graph/search", ct.SearchResourceRelationship)
	app.GET("/api/v1/k8s/resources/graph/suggest", ct.SuggestResources)
	app.GET("/api/v1/k8s/resources/graph/resource-define", ct.GetResourceDefine)
	// live 实时读取（绕开图快照）；Secret reveal 门控在 GetLive 内
	app.GET("/api/v1/k8s/resources/live/list", ct.ListLive)
	app.GET("/api/v1/k8s/resources/live/get", ct.GetLive)
	// 通配符路由放最后
	app.GET("/api/v1/k8s/resources/:name", ct.GetAll)
}

func (ct *K8sResourceController) reqCtx(c *gin.Context) interfaces.RequestContext {
	return interfaces.RequestContext{
		TraceID:     c.GetHeader("X-Trace-ID"),
		QueryParams: extractQueryParams(c),
	}
}

// ListLive 实时列表：kind 必填，namespace/cluster/limit 可选。
func (ct *K8sResourceController) ListLive(c *gin.Context) {
	result, err := ct.K8sResourceSvc.ListLiveResources(ct.reqCtx(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

// GetLive 实时详情。reveal=true 仅 Secret 且 admin+配置开关+限流通过才放行；
// 所有 reveal 请求（含拒绝）落审计，只记元数据不记明文。
func (ct *K8sResourceController) GetLive(c *gin.Context) {
	rc := ct.reqCtx(c)
	reveal := strings.EqualFold(rc.Query("reveal"), "true")
	kind := rc.Query("kind")
	if reveal {
		user := GetUserUUID(c)
		ns, name, cluster := rc.Query("namespace"), rc.Query("name"), rc.Query("cluster")
		ip := c.ClientIP()
		switch {
		case !strings.EqualFold(kind, "Secret"):
			ct.K8sResourceSvc.SecretRevealAudit(user, kind, ns, name, cluster, ip, false, "reveal only applies to Secret")
			c.JSON(http.StatusBadRequest, gin.H{"error": "reveal 仅适用于 Secret"})
			return
		case GetUserRole(c) != "admin":
			ct.K8sResourceSvc.SecretRevealAudit(user, kind, ns, name, cluster, ip, false, "role not admin")
			c.JSON(http.StatusForbidden, gin.H{"error": "secret reveal requires admin"})
			return
		case !ct.AllowSecretReveal:
			ct.K8sResourceSvc.SecretRevealAudit(user, kind, ns, name, cluster, ip, false, "allowSecretReveal disabled")
			c.JSON(http.StatusForbidden, gin.H{"error": "secret reveal disabled by config (kubernetes.allowSecretReveal)"})
			return
		case !ct.allowRevealRate(user):
			ct.K8sResourceSvc.SecretRevealAudit(user, kind, ns, name, cluster, ip, false, "rate limited")
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "secret reveal rate limit exceeded (10/min)"})
			return
		}
		ct.K8sResourceSvc.SecretRevealAudit(user, kind, ns, name, cluster, ip, true, "granted")
	}
	result, err := ct.K8sResourceSvc.GetLiveResource(rc, reveal)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (ct *K8sResourceController) GetAll(c *gin.Context) {
	result, err := ct.K8sResourceSvc.Get(ct.reqCtx(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (ct *K8sResourceController) Collect(clusterName string) {
	ct.K8sResourceSvc.Collect(clusterName)
}

func (ct *K8sResourceController) CollectWithContext(ctx context.Context, clusterName string) {
	ct.K8sResourceSvc.CollectWithContext(ctx, clusterName)
}

func (ct *K8sResourceController) ConsumeKafkaMessages() {
	ct.K8sResourceSvc.ConsumeKafkaMessages()
}

func (ct *K8sResourceController) ConsumeKafkaMessagesWithContext(ctx context.Context) {
	ct.K8sResourceSvc.ConsumeKafkaMessagesWithContext(ctx)
}

func (ct *K8sResourceController) Relationship(clusterName string) {
	ct.K8sResourceSvc.Relationship("")
}

func (ct *K8sResourceController) GetAllResources(c *gin.Context) {
	result, err := ct.K8sResourceSvc.GetAllResources(ct.reqCtx(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (ct *K8sResourceController) GetAllRelationships(c *gin.Context) {
	result, err := ct.K8sResourceSvc.GetAllRelationships(ct.reqCtx(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (ct *K8sResourceController) SearchResourceRelationship(c *gin.Context) {
	if c.Query("resourceId") == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "resourceId is required"})
		return
	}
	result, err := ct.K8sResourceSvc.SearchResourceRelationship(ct.reqCtx(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (ct *K8sResourceController) GetResourceDefine(c *gin.Context) {
	result, err := ct.K8sResourceSvc.GetResourceDefine(ct.reqCtx(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (ct *K8sResourceController) SuggestResources(c *gin.Context) {
	result, err := ct.K8sResourceSvc.SuggestResources(ct.reqCtx(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

func (ct *K8sResourceController) GetKindsAndNamespaces(c *gin.Context) {
	result, err := ct.K8sResourceSvc.GetKindsAndNamespaces(ct.reqCtx(c))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, result)
}

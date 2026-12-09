package services

import (
	"context"
	"fmt"
	"time"

	"gitee.com/tddh/mutong/interfaces"
	"gitee.com/tddh/mutong/pkg/k8sgvr"
	maudit "gitee.com/tddh/mutong/models/audit"
	"go.uber.org/zap"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// 实时读取 K8s 资源（绕开图快照）。
// Secret 一律脱敏（只留 keys/类型）；reveal 门控在 controller 层（N2）。
type liveListResult struct {
	Items      []map[string]interface{} `json:"items"`
	TotalCount int                      `json:"totalCount"`
}

// liveClient 取指定 cluster 的 dynamic client；空名用默认 context。
func (d *K8sResoureService) liveClient(clusterName string) (dynamic.Interface, string, error) {
	n := clusterName
	if n == "" {
		n = d.cluster.Context
	}
	if n == "" || d.cluster.K8sClusterClient[n] == nil {
		return nil, n, fmt.Errorf("cluster %q not configured", n)
	}
	c, err := dynamic.NewForConfig(d.cluster.K8sClusterClient[n].RootRestConfig)
	if err != nil {
		return nil, n, fmt.Errorf("create dynamic client: %w", err)
	}
	return c, n, nil
}

// resolveGVR 内置 Kind 直接映射；CRD 走 discovery（与 mcp resolveCRDGVR 同语义）。
func (d *K8sResoureService) resolveGVR(clusterName, kind, apiGroup, apiVersion string) (schema.GroupVersionResource, error) {
	if gvr, ok := k8sgvr.ForKind(kind); ok {
		return gvr, nil
	}
	cc := d.cluster.K8sClusterClient[clusterName]
	if cc == nil || cc.RootDiscoveryClient == nil {
		return schema.GroupVersionResource{}, fmt.Errorf("discovery 不可用，无法解析 CRD %s", kind)
	}
	lists, err := cc.RootDiscoveryClient.ServerPreferredResources()
	if err != nil && len(lists) == 0 {
		return schema.GroupVersionResource{}, fmt.Errorf("discovery 失败: %w", err)
	}
	for _, l := range lists {
		if l == nil {
			continue
		}
		gv, perr := schema.ParseGroupVersion(l.GroupVersion)
		if perr != nil {
			continue
		}
		if apiGroup != "" && gv.Group != apiGroup {
			continue
		}
		if apiVersion != "" && gv.Version != apiVersion {
			continue
		}
		for _, r := range l.APIResources {
			if r.Kind == kind {
				return gv.WithResource(r.Name), nil
			}
		}
	}
	return schema.GroupVersionResource{}, fmt.Errorf("discovery 未找到 kind=%s (group=%s version=%s)", kind, apiGroup, apiVersion)
}

// ListLiveResources 实时列表：只返回摘要（name/ns/labels/创建时间），不带 define。
func (d *K8sResoureService) ListLiveResources(reqCtx interfaces.RequestContext) (interface{}, error) {
	kind := k8sgvr.NormalizeKind(reqCtx.Query("kind"))
	if kind == "" {
		return nil, fmt.Errorf("kind is required")
	}
	ns := reqCtx.Query("namespace")
	limit := 200
	if v := reqCtx.Query("limit"); v != "" {
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 1000 {
		limit = 1000
	}
	client, cn, err := d.liveClient(reqCtx.Query("cluster"))
	if err != nil {
		return nil, err
	}
	gvr, err := d.resolveGVR(cn, kind, reqCtx.Query("api_group"), reqCtx.Query("api_version"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var list *unstructured.UnstructuredList
	if ns != "" && !k8sgvr.IsClusterScoped(kind) {
		list, err = client.Resource(gvr).Namespace(ns).List(ctx, metav1.ListOptions{Limit: int64(limit)})
	} else {
		list, err = client.Resource(gvr).List(ctx, metav1.ListOptions{Limit: int64(limit)})
	}
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", kind, err)
	}
	items := make([]map[string]interface{}, 0, len(list.Items))
	for i := range list.Items {
		u := &list.Items[i]
		items = append(items, map[string]interface{}{
			"name":              u.GetName(),
			"namespace":         u.GetNamespace(),
			"kind":              kind,
			"labels":            u.GetLabels(),
			"creationTimestamp": u.GetCreationTimestamp().Time,
		})
	}
	// Limit 截断时 K8s 返回 remainingItemCount，据此给出真实总数（CLI 提示截断）。
	total := len(items)
	if rem := list.GetRemainingItemCount(); rem != nil && *rem > 0 {
		total += int(*rem)
	}
	return liveListResult{Items: items, TotalCount: total}, nil
}

// GetLiveResource 实时详情：返回完整 define；Secret 默认只留 keys/类型。
// reveal 由 controller 校验后传入（仅 Secret 且 admin+开关 才可为 true）。
func (d *K8sResoureService) GetLiveResource(reqCtx interfaces.RequestContext, reveal bool) (interface{}, error) {
	kind := k8sgvr.NormalizeKind(reqCtx.Query("kind"))
	name := reqCtx.Query("name")
	if kind == "" || name == "" {
		return nil, fmt.Errorf("kind and name are required")
	}
	ns := reqCtx.Query("namespace")
	if ns == "" && !k8sgvr.IsClusterScoped(kind) {
		return nil, fmt.Errorf("namespace is required for %s", kind)
	}
	client, cn, err := d.liveClient(reqCtx.Query("cluster"))
	if err != nil {
		return nil, err
	}
	gvr, err := d.resolveGVR(cn, kind, reqCtx.Query("api_group"), reqCtx.Query("api_version"))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var u *unstructured.Unstructured
	if ns != "" && !k8sgvr.IsClusterScoped(kind) {
		u, err = client.Resource(gvr).Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	} else {
		u, err = client.Resource(gvr).Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("resource not found: %s/%s/%s", kind, ns, name)
		}
		return nil, fmt.Errorf("get %s: %w", kind, err)
	}
	obj := u.Object
	if kind == "Secret" && !reveal {
		obj = redactSecretObject(obj)
	}
	return map[string]interface{}{"resource_define": obj}, nil
}

// redactSecretObject 删除 data/stringData，替换为 keys 列表（只暴露键名，不暴露值）。
func redactSecretObject(obj map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(obj))
	for k, v := range obj {
		out[k] = v
	}
	keys := []string{}
	if data, ok := out["data"].(map[string]interface{}); ok {
		for k := range data {
			keys = append(keys, k)
		}
	}
	if sd, ok := out["stringData"].(map[string]interface{}); ok {
		for k := range sd {
			keys = append(keys, k)
		}
	}
	delete(out, "data")
	delete(out, "stringData")
	out["data_keys"] = keys
	return out
}

// SecretRevealAudit 记录 reveal 请求（含拒绝），只记元数据不记值。
// 有 PG 时落 secret_access_audit 表（可查询），无 PG 或建表失败降级为日志。
func (d *K8sResoureService) SecretRevealAudit(userUUID, kind, ns, name, cluster, clientIP string, allowed bool, reason string) {
	d.logger.Info("secret_reveal_audit",
		zap.String("user_uuid", userUUID),
		zap.String("kind", kind),
		zap.String("namespace", ns),
		zap.String("name", name),
		zap.String("cluster", cluster),
		zap.String("client_ip", clientIP),
		zap.Bool("allowed", allowed),
		zap.String("reason", reason),
	)
	if d.cfg == nil || d.cfg.DB == nil {
		return
	}
	d.secretAuditOnce.Do(func() {
		d.secretAuditErr = d.cfg.DB.AutoMigrate(&maudit.SecretAccessAudit{})
		if d.secretAuditErr != nil {
			d.logger.Warn("secret_access_audit migrate failed, falling back to log-only audit", zap.Error(d.secretAuditErr))
		}
	})
	if d.secretAuditErr != nil {
		return
	}
	row := maudit.SecretAccessAudit{
		UserUUID:  userUUID,
		Kind:      kind,
		Namespace: ns,
		Name:      name,
		Cluster:   cluster,
		ClientIP:  clientIP,
		Allowed:   allowed,
		Reason:    reason,
		Timestamp: time.Now(),
	}
	if err := d.cfg.DB.Create(&row).Error; err != nil {
		d.logger.Warn("secret_access_audit persist failed", zap.Error(err))
	}
}

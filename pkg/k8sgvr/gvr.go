// Package k8sgvr 是 Kind ↔ GroupVersionResource 的唯一映射源。
// mcp 工具、实时资源读取、Kind 校验共用，避免各写一份 switch 漂移（规划 N1 步骤 1）。
package k8sgvr

import "k8s.io/apimachinery/pkg/runtime/schema"

// builtin 覆盖平台已建模的内置 Kind。
var builtin = map[string]schema.GroupVersionResource{
	"Pod":                   {Group: "", Version: "v1", Resource: "pods"},
	"Service":               {Group: "", Version: "v1", Resource: "services"},
	"Node":                  {Group: "", Version: "v1", Resource: "nodes"},
	"ConfigMap":             {Group: "", Version: "v1", Resource: "configmaps"},
	"Secret":                {Group: "", Version: "v1", Resource: "secrets"},
	"PersistentVolumeClaim": {Group: "", Version: "v1", Resource: "persistentvolumeclaims"},
	"PersistentVolume":      {Group: "", Version: "v1", Resource: "persistentvolumes"},
	"ServiceAccount":        {Group: "", Version: "v1", Resource: "serviceaccounts"},
	"Namespace":             {Group: "", Version: "v1", Resource: "namespaces"},
	"Deployment":            {Group: "apps", Version: "v1", Resource: "deployments"},
	"StatefulSet":           {Group: "apps", Version: "v1", Resource: "statefulsets"},
	"DaemonSet":             {Group: "apps", Version: "v1", Resource: "daemonsets"},
	"ReplicaSet":            {Group: "apps", Version: "v1", Resource: "replicasets"},
	"Ingress":               {Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"},
	"Job":                   {Group: "batch", Version: "v1", Resource: "jobs"},
	"CronJob":               {Group: "batch", Version: "v1", Resource: "cronjobs"},
}

// ForKind 返回内置 Kind 的 GVR；CRD 走 discovery 解析（调用方负责）。
func ForKind(kind string) (schema.GroupVersionResource, bool) {
	gvr, ok := builtin[kind]
	return gvr, ok
}

// clusterScoped 为集群级（非 namespaced）Kind 集合。
var clusterScoped = map[string]bool{
	"Node":                     true,
	"Namespace":                true,
	"PersistentVolume":         true,
	"ClusterRole":              true,
	"ClusterRoleBinding":       true,
	"StorageClass":             true,
	"CustomResourceDefinition": true,
}

// IsClusterScoped 判断 Kind 是否集群级（namespace 参数可省）。
func IsClusterScoped(kind string) bool { return clusterScoped[kind] }

// Aliases 是历史别名（图 sanitizer 用 PVC/PV 短名）→ 规范 Kind。
var aliases = map[string]string{
	"PVC": "PersistentVolumeClaim",
	"PV":  "PersistentVolume",
}

// NormalizeKind 归一别名；未知名原样返回（由调用方校验）。
func NormalizeKind(kind string) string {
	if k, ok := aliases[kind]; ok {
		return k
	}
	return kind
}

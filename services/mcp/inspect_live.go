package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"gitee.com/tddh/mutong/pkg/k8sgvr"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
)

// WithDynamicClient 注入 dynamic client（inspect_resource 任意 Kind 分支用）。
func (s *Server) WithDynamicClient(cfg *rest.Config) *Server {
	if cfg == nil {
		return s
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		s.logger.Warn("dynamic client init failed, inspect_resource 任意 Kind 分支不可用")
		return s
	}
	s.dynamicClient = dyn
	return s
}

// inspectLiveKind 是 inspect_resource 的任意 Kind 分支（N1 步骤 4）：
// 内置 Kind 直接映射 GVR，CRD 走 discovery；dynamic client 实时读取完整定义。
// Secret 强制脱敏（只给 keys），MCP/LLM 上下文永不出现明文。
func (s *Server) inspectLiveKind(ctx context.Context, kind, name, namespace, apiGroup, apiVersion string) (string, error) {
	kind = k8sgvr.NormalizeKind(kind)
	if s.dynamicClient == nil {
		return "", fmt.Errorf("不支持的资源类型: %s（dynamic client 未配置，任意 Kind 实时读取不可用）", kind)
	}
	gvr, ok := k8sgvr.ForKind(kind)
	if !ok {
		resolved, err := s.resolveCRDGVR(apiGroup, kind, apiVersion)
		if err != nil {
			return "", fmt.Errorf("不支持的资源类型: %s（%v）", kind, err)
		}
		gvr = resolved
	}
	if namespace == "" && !k8sgvr.IsClusterScoped(kind) {
		return "", fmt.Errorf("namespace is required for %s", kind)
	}
	var u *unstructured.Unstructured
	var err error
	if namespace != "" && !k8sgvr.IsClusterScoped(kind) {
		u, err = s.dynamicClient.Resource(gvr).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
	} else {
		u, err = s.dynamicClient.Resource(gvr).Get(ctx, name, metav1.GetOptions{})
	}
	if err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Sprintf("%s/%s 在 K8s API 中不存在（可能已删除或名称有误）。这是终态，请勿换参数重复查询。\n", kind, name), nil
		}
		return "", fmt.Errorf("获取 %s 失败: %w", kind, err)
	}

	obj := u.Object
	if kind == "Secret" {
		obj = redactSecretForTool(obj)
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return "", fmt.Errorf("序列化 %s 失败: %w", kind, err)
	}
	const maxLen = 6000
	out := string(data)
	if len(out) > maxLen {
		out = out[:maxLen] + "\n...(已截断)"
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("实时定义（K8s API，非图快照）:\n%s\n", out))
	if kind == "Secret" {
		sb.WriteString("\n注意：Secret 内容已脱敏，只返回 data_keys；明文读取需 admin 走 live REST 端点并开启 allowSecretReveal。\n")
	}
	return sb.String(), nil
}

// redactSecretForTool 删除 data/stringData，只保留键名（工具输出永不带明文）。
func redactSecretForTool(obj map[string]interface{}) map[string]interface{} {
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

package mcp

import (
	"context"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

func newInspectLiveServer(objs ...runtime.Object) *Server {
	scheme := runtime.NewScheme()
	gvr := schema.GroupVersionResource{Version: "v1", Resource: "configmaps"}
	secretGVR := schema.GroupVersionResource{Version: "v1", Resource: "secrets"}
	listKinds := map[schema.GroupVersionResource]string{
		gvr:       "ConfigMapList",
		secretGVR: "SecretList",
	}
	return &Server{
		logger:        ownershipTestLogger{},
		tools:         map[string]ToolHandler{},
		dynamicClient: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, listKinds, objs...),
	}
}

// N1 步骤 4：inspect_resource 对 ConfigMap 返回实时完整内容（含 data 文本）。
func TestInspectResourceConfigMapContent(t *testing.T) {
	cm := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata": map[string]interface{}{
			"name": "nats-config", "namespace": "runai-backend",
		},
		"data": map[string]interface{}{"routes": "nats://nats-0:6222,nats://nats-1:6222,nats://nats-2:6222"},
	}}
	s := newInspectLiveServer(cm)

	out, err := s.handleInspectResource(context.Background(), map[string]string{
		"resource_type": "ConfigMap", "resource_name": "nats-config", "namespace": "runai-backend",
	})
	if err != nil {
		t.Fatalf("inspect ConfigMap: %v", err)
	}
	if !strings.Contains(out, "nats://nats-2:6222") {
		t.Fatalf("cm 内容缺失: %s", out)
	}
}

// Secret 经工具读取必须脱敏：只给 keys，明文永不进 LLM 上下文。
func TestInspectResourceSecretRedacted(t *testing.T) {
	secret := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1",
		"kind":       "Secret",
		"metadata": map[string]interface{}{
			"name": "nats-auth", "namespace": "runai-backend",
		},
		"type": "Opaque",
		"data": map[string]interface{}{"password": "c3VwZXJzZWNyZXQ="},
	}}
	s := newInspectLiveServer(secret)

	out, err := s.handleInspectResource(context.Background(), map[string]string{
		"resource_type": "Secret", "resource_name": "nats-auth", "namespace": "runai-backend",
	})
	if err != nil {
		t.Fatalf("inspect Secret: %v", err)
	}
	if strings.Contains(out, "c3VwZXJzZWNyZXQ=") {
		t.Fatalf("Secret 明文泄漏到工具输出: %s", out)
	}
	if !strings.Contains(out, "data_keys") || !strings.Contains(out, "password") {
		t.Fatalf("应返回键名: %s", out)
	}
}

// 不存在的资源给终态结论，不返回错误（避免模型换参数重试）。
func TestInspectResourceLiveNotFound(t *testing.T) {
	s := newInspectLiveServer()
	out, err := s.handleInspectResource(context.Background(), map[string]string{
		"resource_type": "ConfigMap", "resource_name": "absent", "namespace": "default",
	})
	if err != nil {
		t.Fatalf("NotFound 应为终态结论而非错误: %v", err)
	}
	if !strings.Contains(out, "不存在") {
		t.Fatalf("终态结论缺失: %s", out)
	}
}

var _ = metav1.GetOptions{}
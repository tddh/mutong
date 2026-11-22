package executor

import (
	"context"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	ex "gitee.com/tddh/mutong/models/executor"
)

func TestDeletePod_BarePodRejected(t *testing.T) {
	pod := runningPod("default", "bare-pod")
	pod.OwnerReferences = nil // 显式构造裸 Pod（无控制器）
	e := newSecurityTestExecutor(t, executorConf(false, nil), pod)
	err := e.deletePod(context.Background(), "default", "bare-pod")
	if err == nil || !strings.Contains(err.Error(), "bare Pod") {
		t.Fatalf("bare Pod deletion must be rejected, got %v", err)
	}
	if _, getErr := e.k8sClient.CoreV1().Pods("default").Get(context.Background(), "bare-pod", metav1.GetOptions{}); getErr != nil {
		t.Fatal("rejected delete must not remove the Pod")
	}
}

func TestDeletePod_ControlledPodAllowed(t *testing.T) {
	pod := runningPod("default", "owned-pod")
	pod.OwnerReferences = []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "api-abc", APIVersion: "apps/v1", UID: "uid-1"}}
	e := newSecurityTestExecutor(t, executorConf(false, nil), pod)
	if err := e.deletePod(context.Background(), "default", "owned-pod"); err != nil {
		t.Fatalf("controlled Pod deletion should succeed: %v", err)
	}
}

func twoContainerDeployment() *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: "api", Namespace: "default"},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{Name: "app", Image: "app:v1"},
						{Name: "sidecar", Image: "sidecar:v1"},
					},
				},
			},
		},
	}
}

func TestFindContainerIndex(t *testing.T) {
	deploy := twoContainerDeployment()
	if idx, err := findContainerIndex(deploy, ""); err != nil || idx != 0 {
		t.Fatalf("empty name should default to 0, got %d %v", idx, err)
	}
	if idx, err := findContainerIndex(deploy, "sidecar"); err != nil || idx != 1 {
		t.Fatalf("sidecar should resolve to 1, got %d %v", idx, err)
	}
	if _, err := findContainerIndex(deploy, "ghost"); err == nil {
		t.Fatal("missing container must error, not silently fall back to first")
	}
}

func TestParseResourceLimits_InvalidQuantityRejected(t *testing.T) {
	e := newSecurityTestExecutor(t, executorConf(false, nil))
	c := &corev1.Container{Name: "app"}
	err := e.parseResourceLimitsFromConfig(map[string]string{"cpu_limit": "not-a-quantity"}, c)
	if err == nil {
		t.Fatal("invalid quantity must error, not set zero limit")
	}
	if len(c.Resources.Limits) != 0 {
		t.Fatal("failed parse must not mutate resources")
	}
	if err := e.parseResourceLimitsFromConfig(map[string]string{"memory_limit": "512Mi", "cpu_request": "100m"}, c); err != nil {
		t.Fatalf("valid quantities should apply: %v", err)
	}
	if c.Resources.Limits.Memory().String() != "512Mi" {
		t.Fatalf("memory limit not applied: %v", c.Resources.Limits)
	}
}

func TestUpdateResourceLimits_ContainerMismatchNoMutation(t *testing.T) {
	deploy := twoContainerDeployment()
	e := newSecurityTestExecutor(t, executorConf(false, nil), deploy)
	plan := ex.ExecutionPlan{
		Action:        ex.ActionUpdateResourceLimits,
		Namespace:     "default",
		ResourceName:  "api",
		ContainerName: "ghost",
		ConfigData:    map[string]string{"cpu_limit": "2"},
	}
	err := e.executeUpdateResourceLimits(context.Background(), plan)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("container mismatch must error, got %v", err)
	}
	got, _ := e.k8sClient.AppsV1().Deployments("default").Get(context.Background(), "api", metav1.GetOptions{})
	if len(got.Spec.Template.Spec.Containers[0].Resources.Limits) != 0 {
		t.Fatal("mismatched container name must not mutate the first container")
	}
}

func TestUpdateDeploymentImage_ContainerMismatchNoMutation(t *testing.T) {
	deploy := twoContainerDeployment()
	e := newSecurityTestExecutor(t, executorConf(false, nil), deploy)
	plan := ex.ExecutionPlan{
		Action:        ex.ActionUpdateDeploymentImage,
		Namespace:     "default",
		ResourceName:  "api",
		ContainerName: "ghost",
		Image:         "app:v2",
	}
	if err := e.executeUpdateDeploymentImage(context.Background(), plan); err == nil {
		t.Fatal("container mismatch must error")
	}
	got, _ := e.k8sClient.AppsV1().Deployments("default").Get(context.Background(), "api", metav1.GetOptions{})
	if got.Spec.Template.Spec.Containers[0].Image != "app:v1" {
		t.Fatal("mismatched container name must not change the first container image")
	}
}

func TestMarkApproved_WritebackPreventsReexecution(t *testing.T) {
	e := newSecurityTestExecutor(t, executorConf(false, nil))
	plan := ex.ExecutionPlan{ID: "p-mark", Action: ex.ActionRestartPod, Namespace: "default", ResourceName: "x"}
	res, err := e.Execute(context.Background(), plan)
	if err != nil || res.Success {
		t.Fatalf("expected pending approval, got %+v err=%v", res, err)
	}
	logs, err := e.GetAuditLogs(context.Background(), nil)
	if err != nil || len(logs) == 0 {
		t.Fatalf("expected audit record, got %d err=%v", len(logs), err)
	}
	id := logs[0].ID
	if err := e.MarkAuditApproved(id, "admin", false, "approval required"); err != nil {
		t.Fatalf("MarkApproved: %v", err)
	}
	got, err := e.GetAuditLogByID(id)
	if err != nil || got.ApprovedBy != "admin" {
		t.Fatalf("approval state must be written back to original record: %+v err=%v", got, err)
	}
}

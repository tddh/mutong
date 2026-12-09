package executor

import (
	"context"
	"testing"

	ex "gitee.com/tddh/mutong/models/executor"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// F3：scale 实现硬编码 Deployments().GetScale/UpdateScale，kind 非 Deployment 时
// 必须拒绝，绝不能再按同名去改 Deployment。
func TestScaleRejectsNonDeploymentKind(t *testing.T) {
	dep, _ := deploymentWithHistory("default", "nats", "nats:1.0", nil)
	sts := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "default"}}
	e := newSecurityTestExecutor(t, executorConf(false, nil), dep, sts)

	res, err := e.Execute(context.Background(), ex.ExecutionPlan{
		ID: "p1", Action: ex.ActionScaleDeployment, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "nats", Replicas: 3, ApprovedBy: "alice",
	})
	if err == nil {
		t.Fatal("expected rejection for kind=StatefulSet")
	}
	if res == nil || res.Success {
		t.Fatalf("expected failed result, got %+v", res)
	}

	// 同名 Deployment 的副本数不得被改动
	got, gerr := e.k8sClient.AppsV1().Deployments("default").Get(context.Background(), "nats", metav1.GetOptions{})
	if gerr != nil {
		t.Fatalf("get deployment: %v", gerr)
	}
	if got.Spec.Replicas == nil || *got.Spec.Replicas != 1 {
		t.Fatalf("deployment replicas mutated: %v", got.Spec.Replicas)
	}
}

// 历史计划 Kind 为空按 Deployment 处理，scale 守卫需兼容（不误拦）。
// fake clientset 的 scale 子资源默认返回 Deployment 本体会 panic，这里挂 reactor 模拟真实 Scale。
func TestScaleEmptyKindStillDeployment(t *testing.T) {
	dep, _ := deploymentWithHistory("default", "web", "web:1.0", nil)
	conf := executorConf(false, nil)
	conf.Executor.MaxReplicas = 10
	e := newSecurityTestExecutor(t, conf, dep)

	fc := e.k8sClient.(*fake.Clientset)
	fc.PrependReactor("get", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "scale" {
			return false, nil, nil
		}
		return true, &autoscalingv1.Scale{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default"},
			Spec:       autoscalingv1.ScaleSpec{Replicas: 1},
		}, nil
	})
	var updated *autoscalingv1.Scale
	fc.PrependReactor("update", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "scale" {
			return false, nil, nil
		}
		updated = action.(k8stesting.UpdateAction).GetObject().(*autoscalingv1.Scale)
		return true, updated, nil
	})

	res, err := e.Execute(context.Background(), ex.ExecutionPlan{
		ID: "p2", Action: ex.ActionScaleDeployment,
		Namespace: "default", ResourceName: "web", Replicas: 2, ApprovedBy: "alice",
	})
	if err != nil {
		t.Fatalf("empty kind must be treated as Deployment, got %v", err)
	}
	if res == nil || !res.Success {
		t.Fatalf("expected success, got %+v", res)
	}
	if updated == nil || updated.Spec.Replicas != 2 {
		t.Fatalf("UpdateScale not called with replicas=2: %+v", updated)
	}
}

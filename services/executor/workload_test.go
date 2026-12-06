package executor

import (
	"context"
	"testing"

	ex "gitee.com/tddh/mutong/models/executor"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func stsWithTemplate(ns, name, image string) *appsv1.StatefulSet {
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Generation: 2, ResourceVersion: "100"},
		Spec: appsv1.StatefulSetSpec{
			Replicas: int32Ptr(2),
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: image}}},
			},
			VolumeClaimTemplates: []corev1.PersistentVolumeClaim{{
				ObjectMeta: metav1.ObjectMeta{Name: "data"},
				Spec: corev1.PersistentVolumeClaimSpec{
					Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}},
				},
			}},
		},
	}
}

func dsWithTemplate(ns, name, image string) *appsv1.DaemonSet {
	return &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, Generation: 2, ResourceVersion: "100"},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: image}}},
			},
		},
	}
}

// STS 改镜像只动 spec.template，volumeClaimTemplates 必须原样保留
func TestUpdateWorkloadImage_StatefulSetPreservesVolumeClaims(t *testing.T) {
	sts := stsWithTemplate("default", "db", "db:1.0")
	e := newFakeExecutor(t, sts)
	plan := ex.ExecutionPlan{
		Action: ex.ActionUpdateDeploymentImage, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "db", Image: "db:2.0",
	}
	if err := e.executeUpdateWorkloadImage(context.Background(), plan); err != nil {
		t.Fatalf("update STS image: %v", err)
	}
	got, _ := e.k8sClient.AppsV1().StatefulSets("default").Get(context.Background(), "db", metav1.GetOptions{})
	if got.Spec.Template.Spec.Containers[0].Image != "db:2.0" {
		t.Errorf("image not updated: %s", got.Spec.Template.Spec.Containers[0].Image)
	}
	if len(got.Spec.VolumeClaimTemplates) != 1 || got.Spec.VolumeClaimTemplates[0].Name != "data" {
		t.Fatal("volumeClaimTemplates must be preserved untouched")
	}
}

// DS 改镜像
func TestUpdateWorkloadImage_DaemonSet(t *testing.T) {
	ds := dsWithTemplate("default", "agent", "agent:1.0")
	e := newFakeExecutor(t, ds)
	plan := ex.ExecutionPlan{
		Action: ex.ActionUpdateDeploymentImage, Kind: "DaemonSet",
		Namespace: "default", ResourceName: "agent", Image: "agent:2.0",
	}
	if err := e.executeUpdateWorkloadImage(context.Background(), plan); err != nil {
		t.Fatalf("update DS image: %v", err)
	}
	got, _ := e.k8sClient.AppsV1().DaemonSets("default").Get(context.Background(), "agent", metav1.GetOptions{})
	if got.Spec.Template.Spec.Containers[0].Image != "agent:2.0" {
		t.Errorf("image not updated: %s", got.Spec.Template.Spec.Containers[0].Image)
	}
}

// 不支持的 kind 在执行器层也被拒绝（白名单兜底）
func TestUpdateWorkloadImage_UnsupportedKindRejected(t *testing.T) {
	e := newFakeExecutor(t)
	for _, kind := range []string{"Job", "CronJob", "NebulaCluster", "Node"} {
		plan := ex.ExecutionPlan{
			Action: ex.ActionUpdateDeploymentImage, Kind: kind,
			Namespace: "default", ResourceName: "x", Image: "x:2",
		}
		if err := e.executeUpdateWorkloadImage(context.Background(), plan); err == nil {
			t.Errorf("kind=%s must be rejected", kind)
		}
	}
}

// 容器名不匹配不得静默改第一个容器
func TestUpdateWorkloadImage_STSContainerMismatch(t *testing.T) {
	sts := stsWithTemplate("default", "db", "db:1.0")
	e := newFakeExecutor(t, sts)
	plan := ex.ExecutionPlan{
		Action: ex.ActionUpdateDeploymentImage, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "db", Image: "db:2.0", ContainerName: "ghost",
	}
	if err := e.executeUpdateWorkloadImage(context.Background(), plan); err == nil {
		t.Fatal("container mismatch must error")
	}
	got, _ := e.k8sClient.AppsV1().StatefulSets("default").Get(context.Background(), "db", metav1.GetOptions{})
	if got.Spec.Template.Spec.Containers[0].Image != "db:1.0" {
		t.Fatal("mismatched container must not mutate image")
	}
}

// resourceVersion 复核：提案 rv 与实时不一致 → 拒绝执行
func TestExecute_ResourceVersionMismatchRejected(t *testing.T) {
	sts := stsWithTemplate("default", "db", "db:1.0") // rv=100
	e := newSecurityTestExecutor(t, executorConf(false, nil), sts)
	plan := ex.ExecutionPlan{
		ID: "p-rv", Action: ex.ActionUpdateDeploymentImage, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "db", Image: "db:2.0",
		ApprovedBy: "admin", ExpectedResourceVersion: "99", // 陈旧
	}
	res, err := e.Execute(context.Background(), plan)
	if err == nil || res.Success {
		t.Fatal("stale resourceVersion must be rejected")
	}
	got, _ := e.k8sClient.AppsV1().StatefulSets("default").Get(context.Background(), "db", metav1.GetOptions{})
	if got.Spec.Template.Spec.Containers[0].Image != "db:1.0" {
		t.Fatal("rejected plan must not mutate the workload")
	}
}

// resourceVersion 一致 → 放行
func TestExecute_ResourceVersionMatchAllowed(t *testing.T) {
	sts := stsWithTemplate("default", "db", "db:1.0") // rv=100
	e := newSecurityTestExecutor(t, executorConf(false, nil), sts)
	plan := ex.ExecutionPlan{
		ID: "p-rv-ok", Action: ex.ActionUpdateDeploymentImage, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "db", Image: "db:2.0",
		ApprovedBy: "admin", ExpectedResourceVersion: "100",
	}
	res, err := e.Execute(context.Background(), plan)
	if err != nil || !res.Success {
		t.Fatalf("matching rv must pass: %v / %+v", err, res)
	}
}

// generation 一致但 resourceVersion 因 status 更新发生变化 → 必须放行。
// resourceVersion 是对象级版本，控制器写 status 也会递增，不能用于判断 spec 是否变更。
func TestExecute_ResourceVersionDriftSameGenerationAllowed(t *testing.T) {
	sts := stsWithTemplate("default", "db", "db:1.0") // generation=2, rv=100
	e := newSecurityTestExecutor(t, executorConf(false, nil), sts)
	plan := ex.ExecutionPlan{
		ID: "p-gen-ok", Action: ex.ActionUpdateDeploymentImage, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "db", Image: "db:2.0",
		ApprovedBy: "admin", ExpectedGeneration: 2, ExpectedResourceVersion: "99",
	}
	res, err := e.Execute(context.Background(), plan)
	if err != nil || !res.Success {
		t.Fatalf("same generation with stale rv must pass: %v / %+v", err, res)
	}
}

// generation 不一致即使 resourceVersion 相同 → 必须拒绝（spec 已变更）。
func TestExecute_GenerationMismatchRejected(t *testing.T) {
	sts := stsWithTemplate("default", "db", "db:1.0") // generation=2, rv=100
	e := newSecurityTestExecutor(t, executorConf(false, nil), sts)
	plan := ex.ExecutionPlan{
		ID: "p-gen-stale", Action: ex.ActionUpdateDeploymentImage, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "db", Image: "db:2.0",
		ApprovedBy: "admin", ExpectedGeneration: 1, ExpectedResourceVersion: "100",
	}
	res, err := e.Execute(context.Background(), plan)
	if err == nil || res.Success {
		t.Fatal("stale generation must be rejected even when rv matches")
	}
	got, _ := e.k8sClient.AppsV1().StatefulSets("default").Get(context.Background(), "db", metav1.GetOptions{})
	if got.Spec.Template.Spec.Containers[0].Image != "db:1.0" {
		t.Fatal("rejected plan must not mutate the workload")
	}
}

// STS/DS rollout 状态判定
func TestStatefulSetRolloutStatus(t *testing.T) {
	sts := stsWithTemplate("default", "db", "db:1")
	sts.Status = appsv1.StatefulSetStatus{ObservedGeneration: 2, Replicas: 2, ReadyReplicas: 2, UpdatedReplicas: 2}
	if !statefulSetRolloutStatus(sts).ok {
		t.Error("expected healthy STS rollout")
	}
	sts.Status.ReadyReplicas = 1
	if statefulSetRolloutStatus(sts).ok {
		t.Error("not-ready STS must be unhealthy")
	}
	sts.Status.ObservedGeneration = 1
	sts.Status.ReadyReplicas = 2
	if statefulSetRolloutStatus(sts).ok {
		t.Error("lagging observedGeneration must be unhealthy")
	}
}

func TestDaemonSetRolloutStatus(t *testing.T) {
	ds := dsWithTemplate("default", "agent", "agent:1")
	ds.Status = appsv1.DaemonSetStatus{ObservedGeneration: 2, DesiredNumberScheduled: 3, UpdatedNumberScheduled: 3, NumberReady: 3, NumberAvailable: 3}
	if !daemonSetRolloutStatus(ds).ok {
		t.Error("expected healthy DS rollout")
	}
	ds.Status.NumberReady = 2
	if daemonSetRolloutStatus(ds).ok {
		t.Error("not-ready DS must be unhealthy")
	}
}

// rollout_undo 对 STS/DS 拒绝（二期）
func TestExecute_RolloutUndoNonDeploymentRejected(t *testing.T) {
	sts := stsWithTemplate("default", "db", "db:1.0")
	e := newSecurityTestExecutor(t, executorConf(false, nil), sts)
	plan := ex.ExecutionPlan{
		ID: "p-undo", Action: ex.ActionRolloutUndo, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "db", ApprovedBy: "admin",
	}
	res, err := e.Execute(context.Background(), plan)
	if err == nil || res.Success {
		t.Fatal("rollout_undo on StatefulSet must be rejected (phase 2)")
	}
}

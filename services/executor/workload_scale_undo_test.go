package executor

import (
	"context"
	"encoding/json"
	"testing"

	ex "gitee.com/tddh/mutong/models/executor"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func stsWithRevision(name, ns, image string, revision int64, vct []corev1.PersistentVolumeClaim) (*appsv1.StatefulSet, *appsv1.ControllerRevision) {
	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, UID: types.UID("sts-uid")},
		Spec: appsv1.StatefulSetSpec{
			Replicas:             int32Ptr(1),
			Selector:             &metav1.LabelSelector{MatchLabels: map[string]string{"app": name}},
			VolumeClaimTemplates: vct,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": name}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "bad:2.0"}}},
			},
		},
		Status: appsv1.StatefulSetStatus{CurrentRevision: "2", UpdateRevision: "2"},
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"spec": map[string]interface{}{
			"template": map[string]interface{}{
				"metadata": map[string]interface{}{"labels": map[string]string{"app": name}},
				"spec":     map[string]interface{}{"containers": []map[string]string{{"name": "app", "image": image}}},
			},
			"volumeClaimTemplates": vct,
		},
	})
	cr := &appsv1.ControllerRevision{
		ObjectMeta: metav1.ObjectMeta{
			Name: name + "-old", Namespace: ns,
			OwnerReferences: []metav1.OwnerReference{{Kind: "StatefulSet", Name: name, UID: sts.UID, Controller: boolPtr(true)}},
		},
		Revision: revision,
		Data:     runtime.RawExtension{Raw: payload},
	}
	return sts, cr
}

func pvcTemplate(name, size string) corev1.PersistentVolumeClaim {
	return corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse(size)},
			},
		},
	}
}

// N3：scale_workload kind=StatefulSet 必须作用于 StatefulSets 的 scale 子资源。
func TestScaleWorkloadStatefulSet(t *testing.T) {
	sts, _ := stsWithRevision("nats", "default", "nats:1.0", 1, nil)
	conf := executorConf(false, nil)
	conf.Executor.MaxReplicas = 10
	e := newSecurityTestExecutor(t, conf, sts)

	fc := e.k8sClient.(*fake.Clientset)
	fc.PrependReactor("get", "statefulsets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "scale" {
			return false, nil, nil
		}
		return true, &autoscalingv1.Scale{
			ObjectMeta: metav1.ObjectMeta{Name: "nats", Namespace: "default"},
			Spec:       autoscalingv1.ScaleSpec{Replicas: 1},
		}, nil
	})
	var updated *autoscalingv1.Scale
	fc.PrependReactor("update", "statefulsets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "scale" {
			return false, nil, nil
		}
		updated = action.(k8stesting.UpdateAction).GetObject().(*autoscalingv1.Scale)
		return true, updated, nil
	})

	res, err := e.Execute(context.Background(), ex.ExecutionPlan{
		ID: "p1", Action: ex.ActionScaleWorkload, Kind: "StatefulSet",
		Namespace: "default", ResourceName: "nats", Replicas: 3, ApprovedBy: "alice",
	})
	if err != nil || res == nil || !res.Success {
		t.Fatalf("sts scale 应成功: res=%+v err=%v", res, err)
	}
	if updated == nil || updated.Spec.Replicas != 3 {
		t.Fatalf("StatefulSet UpdateScale 未以 replicas=3 调用: %+v", updated)
	}
}

// N3：DaemonSet 无 replicas，scale_workload 必须拒绝且不派发任何写操作。
func TestScaleWorkloadDaemonSetRejected(t *testing.T) {
	ds := &appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "default"}}
	e := newSecurityTestExecutor(t, executorConf(false, nil), ds)
	res, err := e.Execute(context.Background(), ex.ExecutionPlan{
		ID: "p2", Action: ex.ActionScaleWorkload, Kind: "DaemonSet",
		Namespace: "default", ResourceName: "agent", Replicas: 3, ApprovedBy: "alice",
	})
	if err == nil || res == nil || res.Success {
		t.Fatalf("DaemonSet scale 必须拒绝: res=%+v err=%v", res, err)
	}
	for _, a := range e.k8sClient.(*fake.Clientset).Actions() {
		if a.GetVerb() == "update" || a.GetVerb() == "patch" {
			t.Fatalf("拒绝路径不得有写操作: %v", a)
		}
	}
}

// N4：StatefulSet 回滚用 ControllerRevision 恢复 spec.template。
func TestRolloutUndoStatefulSetRestoresTemplate(t *testing.T) {
	vct := []corev1.PersistentVolumeClaim{pvcTemplate("data", "1Gi")}
	sts, cr := stsWithRevision("nats", "default", "nats:1.0", 1, vct)
	e := newFakeExecutor(t, sts, cr)

	rev, err := e.rolloutUndoStatefulSet(context.Background(), "default", "nats", 1)
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if rev != 1 {
		t.Errorf("rev = %d, want 1", rev)
	}
	got, _ := e.k8sClient.AppsV1().StatefulSets("default").Get(context.Background(), "nats", metav1.GetOptions{})
	if got.Spec.Template.Spec.Containers[0].Image != "nats:1.0" {
		t.Errorf("template 未恢复: %s", got.Spec.Template.Spec.Containers[0].Image)
	}
}

// N4：volumeClaimTemplates 有差异时拒绝回滚（存储模板不可变）。
func TestRolloutUndoStatefulSetRejectsStorageDiff(t *testing.T) {
	current := []corev1.PersistentVolumeClaim{pvcTemplate("data", "2Gi")}
	old := []corev1.PersistentVolumeClaim{pvcTemplate("data", "1Gi")}
	sts, cr := stsWithRevision("nats", "default", "nats:1.0", 1, old)
	sts.Spec.VolumeClaimTemplates = current
	e := newFakeExecutor(t, sts, cr)

	if _, err := e.rolloutUndoStatefulSet(context.Background(), "default", "nats", 1); err == nil {
		t.Fatal("存储模板差异必须拒绝回滚")
	}
	got, _ := e.k8sClient.AppsV1().StatefulSets("default").Get(context.Background(), "nats", metav1.GetOptions{})
	if got.Spec.Template.Spec.Containers[0].Image != "bad:2.0" {
		t.Errorf("拒绝后 template 不得被改动: %s", got.Spec.Template.Spec.Containers[0].Image)
	}
}

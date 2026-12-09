package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// scaleWorkload 按 kind 扩缩容（N3）。Deployment 沿用原实现；StatefulSet 走 scale 子资源。
// 缩容 StatefulSet 不删 PVC（K8s 语义），提示词已注明。
func (e *K8sExecutor) scaleWorkload(ctx context.Context, kind, namespace, name string, replicas int32) error {
	if namespace == "" && e.cfg != nil {
		namespace = e.cfg.GetExecutorConf().DefaultNamespace
	}
	if e.cfg != nil {
		maxReplicas := e.cfg.GetExecutorConf().MaxReplicas
		if replicas > int32(maxReplicas) { //nolint:gosec
			return fmt.Errorf("目标副本数 %d 超过上限 (%d)，拒绝扩缩", replicas, maxReplicas)
		}
	}
	if kind == "StatefulSet" {
		scale, err := e.k8sClient.AppsV1().StatefulSets(namespace).GetScale(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get StatefulSet scale: %w", err)
		}
		scale.Spec.Replicas = replicas
		if _, err := e.k8sClient.AppsV1().StatefulSets(namespace).UpdateScale(ctx, name, scale, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("update StatefulSet scale: %w", err)
		}
		return nil
	}
	return e.scaleDeployment(ctx, namespace, name, replicas)
}

// rolloutUndoStatefulSet 用 ControllerRevision 恢复 StatefulSet 的 spec.template（N4）。
// volumeClaimTemplates 不可变守卫：目标 revision 与当前存储模板有差异时拒绝。
func (e *K8sExecutor) rolloutUndoStatefulSet(ctx context.Context, namespace, name string, targetRevision int64) (int64, error) {
	if namespace == "" && e.cfg != nil {
		namespace = e.cfg.GetExecutorConf().DefaultNamespace
	}
	sts, err := e.k8sClient.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return 0, fmt.Errorf("get StatefulSet: %w", err)
	}
	revList, err := e.k8sClient.AppsV1().ControllerRevisions(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, fmt.Errorf("list ControllerRevisions: %w", err)
	}
	type revisioned struct {
		rev      *appsv1.ControllerRevision
		revision int64
	}
	var histories []revisioned
	for i := range revList.Items {
		cr := &revList.Items[i]
		if !metav1.IsControlledBy(cr, sts) {
			continue
		}
		histories = append(histories, revisioned{rev: cr, revision: cr.Revision})
	}
	if len(histories) == 0 {
		return 0, fmt.Errorf("statefulset %s/%s 没有可用的历史版本（ControllerRevision）", namespace, name)
	}
	sort.Slice(histories, func(i, j int) bool { return histories[i].revision < histories[j].revision })

	currentRev := sts.Status.CurrentRevision
	var target *revisioned
	if targetRevision > 0 {
		for i := range histories {
			if histories[i].revision == targetRevision {
				target = &histories[i]
				break
			}
		}
		if target == nil {
			return 0, fmt.Errorf("未找到 revision %d 的历史版本", targetRevision)
		}
	} else {
		// 默认回滚到上一版本：小于当前 revision 的最大者
		currentNum := revisionNumber(currentRev)
		for i := range histories {
			if currentNum > 0 && histories[i].revision >= currentNum {
				continue
			}
			if target == nil || histories[i].revision > target.revision {
				target = &histories[i]
			}
		}
		if target == nil {
			return 0, fmt.Errorf("statefulset %s/%s 没有更早的历史版本可回滚（当前 %s）", namespace, name, currentRev)
		}
	}

	tmpl, vct, err := decodeStatefulSetRevision(target.rev)
	if err != nil {
		return 0, err
	}
	// 存储模板守卫：volumeClaimTemplates 差异意味着回滚会触碰不可变字段，拒绝。
	if !volumeClaimTemplatesEqual(vct, sts.Spec.VolumeClaimTemplates) {
		return 0, fmt.Errorf("revision %d 的 volumeClaimTemplates 与当前不一致：StatefulSet 存储模板不可变，回滚被拒绝；请人工处理存储差异", target.revision)
	}
	delete(tmpl.Labels, "controller-revision-hash")
	sts.Spec.Template = *tmpl
	if _, err := e.k8sClient.AppsV1().StatefulSets(namespace).Update(ctx, sts, metav1.UpdateOptions{}); err != nil {
		return 0, fmt.Errorf("update StatefulSet: %w", err)
	}
	return target.revision, nil
}

// revisionNumber 从 revision 名（<sts-name>-<hash> 或纯数字）提取序号；无法解析返回 0。
func revisionNumber(rev string) int64 {
	if n, err := strconv.ParseInt(rev, 10, 64); err == nil {
		return n
	}
	return 0
}

// decodeStatefulSetRevision 从 ControllerRevision.Data.Raw 解出 podTemplate 与 volumeClaimTemplates。
// 兼容两种存储形态：完整 StatefulSet spec（{"spec":{"template":...}}）与 patch 形态。
func decodeStatefulSetRevision(cr *appsv1.ControllerRevision) (*corev1.PodTemplateSpec, []corev1.PersistentVolumeClaim, error) {
	if len(cr.Data.Raw) == 0 {
		return nil, nil, fmt.Errorf("ControllerRevision %s 无 data", cr.Name)
	}
	var payload struct {
		Spec struct {
			Template             corev1.PodTemplateSpec         `json:"template"`
			VolumeClaimTemplates []corev1.PersistentVolumeClaim `json:"volumeClaimTemplates"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(cr.Data.Raw, &payload); err != nil {
		return nil, nil, fmt.Errorf("解析 ControllerRevision %s: %w", cr.Name, err)
	}
	if len(payload.Spec.Template.Spec.Containers) == 0 {
		return nil, nil, fmt.Errorf("ControllerRevision %s 不含有效 podTemplate", cr.Name)
	}
	tmpl := payload.Spec.Template.DeepCopy()
	return tmpl, payload.Spec.VolumeClaimTemplates, nil
}

// volumeClaimTemplatesEqual 比较存储模板是否一致（名称/存储类/容量/访问模式）。
func volumeClaimTemplatesEqual(a, b []corev1.PersistentVolumeClaim) bool {
	if len(a) != len(b) {
		return false
	}
	key := func(pvc corev1.PersistentVolumeClaim) string {
		storage := ""
		if pvc.Spec.StorageClassName != nil {
			storage = *pvc.Spec.StorageClassName
		}
		qty := pvc.Spec.Resources.Requests[corev1.ResourceStorage]
		return pvc.Name + "|" + storage + "|" + qty.String() + "|" + fmt.Sprint(pvc.Spec.AccessModes)
	}
	am := map[string]bool{}
	for _, p := range a {
		am[key(p)] = true
	}
	for _, p := range b {
		if !am[key(p)] {
			return false
		}
	}
	return true
}

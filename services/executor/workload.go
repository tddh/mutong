package executor

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	ex "gitee.com/tddh/mutong/models/executor"
	"go.uber.org/zap"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// workload 级动作支持的 kind 白名单。其余类型（Job/CronJob/CRD/Node/裸 Pod）
// 在 MCP 工具契约层即被拒绝，不会走到执行器。
var workloadKinds = map[string]bool{
	"Deployment":  true,
	"StatefulSet": true,
	"DaemonSet":   true,
}

// planKind 返回计划的目标工作负载类型；空值按 Deployment 处理（兼容历史审计记录）。
func planKind(plan ex.ExecutionPlan) string {
	if plan.Kind == "" {
		return "Deployment"
	}
	return plan.Kind
}

// validateWorkloadKind 校验 kind 是否在白名单内，不在则给出可操作的拒绝原因。
func validateWorkloadKind(kind string) error {
	if workloadKinds[kind] {
		return nil
	}
	return fmt.Errorf("kind=%s 不支持在线修改 podTemplate：Job 需删除重建、CronJob 需改 jobTemplate、CRD 需修改 CR spec、静态 Pod 需改节点清单，请人工处理", kind)
}

// workloadTemplate 读取工作负载的 podTemplate、resourceVersion 与 generation（统一三种 kind）。
func (e *K8sExecutor) workloadTemplate(ctx context.Context, kind, ns, name string) (*corev1.PodTemplateSpec, string, int64, error) {
	switch kind {
	case "StatefulSet":
		sts, err := e.k8sClient.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, "", 0, fmt.Errorf("get StatefulSet: %w", err)
		}
		return &sts.Spec.Template, sts.ResourceVersion, sts.Generation, nil
	case "DaemonSet":
		ds, err := e.k8sClient.AppsV1().DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, "", 0, fmt.Errorf("get DaemonSet: %w", err)
		}
		return &ds.Spec.Template, ds.ResourceVersion, ds.Generation, nil
	default:
		dep, err := e.k8sClient.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return nil, "", 0, fmt.Errorf("get Deployment: %w", err)
		}
		return &dep.Spec.Template, dep.ResourceVersion, dep.Generation, nil
	}
}

// checkExpectedResourceVersion 执行前一致性复核。
// 优先比较 metadata.generation（仅 spec 变化才递增）；旧提案无 generation 时才回退 resourceVersion。
// resourceVersion 会因 controller 写 status 而递增，不能单独作为 spec 变更判据。
func (e *K8sExecutor) checkExpectedResourceVersion(ctx context.Context, plan ex.ExecutionPlan) error {
	if plan.ExpectedGeneration <= 0 && plan.ExpectedResourceVersion == "" {
		return nil
	}
	ns := plan.Namespace
	if ns == "" && e.cfg != nil {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	_, liveRV, liveGen, err := e.workloadTemplate(ctx, planKind(plan), ns, plan.ResourceName)
	if err != nil {
		return fmt.Errorf("执行前复核失败: %w", err)
	}
	if plan.ExpectedGeneration > 0 {
		if liveGen != plan.ExpectedGeneration {
			return fmt.Errorf("目标 %s/%s 已变更（提案时 generation=%d，当前=%d），拒绝执行；请重新诊断后再提议",
				planKind(plan), plan.ResourceName, plan.ExpectedGeneration, liveGen)
		}
		return nil
	}
	// 兼容旧提案：仅有 resourceVersion 时沿用原严格比较。
	if liveRV != plan.ExpectedResourceVersion {
		return fmt.Errorf("目标 %s/%s 已变更（提案时 resourceVersion=%s，当前=%s），拒绝执行；请重新诊断后再提议",
			planKind(plan), plan.ResourceName, plan.ExpectedResourceVersion, liveRV)
	}
	return nil
}

// snapshotWorkloadTemplate 变更前抓取工作负载 podTemplate JSON 快照（三种 kind 统一），
// 供执行后验证失败自动回滚；健康时顺带记录为"最近已知健康版本"。
func (e *K8sExecutor) snapshotWorkloadTemplate(ctx context.Context, kind, ns, name string) string {
	if ns == "" && e.cfg != nil {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	key := kind + "/" + ns + "/" + name
	var tmpl *corev1.PodTemplateSpec
	var healthy bool
	switch kind {
	case "StatefulSet":
		sts, err := e.k8sClient.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			e.logger.Warn("Snapshot StatefulSet template failed", zap.String("namespace", ns), zap.String("name", name), zap.Error(err))
			return ""
		}
		tmpl = &sts.Spec.Template
		healthy = statefulSetRolloutStatus(sts).ok
	case "DaemonSet":
		ds, err := e.k8sClient.AppsV1().DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			e.logger.Warn("Snapshot DaemonSet template failed", zap.String("namespace", ns), zap.String("name", name), zap.Error(err))
			return ""
		}
		tmpl = &ds.Spec.Template
		healthy = daemonSetRolloutStatus(ds).ok
	default:
		dep, err := e.k8sClient.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			e.logger.Warn("Snapshot Deployment template failed", zap.String("namespace", ns), zap.String("name", name), zap.Error(err))
			return ""
		}
		tmpl = &dep.Spec.Template
		healthy = deploymentRolloutStatus(dep).ok
	}
	b, err := json.Marshal(tmpl)
	if err != nil {
		e.logger.Warn("Marshal workload template failed", zap.String("namespace", ns), zap.String("name", name), zap.Error(err))
		return ""
	}
	if healthy {
		e.knownGood.Store(key, string(b))
	}
	return string(b)
}

// restoreWorkloadTemplate 将快照模板回写工作负载（内部回滚，不经过 Execute 避免递归验证）。
// StatefulSet 只回写 spec.template，绝不触碰 volumeClaimTemplates。
func (e *K8sExecutor) restoreWorkloadTemplate(ctx context.Context, kind, ns, name, templateJSON string) error {
	if ns == "" && e.cfg != nil {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	var tmpl corev1.PodTemplateSpec
	if err := json.Unmarshal([]byte(templateJSON), &tmpl); err != nil {
		return fmt.Errorf("unmarshal template snapshot: %w", err)
	}
	// pod-template-hash 由控制器管理，回写时必须剔除
	delete(tmpl.Labels, "pod-template-hash")
	switch kind {
	case "StatefulSet":
		sts, err := e.k8sClient.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get StatefulSet: %w", err)
		}
		sts.Spec.Template = tmpl
		_, err = e.k8sClient.AppsV1().StatefulSets(ns).Update(ctx, sts, metav1.UpdateOptions{})
		return err
	case "DaemonSet":
		ds, err := e.k8sClient.AppsV1().DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get DaemonSet: %w", err)
		}
		ds.Spec.Template = tmpl
		_, err = e.k8sClient.AppsV1().DaemonSets(ns).Update(ctx, ds, metav1.UpdateOptions{})
		return err
	default:
		dep, err := e.k8sClient.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get Deployment: %w", err)
		}
		dep.Spec.Template = tmpl
		_, err = e.k8sClient.AppsV1().Deployments(ns).Update(ctx, dep, metav1.UpdateOptions{})
		return err
	}
}

// rolloutRestartWorkload 滚动重启（等价 kubectl rollout restart），按 kind 分派。
// Deployment/DaemonSet 直接 patch 模板注解；StatefulSet 按逆序逐 Pod 删除重建，
// 每个 Pod 等待就绪后再继续下一个，保证有状态服务的可用性。
func (e *K8sExecutor) rolloutRestartWorkload(ctx context.Context, kind, ns, name string) error {
	if ns == "" && e.cfg != nil {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	switch kind {
	case "StatefulSet":
		return e.rolloutRestartStatefulSet(ctx, ns, name)
	case "DaemonSet":
		ds, err := e.k8sClient.AppsV1().DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get DaemonSet: %w", err)
		}
		if ds.Spec.Template.Annotations == nil {
			ds.Spec.Template.Annotations = make(map[string]string)
		}
		ds.Spec.Template.Annotations["kubectl.kubernetes.io/restartedAt"] = time.Now().Format(time.RFC3339)
		_, err = e.k8sClient.AppsV1().DaemonSets(ns).Update(ctx, ds, metav1.UpdateOptions{})
		return err
	default:
		return e.rolloutRestartDeployment(ctx, ns, name)
	}
}

// rolloutRestartStatefulSet 逆序逐 Pod 删除并等待同名替身就绪。
func (e *K8sExecutor) rolloutRestartStatefulSet(ctx context.Context, ns, name string) error {
	sts, err := e.k8sClient.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("get StatefulSet: %w", err)
	}
	selector := metav1.FormatLabelSelector(sts.Spec.Selector)
	pods, err := e.k8sClient.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return fmt.Errorf("list StatefulSet pods: %w", err)
	}
	// 按名字逆序（ordinal 大者先），与 StatefulSet 控制器的缩序一致
	names := make([]string, 0, len(pods.Items))
	for i := range pods.Items {
		names = append(names, pods.Items[i].Name)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	grace := int64(30)
	if e.cfg != nil {
		grace = int64(e.cfg.GetExecutorConf().GracePeriodSec)
	}
	for _, podName := range names {
		old, getErr := e.k8sClient.CoreV1().Pods(ns).Get(ctx, podName, metav1.GetOptions{})
		if getErr != nil {
			continue // 已不存在，跳过
		}
		oldUID := old.UID
		if delErr := e.k8sClient.CoreV1().Pods(ns).Delete(ctx, podName, metav1.DeleteOptions{GracePeriodSeconds: &grace}); delErr != nil {
			return fmt.Errorf("delete pod %s: %w", podName, delErr)
		}
		if waitErr := e.waitStatefulSetPodReady(ctx, ns, podName, oldUID); waitErr != nil {
			return fmt.Errorf("pod %s 重建未就绪，停止后续滚动: %w", podName, waitErr)
		}
	}
	return nil
}

// waitStatefulSetPodReady 等待同名 Pod 以新 UID 重建并就绪（最长 4 分钟）。
func (e *K8sExecutor) waitStatefulSetPodReady(ctx context.Context, ns, name string, oldUID types.UID) error {
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
		pod, err := e.k8sClient.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			continue
		}
		if pod.UID == oldUID {
			continue // 旧 Pod 尚未被替换
		}
		if isPodReady(pod) {
			return nil
		}
	}
	return fmt.Errorf("等待超时（4m）")
}

// executeUpdateWorkloadImage 修改工作负载容器镜像，按 kind 分派。
// 只改 spec.template.spec.containers[].image，StatefulSet 的 volumeClaimTemplates 不受影响。
func (e *K8sExecutor) executeUpdateWorkloadImage(ctx context.Context, plan ex.ExecutionPlan) error {
	ns := plan.Namespace
	if ns == "" && e.cfg != nil {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}
	kind := planKind(plan)
	if err := validateWorkloadKind(kind); err != nil {
		return err
	}
	switch kind {
	case "StatefulSet":
		sts, err := e.k8sClient.AppsV1().StatefulSets(ns).Get(ctx, plan.ResourceName, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get StatefulSet: %w", err)
		}
		idx, err := findContainerIndexIn(sts.Spec.Template.Spec.Containers, plan.ContainerName, kind, plan.ResourceName)
		if err != nil {
			return err
		}
		sts.Spec.Template.Spec.Containers[idx].Image = plan.Image
		_, err = e.k8sClient.AppsV1().StatefulSets(ns).Update(ctx, sts, metav1.UpdateOptions{})
		return err
	case "DaemonSet":
		ds, err := e.k8sClient.AppsV1().DaemonSets(ns).Get(ctx, plan.ResourceName, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get DaemonSet: %w", err)
		}
		idx, err := findContainerIndexIn(ds.Spec.Template.Spec.Containers, plan.ContainerName, kind, plan.ResourceName)
		if err != nil {
			return err
		}
		ds.Spec.Template.Spec.Containers[idx].Image = plan.Image
		_, err = e.k8sClient.AppsV1().DaemonSets(ns).Update(ctx, ds, metav1.UpdateOptions{})
		return err
	default:
		return e.executeUpdateDeploymentImage(ctx, plan)
	}
}

// findContainerIndexIn 在容器列表中定位目标容器；指定了容器名但不存在时报错，
// 不得静默落到第一个容器（避免改错对象）。
func findContainerIndexIn(containers []corev1.Container, containerName, kind, name string) (int, error) {
	if containerName == "" {
		return 0, nil
	}
	for i, c := range containers {
		if c.Name == containerName {
			return i, nil
		}
	}
	return 0, fmt.Errorf("container %q not found in %s %s", containerName, kind, name)
}

// statefulSetRolloutStatus 判定 StatefulSet rollout 是否健康完成。
func statefulSetRolloutStatus(sts *appsv1.StatefulSet) verifyResult {
	desired := int32(1)
	if sts.Spec.Replicas != nil {
		desired = *sts.Spec.Replicas
	}
	st := sts.Status
	if st.ObservedGeneration < sts.Generation {
		return verifyResult{ok: false, message: fmt.Sprintf("控制器尚未处理最新变更（observedGeneration %d < %d）", st.ObservedGeneration, sts.Generation)}
	}
	if desired == 0 {
		if st.Replicas == 0 {
			return verifyResult{ok: true, message: "副本已全部缩容"}
		}
		return verifyResult{ok: false, message: fmt.Sprintf("缩容中（当前 %d 个副本）", st.Replicas)}
	}
	if st.UpdatedReplicas < desired {
		return verifyResult{ok: false, message: fmt.Sprintf("滚动更新中（已更新 %d/%d）", st.UpdatedReplicas, desired)}
	}
	if st.ReadyReplicas < desired {
		return verifyResult{ok: false, message: fmt.Sprintf("等待就绪副本（%d/%d 就绪）", st.ReadyReplicas, desired)}
	}
	return verifyResult{ok: true, message: fmt.Sprintf("rollout 完成（%d/%d 副本就绪）", st.ReadyReplicas, desired)}
}

// daemonSetRolloutStatus 判定 DaemonSet rollout 是否健康完成。
func daemonSetRolloutStatus(ds *appsv1.DaemonSet) verifyResult {
	st := ds.Status
	if st.ObservedGeneration < ds.Generation {
		return verifyResult{ok: false, message: fmt.Sprintf("控制器尚未处理最新变更（observedGeneration %d < %d）", st.ObservedGeneration, ds.Generation)}
	}
	desired := st.DesiredNumberScheduled
	if desired == 0 {
		return verifyResult{ok: true, message: "无期望调度节点"}
	}
	if st.UpdatedNumberScheduled < desired {
		return verifyResult{ok: false, message: fmt.Sprintf("滚动更新中（已更新 %d/%d）", st.UpdatedNumberScheduled, desired)}
	}
	if st.NumberReady < desired {
		return verifyResult{ok: false, message: fmt.Sprintf("等待就绪（%d/%d 就绪）", st.NumberReady, desired)}
	}
	if st.NumberAvailable < desired {
		return verifyResult{ok: false, message: fmt.Sprintf("等待可用（%d/%d 可用）", st.NumberAvailable, desired)}
	}
	return verifyResult{ok: true, message: fmt.Sprintf("rollout 完成（%d/%d 节点就绪）", st.NumberReady, desired)}
}

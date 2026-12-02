package executor

import (
	"context"
	"fmt"
	"time"

	ex "gitee.com/tddh/mutong/models/executor"
	"go.uber.org/zap"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
)

// 执行后验证参数：执行成功后等待一小段时间让控制器开始调和，再轮询目标就绪状态
const (
	verifyInitialDelay = 10 * time.Second
	verifyInterval     = 5 * time.Second
	verifyTimeout      = 4 * time.Minute
	// verifyIterTimeout 给每次轮询的 K8s 调用一个独立超时，避免共享 client 限流器
	// 在父 context 接近超时时报 "would exceed context deadline" 干扰失败判定
	verifyIterTimeout = 15 * time.Second
	// graceReady 替代 Pod 须持续就绪此时长才算稳定，防 OOM 间歇性 Ready 蒙混通过
	graceReady = 30 * time.Second
	// graceRecurrence 就绪确认后等待此时长再回查触发告警；仍 firing 记「待告警恢复确认」（resolved 链路延迟内属正常，不判失败）
	graceRecurrence = 60 * time.Second
)

// podStability 跟踪单个替代 Pod 的持续就绪状态（跨轮询迭代）
type podStability struct {
	readySince time.Time // 本轮连续就绪的起点；未就绪或重启次数增长时重置
	restarts   int32     // 上次见到的重启计数，增长说明仍在崩溃循环
}

// verifyTracker 跨轮询迭代追踪各替代 Pod 的稳定就绪状态
type verifyTracker struct {
	pods map[types.UID]*podStability
}

func newVerifyTracker() *verifyTracker {
	return &verifyTracker{pods: make(map[types.UID]*podStability)}
}

func (t *verifyTracker) get(uid types.UID) *podStability {
	if t.pods[uid] == nil {
		t.pods[uid] = &podStability{}
	}
	return t.pods[uid]
}

// totalRestartCount 汇总 Pod 所有容器的重启次数
func totalRestartCount(pod *corev1.Pod) int32 {
	var n int32
	for _, cs := range pod.Status.ContainerStatuses {
		n += cs.RestartCount
	}
	return n
}

// verifyResult 验证结论
type verifyResult struct {
	ok bool
	// transient 表示本次结论源于瞬时读取错误（API 不可达、限流等），
	// 而非目标确定性地"未就绪"；瞬时结果不作为最终失败原因，降低误判回滚风险
	transient bool
	message   string
}

// startVerification 后台验证一次已执行的动作，并把结果回写到审计记录。
// oldPod / oldTemplateJSON 是执行前抓取的快照，分别用于识别"新 Pod"和失败自动回滚。
func (e *K8sExecutor) startVerification(ctx context.Context, plan ex.ExecutionPlan, execMsg string, oldPod podSnapshot, oldTemplateJSON string) {
	if !actionNeedsVerification(plan.Action) {
		return
	}
	ns := plan.Namespace
	if ns == "" && e.cfg != nil {
		ns = e.cfg.GetExecutorConf().DefaultNamespace
	}

	// 进程关闭时终止所有在途验证
	verifyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		select {
		case <-e.stopCh:
			cancel()
		case <-verifyCtx.Done():
		}
	}()

	time.Sleep(verifyInitialDelay)

	// lastDef 记录最近一次"确定性"结论（就绪 或 明确未就绪），
	// 瞬时读取错误不覆盖它，保证超时后报告的失败原因真实可信
	var lastDef verifyResult
	var sawDef bool
	tracker := newVerifyTracker()
	err := wait.PollUntilContextTimeout(verifyCtx, verifyInterval, verifyTimeout, true, func(c context.Context) (bool, error) {
		iterCtx, cancel := context.WithTimeout(c, verifyIterTimeout)
		defer cancel()
		r := e.checkExecutionOutcome(iterCtx, plan, ns, plan.ResourceName, oldPod, tracker)
		if r.ok {
			lastDef, sawDef = r, true
			return true, nil
		}
		if !r.transient {
			lastDef, sawDef = r, true
		}
		return false, nil
	})
	vr := lastDef
	if err != nil && !vr.ok {
		detail := vr.message
		if !sawDef || detail == "" {
			detail = "目标在超时窗口内未达到就绪状态"
		}
		vr = verifyResult{ok: false, message: fmt.Sprintf("超时（%v）未就绪: %s", verifyTimeout, detail)}
	}

	var finalMsg string
	var finalSuccess bool
	switch {
	case vr.ok:
		// 就绪是事实；告警恢复交给 webhook resolved 链路（scrape 30s + eval 1m +
		// group_interval 10s ≈ 1.5~2.5m，晚于 graceRecurrence=60s 回查）。
		// 回查仍 firing 不判失败——旧逻辑在此误杀成功修复（resolved 链路尚未走完）。
		// 真未恢复由告警持续 firing + 人工从徽章/告警状态组合判断。
		if e.alertReader != nil && plan.Fingerprint != "" {
			select {
			case <-time.After(graceRecurrence):
			case <-e.stopCh:
			}
			rcCtx, rcCancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			firing := e.alertReader.IsAlertFiring(rcCtx, plan.Fingerprint)
			rcCancel()
			finalMsg, finalSuccess = recurrenceOutcome(execMsg, vr.message, firing)
			// knownGood 只在告警确认恢复时记录：firing 时模板可能仍会复发，
			// 记为"已知健康"会污染后续回滚目标（恰是旧逻辑要防的场景）。
			if !firing && isWorkloadLevelAction(plan.Action) {
				e.snapshotWorkloadTemplate(ctx, planKind(plan), ns, plan.ResourceName)
			}
			break
		}
		finalMsg, finalSuccess = recurrenceOutcome(execMsg, vr.message, false)
		// 验证通过即确认当前模板健康，记录为"最近已知健康版本"，供将来回滚优先使用
		if isWorkloadLevelAction(plan.Action) {
			e.snapshotWorkloadTemplate(ctx, planKind(plan), ns, plan.ResourceName)
		}
	case canAutoRollback(plan.Action):
		// 可回滚动作（改镜像/调资源）验证失败：优先回滚到"最近已知健康版本"，
		// 没有才退回变更前快照（快照本身可能就是坏状态，已知健康版本更可靠）
		rollbackTarget, source := e.pickRollbackTarget(planKind(plan), ns, plan.ResourceName, oldTemplateJSON)
		if rollbackTarget == "" {
			e.logger.Error("Verification failed but no rollback template available",
				zap.String("action", string(plan.Action)),
				zap.String("deployment", ns+"/"+plan.ResourceName))
			finalMsg = fmt.Sprintf("%s | 执行验证失败: %s（无可用回滚模板，需人工介入）", execMsg, vr.message)
			finalSuccess = false
			break
		}
		rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer rbCancel()
		if rbErr := e.restoreWorkloadTemplate(rbCtx, planKind(plan), ns, plan.ResourceName, rollbackTarget); rbErr != nil {
			e.logger.Error("Auto rollback after failed verification failed",
				zap.String("action", string(plan.Action)),
				zap.String("deployment", ns+"/"+plan.ResourceName),
				zap.String("rollbackSource", source),
				zap.Error(rbErr))
			finalMsg = fmt.Sprintf("%s | 执行验证失败: %s；自动回滚（%s）也失败: %v（需人工介入）", execMsg, vr.message, source, rbErr)
		} else {
			e.logger.Warn("Verification failed, deployment auto-rolled back",
				zap.String("action", string(plan.Action)),
				zap.String("deployment", ns+"/"+plan.ResourceName),
				zap.String("rollbackSource", source),
				zap.String("reason", vr.message))
			finalMsg = fmt.Sprintf("%s | 执行验证失败已自动回滚（%s）: %s", execMsg, source, vr.message)
		}
		finalSuccess = false
	default:
		finalMsg = fmt.Sprintf("%s | 执行验证失败: %s（需人工介入）", execMsg, vr.message)
		finalSuccess = false
	}

	if uErr := e.auditStore.UpdateResult(plan.ID, finalSuccess, finalMsg); uErr != nil {
		e.logger.Error("Update audit with verification result failed",
			zap.String("planId", plan.ID), zap.Error(uErr))
		return
	}
	e.logger.Info("Post-execution verification finished",
		zap.String("action", string(plan.Action)),
		zap.String("target", ns+"/"+plan.ResourceName),
		zap.Bool("verified", vr.ok),
		zap.Bool("rollbackable", !vr.ok && canAutoRollback(plan.Action)))
}

// isWorkloadLevelAction 判断动作是否作用于工作负载模板（其目标模板可作为已知健康版本记录）
func isWorkloadLevelAction(a ex.ActionType) bool {
	switch a {
	case ex.ActionRolloutRestart, ex.ActionUpdateDeploymentImage,
		ex.ActionUpdateResourceLimits, ex.ActionScaleDeployment,
		ex.ActionRolloutUndo:
		return true
	}
	return false
}

// pickRollbackTarget 选择回滚目标模板：优先"最近已知健康版本"，否则退回变更前快照。
// key 含 kind，避免同名不同类工作负载串用快照。
func (e *K8sExecutor) pickRollbackTarget(kind, ns, name, snapshot string) (target, source string) {
	if kg, ok := e.knownGood.Load(kind + "/" + ns + "/" + name); ok {
		if s, _ := kg.(string); s != "" {
			return s, "最近已知健康版本"
		}
	}
	if snapshot != "" {
		return snapshot, "变更前快照"
	}
	return "", ""
}

// actionNeedsVerification 哪些动作执行成功后需要验证就绪状态
func actionNeedsVerification(a ex.ActionType) bool {
	switch a {
	case ex.ActionRestartPod, ex.ActionDeletePod,
		ex.ActionRolloutRestart, ex.ActionUpdateDeploymentImage,
		ex.ActionUpdateResourceLimits, ex.ActionScaleDeployment,
		ex.ActionRolloutUndo:
		return true
	}
	return false
}

// canAutoRollback 验证失败时可自动回滚的动作（有变更前模板快照可用）
func canAutoRollback(a ex.ActionType) bool {
	return a == ex.ActionUpdateDeploymentImage || a == ex.ActionUpdateResourceLimits
}

// checkExecutionOutcome 检查动作目标是否达到就绪状态（workload 级按 kind 分派）
func (e *K8sExecutor) checkExecutionOutcome(ctx context.Context, plan ex.ExecutionPlan, ns, name string, oldPod podSnapshot, tracker *verifyTracker) verifyResult {
	switch plan.Action {
	case ex.ActionRestartPod, ex.ActionDeletePod:
		return e.checkNewPodReady(ctx, ns, name, oldPod, tracker)
	default:
		return e.checkWorkloadRollout(ctx, planKind(plan), ns, name)
	}
}

// checkWorkloadRollout 按 kind 检查 rollout 是否完成
func (e *K8sExecutor) checkWorkloadRollout(ctx context.Context, kind, ns, name string) verifyResult {
	switch kind {
	case "StatefulSet":
		sts, err := e.k8sClient.AppsV1().StatefulSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return verifyResult{ok: false, transient: true, message: fmt.Sprintf("获取 StatefulSet 失败: %v", err)}
		}
		return statefulSetRolloutStatus(sts)
	case "DaemonSet":
		ds, err := e.k8sClient.AppsV1().DaemonSets(ns).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return verifyResult{ok: false, transient: true, message: fmt.Sprintf("获取 DaemonSet 失败: %v", err)}
		}
		return daemonSetRolloutStatus(ds)
	default:
		return e.checkDeploymentRollout(ctx, ns, name)
	}
}

// checkDeploymentRollout 检查 Deployment rollout 是否完成：
// observedGeneration 追上、新模板副本全部更新且可用、无旧版本副本残留
func (e *K8sExecutor) checkDeploymentRollout(ctx context.Context, ns, name string) verifyResult {
	dep, err := e.k8sClient.AppsV1().Deployments(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return verifyResult{ok: false, transient: true, message: fmt.Sprintf("获取 Deployment 失败: %v", err)}
	}
	return deploymentRolloutStatus(dep)
}

// deploymentRolloutStatus 基于 Deployment 对象判定 rollout 是否健康完成（纯函数，便于快照路径复用）
func deploymentRolloutStatus(dep *appsv1.Deployment) verifyResult {
	desired := int32(1)
	if dep.Spec.Replicas != nil {
		desired = *dep.Spec.Replicas
	}
	st := dep.Status
	if st.ObservedGeneration < dep.Generation {
		return verifyResult{ok: false, message: fmt.Sprintf("控制器尚未处理最新变更（observedGeneration %d < %d）", st.ObservedGeneration, dep.Generation)}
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
	if st.AvailableReplicas < desired {
		return verifyResult{ok: false, message: fmt.Sprintf("等待可用副本（%d/%d 可用）", st.AvailableReplicas, desired)}
	}
	if st.Replicas > st.UpdatedReplicas {
		return verifyResult{ok: false, message: fmt.Sprintf("旧版本副本回收中（总副本 %d，新副本 %d）", st.Replicas, st.UpdatedReplicas)}
	}
	return verifyResult{ok: true, message: fmt.Sprintf("rollout 完成（%d/%d 副本就绪）", st.AvailableReplicas, desired)}
}

// checkNewPodReady 检查旧 Pod 被替换后，真替身是否持续就绪。
// 两条路径：同名重建（StatefulSet/DaemonSet，Get 命中、UID 变）直接判该 Pod；
// 改名重建（Deployment/RS/Job，Get 落空）按"当前 Pod − 执行前兄弟 UID 集合"识别替身，
// 不再对名字序第一个 Pod 下结论（那通常是动作前就健康的兄弟，不是替身）。
func (e *K8sExecutor) checkNewPodReady(ctx context.Context, ns, name string, oldPod podSnapshot, tracker *verifyTracker) verifyResult {
	pod, err := e.k8sClient.CoreV1().Pods(ns).Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		if oldPod.uid != "" && pod.UID == oldPod.uid {
			return verifyResult{ok: false, message: fmt.Sprintf("原 Pod 仍在（状态 %s），尚未被替换", pod.Status.Phase)}
		}
		// 名字相同但 UID 不同：就是替身本身
		return e.assessPodsReady([]*corev1.Pod{pod}, tracker)
	}

	// 原 Pod 已消失：用执行前快照的控制器选择器找替代 Pod
	if !oldPod.controller || oldPod.selector == "" {
		return verifyResult{ok: false, message: fmt.Sprintf("原 Pod 已删除，且无控制器快照可定位替代 Pod（%s）", name)}
	}
	pods, listErr := e.k8sClient.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{LabelSelector: oldPod.selector})
	if listErr != nil {
		return verifyResult{ok: false, transient: true, message: fmt.Sprintf("列出 %s 的 Pod 失败: %v", oldPod.ownerName, listErr)}
	}
	var replacements []*corev1.Pod
	for i := range pods.Items {
		p := &pods.Items[i]
		if p.DeletionTimestamp != nil {
			continue
		}
		if len(oldPod.siblingUIDs) > 0 {
			// 执行前就存在的兄弟（含旧 Pod）一律排除，剩下的才是真替身
			if oldPod.siblingUIDs[p.UID] {
				continue
			}
		} else if oldPod.uid != "" && p.UID == oldPod.uid {
			// 兄弟快照缺失时退化为仅排除旧 UID
			continue
		}
		replacements = append(replacements, p)
	}
	if len(replacements) == 0 {
		return verifyResult{ok: false, message: fmt.Sprintf("%s 尚未创建替代 Pod", oldPod.ownerName)}
	}
	return e.assessPodsReady(replacements, tracker)
}

// assessPodsReady 要求所有替身持续就绪（≥graceReady 且重启次数不增长）才算通过，
// 任一替身未就绪/就绪不稳即取最差结论，避免健康兄弟掩盖崩溃替身、OOM 间歇 Ready 蒙混。
func (e *K8sExecutor) assessPodsReady(pods []*corev1.Pod, tracker *verifyTracker) verifyResult {
	allStable := true
	worstMsg := ""
	for _, p := range pods {
		st := tracker.get(p.UID)
		restarts := totalRestartCount(p)
		if !isPodReady(p) {
			st.readySince = time.Time{}
			st.restarts = restarts
			allStable = false
			worstMsg = fmt.Sprintf("新 Pod %s 未就绪（状态 %s）", p.Name, p.Status.Phase)
			continue
		}
		// 首次就绪或重启次数增长（仍在崩溃循环）→ 重置持续就绪计时
		if st.readySince.IsZero() || restarts > st.restarts {
			st.readySince = time.Now()
		}
		st.restarts = restarts
		if time.Since(st.readySince) < graceReady {
			allStable = false
			worstMsg = fmt.Sprintf("新 Pod %s 持续就绪未满 %v（验证中）", p.Name, graceReady)
		}
	}
	if allStable {
		return verifyResult{ok: true, message: fmt.Sprintf("替代 Pod 已持续就绪（%d 个）", len(pods))}
	}
	return verifyResult{ok: false, message: worstMsg}
}

// podOwnerSelector 找到 Pod 的控制器（ReplicaSet→Deployment / StatefulSet / DaemonSet）及其标签选择器
func (e *K8sExecutor) podOwnerSelector(ctx context.Context, ns string, pod *corev1.Pod) (selector, ownerName string, err error) {
	for _, ref := range pod.OwnerReferences {
		switch ref.Kind {
		case "ReplicaSet":
			rs, rsErr := e.k8sClient.AppsV1().ReplicaSets(ns).Get(ctx, ref.Name, metav1.GetOptions{})
			if rsErr != nil {
				return "", "", fmt.Errorf("获取 ReplicaSet 失败: %w", rsErr)
			}
			for _, rsOwner := range rs.OwnerReferences {
				if rsOwner.Kind == "Deployment" {
					return metav1.FormatLabelSelector(rs.Spec.Selector), "Deployment " + rsOwner.Name, nil
				}
			}
			return metav1.FormatLabelSelector(rs.Spec.Selector), "ReplicaSet " + ref.Name, nil
		case "StatefulSet":
			sts, stsErr := e.k8sClient.AppsV1().StatefulSets(ns).Get(ctx, ref.Name, metav1.GetOptions{})
			if stsErr != nil {
				return "", "", fmt.Errorf("获取 StatefulSet 失败: %w", stsErr)
			}
			return metav1.FormatLabelSelector(sts.Spec.Selector), "StatefulSet " + ref.Name, nil
		case "DaemonSet":
			ds, dsErr := e.k8sClient.AppsV1().DaemonSets(ns).Get(ctx, ref.Name, metav1.GetOptions{})
			if dsErr != nil {
				return "", "", fmt.Errorf("获取 DaemonSet 失败: %w", dsErr)
			}
			return metav1.FormatLabelSelector(ds.Spec.Selector), "DaemonSet " + ref.Name, nil
		}
	}
	return "", "", fmt.Errorf("pod %s 没有控制器（裸 pod 删除后不会重建）", pod.Name)
}

func isPodReady(pod *corev1.Pod) bool {
	for _, c := range pod.Status.Conditions {
		if c.Type == corev1.PodReady && c.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

// recurrenceOutcome 就绪后回查告警的判定（纯函数，便于单测钉住消息契约）：
// 仍 firing → 「就绪·待告警恢复确认」success=true（resolved 链路延迟内属正常，不判失败）；
// 已 resolved → 「执行验证通过」。旧串「就绪但告警未恢复」不再产生（历史审计兼容由前端处理）。
func recurrenceOutcome(execMsg, verifyMsg string, stillFiring bool) (string, bool) {
	if stillFiring {
		return execMsg + " | 就绪·待告警恢复确认（resolved 链路延迟内属正常）: " + verifyMsg, true
	}
	return execMsg + " | 执行验证通过: " + verifyMsg, true
}

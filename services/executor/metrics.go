package executor

import (
	"time"

	ex "gitee.com/tddh/mutong/models/executor"
	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"
)

// P3 执行器指标标签取值：全部来自封闭枚举，外部输入的未知值一律映射为常量，
// 禁止把 plan.Action / plan.Kind 原值直接放进 label（高基数红线）。
const (
	execActionUnknown = "unknown"

	execKindPod         = "Pod"
	execKindDeployment  = "Deployment"
	execKindStatefulSet = "StatefulSet"
	execKindDaemonSet   = "DaemonSet"
	execKindConfigMap   = "ConfigMap"
	execKindSecret      = "Secret"
	execKindNone        = "none"  // 无派发目标（不支持的 action）
	execKindOther       = "other" // 作用对象不在封闭集合内（如 HPA、Job/CronJob/CRD）

	execResultSuccess  = "success"
	execResultFailed   = "failed"
	execResultPending  = "pending"  // 转人工审批，未派发
	execResultRejected = "rejected" // 守卫拒绝（不支持的 action / kind 白名单 / resourceVersion 不一致）
)

// executorDurationBuckets 覆盖 rollout_restart / rollout_undo 等长动作的同步派发耗时。
var executorDurationBuckets = []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600}

// executorExecutionsTotal 执行器同步派发计数（只统计 K8sExecutor.Execute 的出口，
// RecordAudit 仅落待审批提案、异步 verification 不计入）。
var executorExecutionsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "executor_executions_total",
	Help: "Total number of executor plan dispatches by action, target kind and result",
}, []string{"action", "kind", "result"})

// executorExecutionDurationSeconds 同步派发段耗时（进入实际 K8s 动作派发到派发返回；
// 早退拒绝/待审批不计，异步验证不计入）。
var executorExecutionDurationSeconds = prometheus.NewHistogramVec(prometheus.HistogramOpts{
	Name:    "executor_execution_duration_seconds",
	Help:    "Duration of the synchronous K8s dispatch segment of an executor action",
	Buckets: executorDurationBuckets,
}, []string{"action"})

// normalizeExecutorAction 把外部 action 归一为已知常量，未知值落到 unknown。
func normalizeExecutorAction(action ex.ActionType) string {
	switch action {
	case ex.ActionRestartPod, ex.ActionScaleDeployment, ex.ActionScaleWorkload, ex.ActionDeletePod,
		ex.ActionCreateHPA, ex.ActionUpdateHPA,
		ex.ActionUpdateConfigMap, ex.ActionUpdateSecret,
		ex.ActionUpdateResourceLimits, ex.ActionUpdateDeploymentImage,
		ex.ActionUpdateAnnotations, ex.ActionUpdateLabels,
		ex.ActionRolloutRestart, ex.ActionRolloutUndo:
		return string(action)
	default:
		return execActionUnknown
	}
}

// executorActionKinds 返回该动作可能作用的对象类型（封闭枚举）。
// 既用于启动预创建零值 series，也约束 normalizeExecutorKind 的取值范围。
func executorActionKinds(action ex.ActionType) []string {
	switch action {
	case ex.ActionRestartPod, ex.ActionDeletePod:
		return []string{execKindPod}
	case ex.ActionScaleDeployment, ex.ActionUpdateResourceLimits,
		ex.ActionUpdateAnnotations, ex.ActionUpdateLabels:
		// 这些动作的实现固定作用于 Deployment，与 plan.Kind 无关
		return []string{execKindDeployment}
	case ex.ActionScaleWorkload:
		// 按 planKind 分派（Deployment/StatefulSet；DaemonSet 在契约层拒绝）
		return []string{execKindDeployment, execKindStatefulSet, execKindOther}
	case ex.ActionUpdateDeploymentImage, ex.ActionRolloutRestart, ex.ActionRolloutUndo:
		// 按 planKind 分派，可作用于三种工作负载
		return []string{execKindDeployment, execKindStatefulSet, execKindDaemonSet, execKindOther}
	case ex.ActionUpdateConfigMap:
		return []string{execKindConfigMap}
	case ex.ActionUpdateSecret:
		return []string{execKindSecret}
	case ex.ActionCreateHPA, ex.ActionUpdateHPA:
		// 作用对象是 HorizontalPodAutoscaler，不在封闭集合内
		return []string{execKindOther}
	default:
		return []string{execKindNone}
	}
}

// normalizeExecutorKind 按实际作用对象确定性映射 kind；外部 plan.Kind 只在
// workload 级动作上参与判定，且仅白名单三种 kind 原样保留，其余归一为 other。
func normalizeExecutorKind(action ex.ActionType, rawKind string) string {
	switch action {
	case ex.ActionRestartPod, ex.ActionDeletePod:
		return execKindPod
	case ex.ActionScaleDeployment, ex.ActionUpdateResourceLimits,
		ex.ActionUpdateAnnotations, ex.ActionUpdateLabels:
		return execKindDeployment
	case ex.ActionScaleWorkload:
		switch rawKind {
		case "":
			return execKindDeployment
		case execKindDeployment, execKindStatefulSet:
			return rawKind
		default:
			return execKindOther
		}
	case ex.ActionUpdateDeploymentImage, ex.ActionRolloutRestart, ex.ActionRolloutUndo:
		switch rawKind {
		case "":
			// 与 planKind 同口径：空值按 Deployment 处理（兼容历史审计记录）
			return execKindDeployment
		case execKindDeployment, execKindStatefulSet, execKindDaemonSet:
			return rawKind
		default:
			return execKindOther
		}
	case ex.ActionUpdateConfigMap:
		return execKindConfigMap
	case ex.ActionUpdateSecret:
		return execKindSecret
	case ex.ActionCreateHPA, ex.ActionUpdateHPA:
		return execKindOther
	default:
		return execKindNone
	}
}

// recordExecutorOutcome 记录一次 Execute 出口的结果（不含耗时）。
func recordExecutorOutcome(action, kind, result string) {
	executorExecutionsTotal.WithLabelValues(action, kind, result).Inc()
}

// observeExecutorDispatchDuration 记录同步派发段耗时。
func observeExecutorDispatchDuration(action string, d time.Duration) {
	executorExecutionDurationSeconds.WithLabelValues(action).Observe(d.Seconds())
}

// initExecutorMetrics 启动预创建零值 series，避免进程重启后指标 No data。
func initExecutorMetrics() {
	results := []string{execResultSuccess, execResultFailed, execResultPending, execResultRejected}
	known := []ex.ActionType{
		ex.ActionRestartPod, ex.ActionScaleDeployment, ex.ActionDeletePod,
		ex.ActionCreateHPA, ex.ActionUpdateHPA,
		ex.ActionUpdateConfigMap, ex.ActionUpdateSecret,
		ex.ActionUpdateResourceLimits, ex.ActionUpdateDeploymentImage,
		ex.ActionUpdateAnnotations, ex.ActionUpdateLabels,
		ex.ActionRolloutRestart, ex.ActionRolloutUndo,
		ex.ActionType(execActionUnknown), // 未知 action 的归一落点
	}
	for _, a := range known {
		name := normalizeExecutorAction(a)
		for _, kind := range executorActionKinds(a) {
			for _, result := range results {
				executorExecutionsTotal.WithLabelValues(name, kind, result)
			}
		}
		// HistogramVec 用 WithLabelValues 创建 child（计数 0），不 Observe 0
		executorExecutionDurationSeconds.WithLabelValues(name)
	}
}

// executorPendingPlans 当前待审批计划数（gauge，无标签：只报 pending 当前状态，
// approved/rejected 是历史累计，报出来语义错）。启动即发布 0，避免重启后 No data。
var executorPendingPlans = prometheus.NewGauge(prometheus.GaugeOpts{
	Name: "executor_pending_plans",
	Help: "Current number of execution plans pending manual approval",
})

func init() {
	prometheus.MustRegister(executorPendingPlans)
	executorPendingPlans.Set(0)
	prometheus.MustRegister(executorExecutionsTotal, executorExecutionDurationSeconds)
	initExecutorMetrics()
}

// publishPendingPlans 每 30s 从审计存储刷新待审批 gauge；随 stopCh 退出。
func (e *K8sExecutor) publishPendingPlans(interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
			n, err := e.auditStore.CountPending()
			if err != nil {
				e.logger.Warn("Failed to count pending plans for metrics", zap.Error(err))
				continue
			}
			executorPendingPlans.Set(float64(n))
		}
	}
}

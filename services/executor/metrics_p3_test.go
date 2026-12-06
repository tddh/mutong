package executor

import (
	"context"
	"testing"

	cfg "gitee.com/tddh/mutong/config"
	ex "gitee.com/tddh/mutong/models/executor"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ---- 采集辅助：只读默认注册表，不改动任何 series ----

func p3Families(t *testing.T) map[string]*dto.MetricFamily {
	t.Helper()
	fams, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("gather 默认注册表失败: %v", err)
	}
	out := make(map[string]*dto.MetricFamily, len(fams))
	for _, f := range fams {
		out[f.GetName()] = f
	}
	return out
}

// p3Counter 读取指定标签组合的计数；第二个返回值表示该 series 是否存在。
func p3Counter(t *testing.T, action, kind, result string) (float64, bool) {
	t.Helper()
	f := p3Families(t)["executor_executions_total"]
	if f == nil {
		return 0, false
	}
	for _, m := range f.GetMetric() {
		labels := map[string]string{}
		for _, lp := range m.GetLabel() {
			labels[lp.GetName()] = lp.GetValue()
		}
		if labels["action"] == action && labels["kind"] == kind && labels["result"] == result {
			return m.GetCounter().GetValue(), true
		}
	}
	return 0, false
}

// p3DurationCount 读取指定 action 的直方图观测次数；第二个返回值表示该 series 是否存在。
func p3DurationCount(t *testing.T, action string) (uint64, bool) {
	t.Helper()
	f := p3Families(t)["executor_execution_duration_seconds"]
	if f == nil {
		return 0, false
	}
	for _, m := range f.GetMetric() {
		for _, lp := range m.GetLabel() {
			if lp.GetName() == "action" && lp.GetValue() == action {
				return m.GetHistogram().GetSampleCount(), true
			}
		}
	}
	return 0, false
}

// p3Totals 返回 executions 计数总和与 duration 观测总次数（用于增量断言）。
func p3Totals(t *testing.T) (float64, uint64) {
	t.Helper()
	fams := p3Families(t)
	var total float64
	if f := fams["executor_executions_total"]; f != nil {
		for _, m := range f.GetMetric() {
			total += m.GetCounter().GetValue()
		}
	}
	var obs uint64
	if f := fams["executor_execution_duration_seconds"]; f != nil {
		for _, m := range f.GetMetric() {
			obs += m.GetHistogram().GetSampleCount()
		}
	}
	return total, obs
}

// p3DurationBucketsOf 返回某个 action 直方图已注册的桶上界。
func p3DurationBucketsOf(t *testing.T, action string) []float64 {
	t.Helper()
	f := p3Families(t)["executor_execution_duration_seconds"]
	if f == nil {
		t.Fatalf("executor_execution_duration_seconds 未注册")
	}
	for _, m := range f.GetMetric() {
		for _, lp := range m.GetLabel() {
			if lp.GetName() == "action" && lp.GetValue() == action {
				var out []float64
				for _, b := range m.GetHistogram().GetBucket() {
					out = append(out, b.GetUpperBound())
				}
				return out
			}
		}
	}
	t.Fatalf("action=%s 的 duration series 不存在", action)
	return nil
}

func p3Deployment(ns, name string) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns, ResourceVersion: "100"},
		Spec: appsv1.DeploymentSpec{
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "nginx:1.0"}}},
			},
		},
	}
}

// ---- 归一化 ----

// P3：action 必须 switch 归一为 13 个已知常量，未知值落到 unknown（不得把外部原值放进 label）。
func TestP3NormalizeExecutorAction(t *testing.T) {
	known := map[ex.ActionType]string{
		ex.ActionRestartPod:            "restart_pod",
		ex.ActionScaleDeployment:       "scale_deployment",
		ex.ActionDeletePod:             "delete_pod",
		ex.ActionCreateHPA:             "create_hpa",
		ex.ActionUpdateHPA:             "update_hpa",
		ex.ActionUpdateConfigMap:       "update_configmap",
		ex.ActionUpdateSecret:          "update_secret",
		ex.ActionUpdateResourceLimits:  "update_resource_limits",
		ex.ActionUpdateDeploymentImage: "update_deployment_image",
		ex.ActionUpdateAnnotations:     "update_annotations",
		ex.ActionUpdateLabels:          "update_labels",
		ex.ActionRolloutRestart:        "rollout_restart",
		ex.ActionRolloutUndo:           "rollout_undo",
	}
	if len(known) != 13 {
		t.Fatalf("应覆盖 13 个已知动作，实际 %d", len(known))
	}
	for action, want := range known {
		if got := normalizeExecutorAction(action); got != want {
			t.Errorf("action %q 归一为 %q，期望 %q", action, got, want)
		}
	}
	for _, raw := range []ex.ActionType{"", "Restart", "delete_everything", "restart_pod;drop"} {
		if got := normalizeExecutorAction(raw); got != "unknown" {
			t.Errorf("未知 action %q 应归一为 unknown，got %q", raw, got)
		}
	}
}

// P3：kind 按实际作用对象确定性映射，封闭集合；外部 plan.Kind 原值不得进 label。
func TestP3NormalizeExecutorKind(t *testing.T) {
	cases := []struct {
		action ex.ActionType
		raw    string
		want   string
	}{
		{ex.ActionRestartPod, "Job", "Pod"},
		{ex.ActionDeletePod, "", "Pod"},
		{ex.ActionScaleDeployment, "StatefulSet", "Deployment"},
		{ex.ActionUpdateResourceLimits, "DaemonSet", "Deployment"},
		// update_deployment_image 实际按 planKind 分派（executeUpdateWorkloadImage），
		// 可作用于 Deployment/StatefulSet/DaemonSet
		{ex.ActionUpdateDeploymentImage, "", "Deployment"},
		{ex.ActionUpdateDeploymentImage, "Deployment", "Deployment"},
		{ex.ActionUpdateDeploymentImage, "StatefulSet", "StatefulSet"},
		{ex.ActionUpdateDeploymentImage, "DaemonSet", "DaemonSet"},
		{ex.ActionUpdateDeploymentImage, "Job", "other"},
		{ex.ActionUpdateAnnotations, "Job", "Deployment"},
		{ex.ActionUpdateLabels, "Job", "Deployment"},
		{ex.ActionRolloutRestart, "", "Deployment"},
		{ex.ActionRolloutRestart, "Deployment", "Deployment"},
		{ex.ActionRolloutRestart, "StatefulSet", "StatefulSet"},
		{ex.ActionRolloutRestart, "DaemonSet", "DaemonSet"},
		{ex.ActionRolloutRestart, "Job", "other"},
		{ex.ActionRolloutRestart, "CronJob", "other"},
		{ex.ActionRolloutUndo, "StatefulSet", "StatefulSet"},
		{ex.ActionRolloutUndo, "Job", "other"},
		{ex.ActionUpdateConfigMap, "Deployment", "ConfigMap"},
		{ex.ActionUpdateSecret, "Deployment", "Secret"},
		{ex.ActionCreateHPA, "Deployment", "other"},
		{ex.ActionUpdateHPA, "Deployment", "other"},
		{ex.ActionType("delete_everything"), "Deployment", "none"},
	}
	closed := map[string]bool{
		"Pod": true, "Deployment": true, "StatefulSet": true, "DaemonSet": true,
		"ConfigMap": true, "Secret": true, "none": true, "other": true,
	}
	for _, tc := range cases {
		got := normalizeExecutorKind(tc.action, tc.raw)
		if got != tc.want {
			t.Errorf("action=%s kind=%q 映射为 %q，期望 %q", tc.action, tc.raw, got, tc.want)
		}
		if !closed[got] {
			t.Errorf("action=%s kind=%q 映射出封闭集合外的值 %q", tc.action, tc.raw, got)
		}
	}
	// 归一结果必须落在该动作预注册的 kind 集合内（预创建 series 与实际取值不漂移）
	for _, action := range []ex.ActionType{
		ex.ActionRestartPod, ex.ActionDeletePod, ex.ActionScaleDeployment, ex.ActionCreateHPA,
		ex.ActionUpdateHPA, ex.ActionUpdateConfigMap, ex.ActionUpdateSecret, ex.ActionUpdateResourceLimits,
		ex.ActionUpdateDeploymentImage, ex.ActionUpdateAnnotations, ex.ActionUpdateLabels,
		ex.ActionRolloutRestart, ex.ActionRolloutUndo, ex.ActionType("bogus"),
	} {
		allowed := map[string]bool{}
		for _, k := range executorActionKinds(action) {
			allowed[k] = true
		}
		for _, raw := range []string{"", "Deployment", "StatefulSet", "DaemonSet", "Job", "Pod", "weird-kind"} {
			if got := normalizeExecutorKind(action, raw); !allowed[got] {
				t.Errorf("action=%s raw=%q 归一为 %q，不在该动作预注册 kind 集合 %v 内", action, raw, got, allowed)
			}
		}
	}
}

// ---- 启动预创建零值 series ----

// P3：启动即发布零值 series，避免重启后 No data；且覆盖全部 13 动作 + unknown。
func TestP3ZeroSeriesPreCreated(t *testing.T) {
	results := []string{"success", "failed", "pending", "rejected"}
	actions := []ex.ActionType{
		ex.ActionRestartPod, ex.ActionScaleDeployment, ex.ActionDeletePod, ex.ActionCreateHPA,
		ex.ActionUpdateHPA, ex.ActionUpdateConfigMap, ex.ActionUpdateSecret, ex.ActionUpdateResourceLimits,
		ex.ActionUpdateDeploymentImage, ex.ActionUpdateAnnotations, ex.ActionUpdateLabels,
		ex.ActionRolloutRestart, ex.ActionRolloutUndo, ex.ActionType("bogus"),
	}
	for _, action := range actions {
		name := normalizeExecutorAction(action)
		for _, kind := range executorActionKinds(action) {
			for _, result := range results {
				if _, ok := p3Counter(t, name, kind, result); !ok {
					t.Errorf("缺少预创建 series：action=%s kind=%s result=%s", name, kind, result)
				}
			}
		}
		if _, ok := p3DurationCount(t, name); !ok {
			t.Errorf("缺少预创建 duration series：action=%s", name)
		}
	}
	// 本包任何用例都不会触达的组合必须保持 0（证明预创建的是零值而非脏值）
	for _, tc := range []struct{ action, kind, result string }{
		{"create_hpa", "other", "failed"},
		{"update_secret", "Secret", "pending"},
		{"unknown", "none", "success"},
	} {
		v, ok := p3Counter(t, tc.action, tc.kind, tc.result)
		if !ok {
			t.Fatalf("缺少预创建 series：%v", tc)
		}
		if v != 0 {
			t.Errorf("series %v 应为 0，got %v", tc, v)
		}
	}
	if n, ok := p3DurationCount(t, "create_hpa"); !ok || n != 0 {
		t.Errorf("create_hpa duration 应存在且观测数为 0，got %d ok=%v", n, ok)
	}
}

// P3：分桶须覆盖 rollout_restart 等长动作。
func TestP3DurationBuckets(t *testing.T) {
	need := []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120, 300, 600}
	got := p3DurationBucketsOf(t, "rollout_restart")
	have := map[float64]bool{}
	for _, b := range got {
		have[b] = true
	}
	for _, b := range need {
		if !have[b] {
			t.Errorf("duration 分桶缺少 %v（现有 %v）", b, got)
		}
	}
}

// ---- 埋点行为 ----

// P3：result 由业务语义决定；duration 只覆盖同步派发段。
func TestP3ExecuteRecordsOutcomes(t *testing.T) {
	lowRisk := map[string]cfg.ActionConf{
		"restart_pod":     {Risk: "low", AutoThreshold: 0.7},
		"rollout_restart": {Risk: "low", AutoThreshold: 0.7},
	}

	t.Run("unsupported action → rejected，action=unknown，kind=none，不计 duration", func(t *testing.T) {
		e := newSecurityTestExecutor(t, executorConf(true, lowRisk))
		before, obsBefore := p3Totals(t)
		if _, err := e.Execute(context.Background(), ex.ExecutionPlan{
			ID: "u1", Action: ex.ActionType("delete_everything"), Namespace: "default", ResourceName: "x",
		}); err == nil {
			t.Fatal("不支持的 action 应返回错误")
		}
		after, obsAfter := p3Totals(t)
		if after-before != 1 {
			t.Errorf("executions 应 +1，got %v", after-before)
		}
		if obsAfter != obsBefore {
			t.Errorf("拒绝路径不得计 duration，got +%d", obsAfter-obsBefore)
		}
		if v, _ := p3Counter(t, "unknown", "none", "rejected"); v < 1 {
			t.Errorf("unknown/none/rejected 应 >=1，got %v", v)
		}
	})

	t.Run("未审批且自动模式关闭 → pending，不计 duration", func(t *testing.T) {
		e := newSecurityTestExecutor(t, executorConf(false, lowRisk), p3Deployment("default", "nginx"))
		before, obsBefore := p3Totals(t)
		res, err := e.Execute(context.Background(), ex.ExecutionPlan{
			ID: "p1", Action: ex.ActionUpdateAnnotations, Namespace: "default", ResourceName: "nginx",
			Annotations: map[string]string{"a": "b"},
		})
		if err != nil || res.Success {
			t.Fatalf("应转人工审批，res=%+v err=%v", res, err)
		}
		after, obsAfter := p3Totals(t)
		if after-before != 1 {
			t.Errorf("executions 应 +1，got %v", after-before)
		}
		if obsAfter != obsBefore {
			t.Errorf("待审批不得计 duration，got +%d", obsAfter-obsBefore)
		}
		if v, _ := p3Counter(t, "update_annotations", "Deployment", "pending"); v < 1 {
			t.Errorf("update_annotations/Deployment/pending 应 >=1，got %v", v)
		}
	})

	t.Run("自动模式开启但动作不在白名单 → pending，不计 duration", func(t *testing.T) {
		e := newSecurityTestExecutor(t, executorConf(true, lowRisk), p3Deployment("default", "nginx"))
		before, obsBefore := p3Totals(t)
		res, _ := e.Execute(context.Background(), ex.ExecutionPlan{
			ID: "p2", Action: ex.ActionRolloutRestart, Namespace: "default", ResourceName: "nginx", Confidence: 0.99,
		})
		if res.Success {
			t.Fatal("rollout_restart 不得自动执行")
		}
		after, obsAfter := p3Totals(t)
		if after-before != 1 {
			t.Errorf("executions 应 +1，got %v", after-before)
		}
		if obsAfter != obsBefore {
			t.Errorf("待审批不得计 duration，got +%d", obsAfter-obsBefore)
		}
		if v, _ := p3Counter(t, "rollout_restart", "Deployment", "pending"); v < 1 {
			t.Errorf("rollout_restart/Deployment/pending 应 >=1，got %v", v)
		}
	})

	t.Run("workload kind 不在白名单 → rejected，kind 归一为 other，不计 duration", func(t *testing.T) {
		e := newSecurityTestExecutor(t, executorConf(true, lowRisk), p3Deployment("default", "nginx"))
		before, obsBefore := p3Totals(t)
		res, err := e.Execute(context.Background(), ex.ExecutionPlan{
			ID: "r1", Action: ex.ActionRolloutRestart, Namespace: "default", ResourceName: "nginx",
			Kind: "Job", ApprovedBy: "admin",
		})
		if err == nil || res.Success {
			t.Fatalf("kind=Job 应被拒绝，res=%+v err=%v", res, err)
		}
		after, obsAfter := p3Totals(t)
		if after-before != 1 {
			t.Errorf("executions 应 +1，got %v", after-before)
		}
		if obsAfter != obsBefore {
			t.Errorf("拒绝路径不得计 duration，got +%d", obsAfter-obsBefore)
		}
		if v, _ := p3Counter(t, "rollout_restart", "other", "rejected"); v < 1 {
			t.Errorf("rollout_restart/other/rejected 应 >=1，got %v", v)
		}
	})

	t.Run("resourceVersion 不一致 → rejected，不计 duration", func(t *testing.T) {
		e := newSecurityTestExecutor(t, executorConf(true, lowRisk), p3Deployment("default", "nginx"))
		before, obsBefore := p3Totals(t)
		_, err := e.Execute(context.Background(), ex.ExecutionPlan{
			ID: "r2", Action: ex.ActionRolloutRestart, Namespace: "default", ResourceName: "nginx",
			Kind: "Deployment", ApprovedBy: "admin", ExpectedResourceVersion: "999",
		})
		if err == nil {
			t.Fatal("resourceVersion 不一致应拒绝执行")
		}
		after, obsAfter := p3Totals(t)
		if after-before != 1 {
			t.Errorf("executions 应 +1，got %v", after-before)
		}
		if obsAfter != obsBefore {
			t.Errorf("拒绝路径不得计 duration，got +%d", obsAfter-obsBefore)
		}
		if v, _ := p3Counter(t, "rollout_restart", "Deployment", "rejected"); v < 1 {
			t.Errorf("rollout_restart/Deployment/rejected 应 >=1，got %v", v)
		}
	})

	t.Run("派发成功 → success，duration 观测 +1", func(t *testing.T) {
		e := newSecurityTestExecutor(t, executorConf(true, lowRisk), p3Deployment("default", "nginx"))
		before, obsBefore := p3Totals(t)
		dBefore, _ := p3DurationCount(t, "update_annotations")
		res, err := e.Execute(context.Background(), ex.ExecutionPlan{
			ID: "s1", Action: ex.ActionUpdateAnnotations, Namespace: "default", ResourceName: "nginx",
			ApprovedBy: "admin", Annotations: map[string]string{"a": "b"},
		})
		if err != nil || !res.Success {
			t.Fatalf("应执行成功，res=%+v err=%v", res, err)
		}
		after, obsAfter := p3Totals(t)
		if after-before != 1 {
			t.Errorf("executions 应 +1，got %v", after-before)
		}
		if obsAfter-obsBefore != 1 {
			t.Errorf("派发段 duration 应 +1，got +%d", obsAfter-obsBefore)
		}
		dAfter, _ := p3DurationCount(t, "update_annotations")
		if dAfter-dBefore != 1 {
			t.Errorf("update_annotations duration 应 +1，got +%d", dAfter-dBefore)
		}
		if v, _ := p3Counter(t, "update_annotations", "Deployment", "success"); v < 1 {
			t.Errorf("update_annotations/Deployment/success 应 >=1，got %v", v)
		}
	})

	t.Run("派发失败 → failed，duration 观测 +1", func(t *testing.T) {
		e := newSecurityTestExecutor(t, executorConf(true, lowRisk))
		before, obsBefore := p3Totals(t)
		res, err := e.Execute(context.Background(), ex.ExecutionPlan{
			ID: "f1", Action: ex.ActionUpdateAnnotations, Namespace: "default", ResourceName: "missing",
			ApprovedBy: "admin", Annotations: map[string]string{"a": "b"},
		})
		if err == nil || res.Success {
			t.Fatalf("目标不存在应失败，res=%+v err=%v", res, err)
		}
		after, obsAfter := p3Totals(t)
		if after-before != 1 {
			t.Errorf("executions 应 +1，got %v", after-before)
		}
		if obsAfter-obsBefore != 1 {
			t.Errorf("派发段 duration 应 +1（失败也计时），got +%d", obsAfter-obsBefore)
		}
		if v, _ := p3Counter(t, "update_annotations", "Deployment", "failed"); v < 1 {
			t.Errorf("update_annotations/Deployment/failed 应 >=1，got %v", v)
		}
	})
}

// P3：RecordAudit 只落待审批提案，不计入执行计数与耗时（避免与 pending gauge 重复）。
func TestP3RecordAuditNotCounted(t *testing.T) {
	e := newSecurityTestExecutor(t, executorConf(true, nil))
	before, obsBefore := p3Totals(t)
	if err := e.RecordAudit(context.Background(), ex.AuditLog{
		ID:   "a1",
		Plan: ex.ExecutionPlan{ID: "a1", Action: ex.ActionRolloutRestart, Namespace: "default", ResourceName: "nginx"},
	}); err != nil {
		t.Fatalf("RecordAudit 失败: %v", err)
	}
	after, obsAfter := p3Totals(t)
	if after != before {
		t.Errorf("RecordAudit 不得计入 executions，got %v", after-before)
	}
	if obsAfter != obsBefore {
		t.Errorf("RecordAudit 不得计入 duration，got +%d", obsAfter-obsBefore)
	}
}

// P3：高基数红线——任何 series 的标签值都必须落在封闭枚举内。
func TestP3NoRawLabelLeak(t *testing.T) {
	actions := map[string]bool{
		"restart_pod": true, "scale_deployment": true, "delete_pod": true, "create_hpa": true,
		"update_hpa": true, "update_configmap": true, "update_secret": true,
		"update_resource_limits": true, "update_deployment_image": true, "update_annotations": true,
		"update_labels": true, "rollout_restart": true, "rollout_undo": true, "unknown": true,
	}
	kinds := map[string]bool{
		"Pod": true, "Deployment": true, "StatefulSet": true, "DaemonSet": true,
		"ConfigMap": true, "Secret": true, "none": true, "other": true,
	}
	results := map[string]bool{"success": true, "failed": true, "pending": true, "rejected": true}

	f := p3Families(t)["executor_executions_total"]
	if f == nil {
		t.Fatal("executor_executions_total 未注册")
	}
	for _, m := range f.GetMetric() {
		for _, lp := range m.GetLabel() {
			switch lp.GetName() {
			case "action":
				if !actions[lp.GetValue()] {
					t.Errorf("action 标签越界：%q", lp.GetValue())
				}
			case "kind":
				if !kinds[lp.GetValue()] {
					t.Errorf("kind 标签越界：%q", lp.GetValue())
				}
			case "result":
				if !results[lp.GetValue()] {
					t.Errorf("result 标签越界：%q", lp.GetValue())
				}
			default:
				t.Errorf("出现未约定的标签：%s", lp.GetName())
			}
		}
	}
	d := p3Families(t)["executor_execution_duration_seconds"]
	if d == nil {
		t.Fatal("executor_execution_duration_seconds 未注册")
	}
	for _, m := range d.GetMetric() {
		for _, lp := range m.GetLabel() {
			if lp.GetName() != "action" {
				t.Errorf("duration 出现未约定的标签：%s", lp.GetName())
			}
			if !actions[lp.GetValue()] {
				t.Errorf("duration action 标签越界：%q", lp.GetValue())
			}
		}
	}
}

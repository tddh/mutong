package executor

import (
	"context"
	"sync"
	"testing"
	"time"

	"gitee.com/tddh/mutong/models/alert"
	"gitee.com/tddh/mutong/models/executor"
)

// recordingExecutor 记录落库的待审批计划，用于断言管道层的去重与生命周期
type recordingExecutor struct {
	MockExecutor
	mu      sync.Mutex
	audits  []executor.AuditLog
	pending bool // HasPendingPlan 返回值（由用例控制）
	cancels []string // CancelPendingPlans 收到的 fingerprint
	hasRep  bool     // RecordAudit 时 HasPendingPlan 是否已为 true（验证调用前先查重）
}

func (r *recordingExecutor) RecordAudit(_ context.Context, l executor.AuditLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.hasRep = r.pending
	r.audits = append(r.audits, l)
	r.pending = true // 落库后即为待审批，模拟真实存储
	return nil
}

func (r *recordingExecutor) HasPendingPlan(_ string, _ time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pending, nil
}

func (r *recordingExecutor) CancelPendingPlans(fp string, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.cancels = append(r.cancels, fp)
	r.pending = false
	return nil
}

// resolved 到达必调 CancelPendingPlans：否则旧计划残留并仍可被审批执行
func TestPipeline_ResolvedCancelsPendingPlans(t *testing.T) {
	p := NewAutoDiagnosisPipeline(nil, nil, nil, nil, true)
	exec := &recordingExecutor{}
	p.SetExecutor(exec)

	p.processAlert(context.Background(), &alert.ProcessedAlert{
		EnrichedAlert: alert.EnrichedAlert{Alert: alert.Alert{Fingerprint: "fp-r", Status: "resolved", StartsAt: time.Now()}},
	})
	if len(exec.cancels) != 1 || exec.cancels[0] != "fp-r" {
		t.Fatalf("resolved 应触发 CancelPendingPlans(fp-r)，got %v", exec.cancels)
	}
	if len(exec.audits) != 0 {
		t.Fatalf("resolved 不应落审计，got %d", len(exec.audits))
	}
}

// 恢复标记生命周期：resolved 置位，新 firing 周期清除
func TestPipeline_ResolvedFlagLifecycle(t *testing.T) {
	p := NewAutoDiagnosisPipeline(nil, nil, nil, nil, true)
	exec := &recordingExecutor{}
	p.SetExecutor(exec)
	fp := "fp-flag"
	start := time.Now().Add(-time.Minute)

	p.processAlert(context.Background(), &alert.ProcessedAlert{
		EnrichedAlert: alert.EnrichedAlert{Alert: alert.Alert{Fingerprint: fp, Status: "resolved", StartsAt: start}},
	})
	p.cycleMu.Lock()
	resolvedAt := p.resolvedFP[fp]
	p.cycleMu.Unlock()
	if resolvedAt.IsZero() {
		t.Fatal("resolved 后应标记 fingerprint 为已恢复")
	}

	p.processAlert(context.Background(), &alert.ProcessedAlert{
		EnrichedAlert: alert.EnrichedAlert{
			Alert:         alert.Alert{Fingerprint: fp, Status: "firing", StartsAt: start.Add(time.Hour)},
			ResourceType: "Pod", ResourceName: "p", Namespace: "default",
		},
	})
	p.cycleMu.Lock()
	resolvedAt = p.resolvedFP[fp]
	p.cycleMu.Unlock()
	if !resolvedAt.IsZero() {
		t.Fatal("新 firing 周期应清除恢复标记")
	}
}

// 落库前判定：告警已恢复 → 跳过；同周期已有 pending → 跳过；无 pending → 放行；
// 查重出错 → 保守放行（不丢计划）。2026-10-04 每 38s 重发刷出 58.9 万条 pending 的直接回归。
func TestShouldSkipPending(t *testing.T) {
	start := time.Now().Add(-time.Minute)
	alert := &alert.ProcessedAlert{
		EnrichedAlert: alert.EnrichedAlert{Alert: alert.Alert{Fingerprint: "fp", Status: "firing", StartsAt: start}},
	}

	exec := &recordingExecutor{}
	exec.pending = true
	if !shouldSkipPending(false, exec, alert) {
		t.Fatal("同周期已有 pending 应跳过")
	}
	exec.pending = false
	if shouldSkipPending(false, exec, alert) {
		t.Fatal("无 pending 应放行")
	}
	if !shouldSkipPending(true, exec, alert) {
		t.Fatal("告警已恢复应跳过")
	}
}

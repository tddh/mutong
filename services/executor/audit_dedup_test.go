package executor

import (
	"context"
	"strings"
	"testing"
	"time"

	"gitee.com/tddh/mutong/models/executor"
)

// 2026-10-04：AM 对持续 firing 告警每 38s 重发，每次重发都落一条「待审批」审计，刷出 58.9 万条。
// 以下用例钉住去重与生命周期能力。
func TestMemoryAuditStore_HasPendingPlan(t *testing.T) {
	s := &memoryAuditStore{}
	start := time.Now().Add(-time.Hour)
	fp := "fp-dup"
	s.Save(executor.AuditLog{
		ID: "a1", Plan: executor.ExecutionPlan{Fingerprint: fp},
		Result: executor.ExecutionResult{Success: false, Message: "pending approval (not auto-executed)"},
		Timestamp: start.Add(time.Minute),
	})
	pending, err := s.HasPendingPlan(fp, start)
	if err != nil || !pending {
		t.Fatalf("同周期已有未审批记录应为 pending: %v %v", pending, err)
	}

	// 审批后不再视为待审批
	s.logs[0].ApprovedBy = "admin"
	pending, _ = s.HasPendingPlan(fp, start)
	if pending {
		t.Fatal("已审批记录不应再算待审批")
	}

	// 不同 fingerprint 互不影响
	pending, _ = s.HasPendingPlan("fp-other", start)
	if pending {
		t.Fatal("不同 fingerprint 不应互相影响")
	}

	// 空 fingerprint 恒 false
	pending, _ = s.HasPendingPlan("", start)
	if pending {
		t.Fatal("空 fingerprint 应恒 false")
	}
}

// 上一故障周期的 pending 不阻塞新周期（进程重启后内存状态丢失，靠 startsAt 划界兜底）
func TestMemoryAuditPlan_OldCycleDoesNotBlockNewCycle(t *testing.T) {
	s := &memoryAuditStore{}
	fp := "fp-cycle"
	oldStart := time.Now().Add(-2 * time.Hour)
	s.Save(executor.AuditLog{
		ID: "old", Plan: executor.ExecutionPlan{Fingerprint: fp},
		Result:    executor.ExecutionResult{Success: false, Message: "pending approval (not auto-executed)"},
		Timestamp: oldStart.Add(time.Minute),
	})
	newStart := time.Now().Add(-time.Minute)
	pending, _ := s.HasPendingPlan(fp, newStart)
	if pending {
		t.Fatal("上一周期残留 pending 不应阻塞新周期")
	}
	pending, _ = s.HasPendingPlan(fp, oldStart)
	if !pending {
		t.Fatal("同周期应能查到 pending")
	}
}

// 告警恢复作废该周期 pending：之后既不算待审批，也不会阻塞下一次故障
func TestMemoryAuditStore_CancelPendingPlans(t *testing.T) {
	s := &memoryAuditStore{}
	fp := "fp-cancel"
	start := time.Now().Add(-time.Hour)
	s.Save(executor.AuditLog{
		ID: "a1", Plan: executor.ExecutionPlan{Fingerprint: fp},
		Result: executor.ExecutionResult{Success: false, Message: "pending approval (not auto-executed)"},
		Timestamp: start.Add(time.Minute),
	})
	if err := s.CancelPendingPlans(fp, start); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if !strings.HasPrefix(s.logs[0].Result.Message, "cancelled:") {
		t.Fatalf("作废后应以 cancelled: 前缀标记，got %q", s.logs[0].Result.Message)
	}
	pending, _ := s.HasPendingPlan(fp, start)
	if pending {
		t.Fatal("作废后不应再算待审批")
	}
}

// 状态接口等场景走 Count 不走 List
func TestMemoryAuditStore_Count_WithFilters(t *testing.T) {
	s := &memoryAuditStore{}
	s.Save(executor.AuditLog{ID: "a1", Plan: executor.ExecutionPlan{Action: "restart_pod", Fingerprint: "fp-1"}})
	s.Save(executor.AuditLog{ID: "a2", Plan: executor.ExecutionPlan{Action: "update_deployment_image", Fingerprint: "fp-2"}})

	all, _ := s.Count(nil)
	if all != 2 {
		t.Errorf("count all: want 2 got %d", all)
	}
	byAction, _ := s.Count(map[string]string{"action": "restart_pod"})
	if byAction != 1 {
		t.Errorf("count by action: want 1 got %d", byAction)
	}
}

func TestK8sExecutor_CountAuditLogs(t *testing.T) {
	e := &K8sExecutor{auditStore: &memoryAuditStore{}}
	n, err := e.CountAuditLogs(context.Background(), nil)
	if err != nil || n != 0 {
		t.Fatalf("empty store count: %d %v", n, err)
	}
}

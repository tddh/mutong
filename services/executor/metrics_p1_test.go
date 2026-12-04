package executor

import (
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"go.uber.org/zap"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	ex "gitee.com/tddh/mutong/models/executor"
)

// T5：CountPending 与 isPendingAudit 同口径——pending 计入，approved/auto/success/cancelled 不计。
func TestCountPending_MemoryStore(t *testing.T) {
	s := &memoryAuditStore{}
	now := time.Now()
	seed := func(id, msg string, success, auto bool, approver string) {
		s.Save(ex.AuditLog{
			ID: id, Plan: ex.ExecutionPlan{Fingerprint: "fp-" + id},
			Result:       ex.ExecutionResult{Success: success, Message: msg},
			AutoExecuted: auto, ApprovedBy: approver, Timestamp: now,
		})
	}
	seed("p1", "pending approval (not auto-executed)", false, false, "")
	seed("p2", "pending approval (not auto-executed)", false, false, "")
	seed("a1", "executed", true, false, "admin")             // 已审批
	seed("c1", "cancelled:alert resolved", false, false, "") // 已作废
	seed("x1", "auto done", true, true, "")                  // 自动执行成功

	n, err := s.CountPending()
	if err != nil || n != 2 {
		t.Fatalf("CountPending 应为 2（仅 p1/p2），got %d err %v", n, err)
	}

	// wrapper 同口径
	w := NewMemoryAuditLogStore().(*MemoryAuditLogStore)
	w.inner = s
	if n, err := w.CountPending(); err != nil || n != 2 {
		t.Fatalf("wrapper CountPending 应为 2，got %d err %v", n, err)
	}
}

// T5：PG（sqlite 同构）CountPending 与内存口径一致。
func TestCountPending_PostgresStore(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewPostgresAuditStore(zap.NewNop(), db, "exec_audit_pending_test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	seed := func(id, msg string, success, auto bool, approver string) {
		if err := store.Save(ex.AuditLog{
			ID: id, Plan: ex.ExecutionPlan{Fingerprint: "fp-" + id},
			Result:       ex.ExecutionResult{Success: success, Message: msg},
			AutoExecuted: auto, ApprovedBy: approver, Timestamp: now,
		}); err != nil {
			t.Fatal(err)
		}
	}
	seed("audit-1", "pending approval (not auto-executed)", false, false, "")
	seed("audit-2", "pending approval (not auto-executed)", false, false, "")
	seed("audit-3", "executed", true, false, "admin")
	seed("audit-4", "cancelled:alert resolved", false, false, "")

	n, err := store.CountPending()
	if err != nil || n != 2 {
		t.Fatalf("PG CountPending 应为 2，got %d err %v", n, err)
	}
}

// T5：gauge 启动即为 0（非 No data），发布后反映存储计数。
func TestPendingPlansGauge_Publish(t *testing.T) {
	if got := testutil.ToFloat64(executorPendingPlans); got != 0 {
		t.Fatalf("gauge 启动应为 0，got %v", got)
	}
	s := &memoryAuditStore{}
	s.Save(ex.AuditLog{
		ID: "g1", Plan: ex.ExecutionPlan{Fingerprint: "fp-g1"},
		Result:    ex.ExecutionResult{Success: false, Message: "pending approval (not auto-executed)"},
		Timestamp: time.Now(),
	})
	n, _ := s.CountPending()
	executorPendingPlans.Set(float64(n))
	if got := testutil.ToFloat64(executorPendingPlans); got != 1 {
		t.Fatalf("发布后 gauge 应为 1，got %v", got)
	}
	executorPendingPlans.Set(0) // 还原，避免影响其他用例
}

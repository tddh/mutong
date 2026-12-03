package interfaces

import (
	"context"
	"time"

	ex "gitee.com/tddh/mutong/models/executor"
)

// Executor defines the remediation executor interface
type Executor interface {
	// Execute runs the given execution plan and returns the result
	Execute(ctx context.Context, plan ex.ExecutionPlan) (*ex.ExecutionResult, error)
	// IsAutoMode returns true if executor is running in autonomous (auto) mode
	IsAutoMode() bool
	// GetAuditLogs retrieves audit logs filtered by provided criteria
	GetAuditLogs(ctx context.Context, filters map[string]string) ([]ex.AuditLog, error)
	// CountAuditLogs 按过滤条件计数（状态页只需总数，不加载行数据）
	CountAuditLogs(ctx context.Context, filters map[string]string) (int64, error)
	// HasPendingPlan 当前告警周期（startsAt 起）是否已有未审批的待审批记录
	HasPendingPlan(fingerprint string, startsAt time.Time) (bool, error)
	// CancelPendingPlans 告警恢复时作废该周期的待审批记录（旧计划不得再被审批执行，也不阻塞下一周期）
	CancelPendingPlans(fingerprint string, startsAt time.Time) error
	// RecordAudit writes an audit log entry without executing, used to record plans generated but not executed
	RecordAudit(ctx context.Context, log ex.AuditLog) error
}

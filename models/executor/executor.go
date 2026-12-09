package executor

import "time"

// ActionType defines the kind of remediation action
type ActionType string

const (
	// ActionRestartPod restarts a Pod
	ActionRestartPod ActionType = "restart_pod"
	// ActionScaleDeployment scales a Deployment
	ActionScaleDeployment ActionType = "scale_deployment"
	// ActionScaleWorkload 按 kind 扩缩容工作负载（Deployment/StatefulSet；DaemonSet 无 replicas 拒绝）
	ActionScaleWorkload ActionType = "scale_workload"
	// ActionDeletePod deletes a Pod
	ActionDeletePod ActionType = "delete_pod"
	// ActionCreateHPA creates a HorizontalPodAutoscaler for a Deployment
	ActionCreateHPA ActionType = "create_hpa"
	// ActionUpdateHPA updates an existing HorizontalPodAutoscaler
	ActionUpdateHPA ActionType = "update_hpa"
	// ActionUpdateConfigMap updates a ConfigMap's data
	ActionUpdateConfigMap ActionType = "update_configmap"
	// ActionUpdateSecret updates a Secret's stringData
	ActionUpdateSecret ActionType = "update_secret"
	// ActionUpdateResourceLimits adjusts container CPU/Memory resource limits
	ActionUpdateResourceLimits ActionType = "update_resource_limits"
	// ActionUpdateDeploymentImage changes a Deployment's container image
	ActionUpdateDeploymentImage ActionType = "update_deployment_image"
	// ActionUpdateAnnotations patches resource annotations
	ActionUpdateAnnotations ActionType = "update_annotations"
	// ActionUpdateLabels patches resource labels
	ActionUpdateLabels ActionType = "update_labels"
	// ActionRolloutRestart triggers a rolling restart of a Deployment via pod template annotation
	ActionRolloutRestart ActionType = "rollout_restart"
	// ActionRolloutUndo rolls a Deployment back to a previous ReplicaSet revision
	ActionRolloutUndo ActionType = "rollout_undo"
)

// RiskLevel defines execution risk
type RiskLevel string

const (
	RiskLow    RiskLevel = "low"
	RiskMedium RiskLevel = "medium"
	RiskHigh   RiskLevel = "high"
)

// ExecutionPlan describes a planned remediation action
type ExecutionPlan struct {
	ID           string     `json:"id"`
	Action       ActionType `json:"action"`
	Target       string     `json:"target"` // e.g., namespace/name or resource identifier
	Namespace    string     `json:"namespace"`
	ResourceName string     `json:"resourceName"`
	// Kind 目标工作负载类型（Deployment/StatefulSet/DaemonSet）。
	// 空值按 Deployment 处理（兼容历史审计记录）。仅 workload 级动作使用。
	Kind          string            `json:"kind,omitempty"`
	Reason        string            `json:"reason"` // AI diagnosis conclusion
	Confidence    float64           `json:"confidence"`
	Risk          RiskLevel         `json:"risk"`
	ApprovedBy    string            `json:"approvedBy"`  // empty if auto, username if approved
	Fingerprint   string            `json:"fingerprint"` // alert fingerprint this plan was derived from
	Replicas      int32             `json:"replicas"`    // desired number of replicas for deployments
	MinReplicas   int32             `json:"minReplicas"`
	MaxReplicas   int32             `json:"maxReplicas"`
	TargetCPU     int32             `json:"targetCpu"`
	TargetMemory  int32             `json:"targetMemory,omitempty"`
	CreatedAt     time.Time         `json:"createdAt"`
	ConfigData    map[string]string `json:"configData,omitempty"`
	Annotations   map[string]string `json:"annotations,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	Image         string            `json:"image,omitempty"`
	ContainerName string            `json:"containerName,omitempty"`
	Revision      int64             `json:"revision,omitempty"` // target revision for rollout_undo, 0 = previous
	// ExpectedGeneration 提案时目标对象的 metadata.generation（仅 spec 变更递增）。
	// 执行前与实时值比对，防止基于陈旧提案误改；旧提案无该字段时回退 ExpectedResourceVersion。
	ExpectedGeneration int64 `json:"expectedGeneration,omitempty"`
	// ExpectedResourceVersion 兼容旧提案：提案时对象的 resourceVersion。
	// 注意 resourceVersion 会因 controller 写 status 变化，新提案优先使用 Generation。
	ExpectedResourceVersion string `json:"expectedResourceVersion,omitempty"`
	OldTemplateJSON         string `json:"oldTemplateJson,omitempty"` // internal: pre-change pod template snapshot for auto-rollback
}

// ExecutionResult records the outcome of an execution
type ExecutionResult struct {
	Success   bool      `json:"success"`
	Message   string    `json:"message"`
	AuditID   string    `json:"auditId"`
	Timestamp time.Time `json:"timestamp"`
}

// AuditLog stores execution history
type AuditLog struct {
	ID           string          `json:"id"`
	Plan         ExecutionPlan   `json:"plan"`
	Result       ExecutionResult `json:"result"`
	AutoExecuted bool            `json:"autoExecuted"`
	ApprovedBy   string          `json:"approvedBy,omitempty"`
	Timestamp    time.Time       `json:"timestamp"`
}

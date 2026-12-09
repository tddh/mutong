package mcp

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	ex "gitee.com/tddh/mutong/models/executor"
)

// handleScaleWorkload 泛化扩缩容提案（N3）：Deployment/StatefulSet。
// DaemonSet 无 replicas 语义，契约层拒绝；执行器按 planKind 分发 scale 子资源。
func (s *Server) handleScaleWorkload(ctx context.Context, args map[string]string) (string, error) {
	namespace := args["namespace"]
	name := args["name"]
	fingerprint := args["fingerprint"]
	if namespace == "" || name == "" || fingerprint == "" || args["replicas"] == "" {
		return "", fmt.Errorf("kind、namespace、name、replicas、fingerprint 均为必填")
	}
	kind, err := resolveWorkloadKind(args["kind"])
	if err != nil {
		return "", err
	}
	if kind == "DaemonSet" {
		return "", fmt.Errorf("kind=DaemonSet 无 replicas 字段（副本数由节点数决定），不支持扩缩容；请给人工建议")
	}
	if !isValidNamespace(namespace) {
		return "", fmt.Errorf("invalid namespace: %s", namespace)
	}
	if !isValidResourceName(name) {
		return "", fmt.Errorf("invalid workload name: %s", name)
	}
	replicas, err := strconv.Atoi(args["replicas"])
	if err != nil || replicas < 0 || replicas > 1000 {
		return "", fmt.Errorf("replicas 必须为 0-1000 的整数: %s", args["replicas"])
	}
	return s.planAndSubmit(ctx, ex.ActionScaleWorkload, ex.RiskMedium, namespace, name, fingerprint, args["reason"], func(p *ex.ExecutionPlan) {
		p.Kind = kind
		p.Replicas = int32(replicas) //nolint:gosec // 上面已校验 0-1000
	})
}

// handleRolloutUndoWorkload 泛化回滚提案（N4）：Deployment 走 ReplicaSet，StatefulSet 走 ControllerRevision。
// DaemonSet 拒绝；StatefulSet 的 volumeClaimTemplates 差异由执行器守卫拒绝。
func (s *Server) handleRolloutUndoWorkload(ctx context.Context, args map[string]string) (string, error) {
	namespace := args["namespace"]
	name := args["name"]
	fingerprint := args["fingerprint"]
	if namespace == "" || name == "" || fingerprint == "" {
		return "", fmt.Errorf("kind、namespace、name、fingerprint 均为必填")
	}
	kind, err := resolveWorkloadKind(args["kind"])
	if err != nil {
		return "", err
	}
	if kind == "DaemonSet" {
		return "", fmt.Errorf("kind=DaemonSet 不支持 rollout undo（无副本历史语义）；请用 update_workload_image 改回旧镜像")
	}
	if !isValidNamespace(namespace) {
		return "", fmt.Errorf("invalid namespace: %s", namespace)
	}
	if !isValidResourceName(name) {
		return "", fmt.Errorf("invalid workload name: %s", name)
	}
	var revision int64
	if v := strings.TrimSpace(args["revision"]); v != "" {
		parsed, perr := strconv.ParseInt(v, 10, 64)
		if perr != nil || parsed <= 0 {
			return "", fmt.Errorf("revision 必须为正整数: %s", args["revision"])
		}
		revision = parsed
	}
	rv, gen := s.workloadVersion(kind, name, namespace)
	return s.proposalAndRecord(ctx, ex.ActionRolloutUndo, ex.RiskHigh, namespace, name, fingerprint, args["reason"], func(p *ex.ExecutionPlan) {
		p.Kind = kind
		p.Revision = revision
		p.ExpectedGeneration = gen
		p.ExpectedResourceVersion = rv
	})
}

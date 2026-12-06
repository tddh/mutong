package mcp

import (
	"context"
	"fmt"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	ex "gitee.com/tddh/mutong/models/executor"
)

// workloadToolKinds 泛化写工具接受的 kind 白名单。
// 其余类型在契约层拒绝并说明该改什么，不产生必然失败的待审批计划。
var workloadToolKinds = map[string]bool{
	"Deployment":  true,
	"StatefulSet": true,
	"DaemonSet":   true,
}

// workloadKindReject 不支持的 kind 的拒绝原因（含正确处置指引）。
func workloadKindReject(kind string) string {
	switch kind {
	case "Job":
		return "kind=Job 不支持在线改模板：Job 的 podTemplate 不可变，需删除重建。请给人工建议，不要生成执行计划"
	case "CronJob":
		return "kind=CronJob 不支持在线改模板：需修改 spec.jobTemplate（下次触发生效，当前 Pod 无效）。请给人工建议"
	case "Node":
		return "kind=Node 是静态 Pod：需修改节点上的 static pod 清单，不能通过 API 修复。请给人工建议"
	case "":
		return "kind 必填（Deployment/StatefulSet/DaemonSet）；先用 get_ownership_chain 确认 Pod 的最终 owner"
	default:
		return fmt.Sprintf("kind=%s 是 CRD 控制器：通用工具改不了内部模板，需修改该 CR 的 spec（operator reconcile 会还原直接改动）。请给人工建议，指出 CR 名与字段", kind)
	}
}

// resolveWorkloadKind 归一化 kind 参数：兼容小写与旧别名；不在白名单则返回拒绝原因。
func resolveWorkloadKind(raw string) (string, error) {
	k := strings.TrimSpace(raw)
	switch strings.ToLower(k) {
	case "deployment", "deploy":
		return "Deployment", nil
	case "statefulset", "sts":
		return "StatefulSet", nil
	case "daemonset", "ds":
		return "DaemonSet", nil
	}
	if workloadToolKinds[k] {
		return k, nil
	}
	return "", fmt.Errorf("%s", workloadKindReject(k))
}

// handleUpdateWorkloadImage 泛化改镜像提案：Deployment/StatefulSet/DaemonSet。
// 永远只生成待审批提议；执行前由执行器复核 resourceVersion（防陈旧快照误改）。
func (s *Server) handleUpdateWorkloadImage(ctx context.Context, args map[string]string) (string, error) {
	namespace := args["namespace"]
	name := args["name"]
	image := strings.TrimSpace(args["image"])
	fingerprint := args["fingerprint"]
	if namespace == "" || name == "" || image == "" || fingerprint == "" {
		return "", fmt.Errorf("namespace、name、image、fingerprint 均为必填")
	}
	kind, err := resolveWorkloadKind(args["kind"])
	if err != nil {
		return "", err
	}
	if !isValidNamespace(namespace) {
		return "", fmt.Errorf("invalid namespace: %s", namespace)
	}
	if !isValidResourceName(name) {
		return "", fmt.Errorf("invalid workload name: %s", name)
	}
	// 提案时记录 generation（仅 spec 变更递增）与 resourceVersion（兼容旧执行器）
	rv, gen := s.workloadVersion(kind, name, namespace)
	return s.proposalAndRecord(ctx, ex.ActionUpdateDeploymentImage, ex.RiskHigh, namespace, name, fingerprint, args["reason"], func(p *ex.ExecutionPlan) {
		p.Kind = kind
		p.Image = image
		p.ContainerName = args["container"]
		p.ExpectedGeneration = gen
		p.ExpectedResourceVersion = rv
	})
}

// handleRolloutRestartWorkload 泛化滚动重启提案：Deployment/StatefulSet/DaemonSet。
func (s *Server) handleRolloutRestartWorkload(ctx context.Context, args map[string]string) (string, error) {
	namespace := args["namespace"]
	name := args["name"]
	fingerprint := args["fingerprint"]
	if namespace == "" || name == "" || fingerprint == "" {
		return "", fmt.Errorf("namespace、name、fingerprint 均为必填")
	}
	kind, err := resolveWorkloadKind(args["kind"])
	if err != nil {
		return "", err
	}
	if !isValidNamespace(namespace) {
		return "", fmt.Errorf("invalid namespace: %s", namespace)
	}
	if !isValidResourceName(name) {
		return "", fmt.Errorf("invalid workload name: %s", name)
	}
	rv, gen := s.workloadVersion(kind, name, namespace)
	return s.proposalAndRecord(ctx, ex.ActionRolloutRestart, ex.RiskMedium, namespace, name, fingerprint, args["reason"], func(p *ex.ExecutionPlan) {
		p.Kind = kind
		p.ExpectedGeneration = gen
		p.ExpectedResourceVersion = rv
	})
}

// workloadVersion 取提案时刻工作负载的 API 实时 generation 与 resourceVersion。
// generation 只随 spec 变化递增，作为执行前一致性基准；resourceVersion 仅保留给旧执行器兼容。
// API 不可达/无此资源时返回空值，执行器跳过复核。
func (s *Server) workloadVersion(kind, name, namespace string) (string, int64) {
	if s.k8sClient == nil { // 保留具体指针判空：typed-nil 转接口后 != nil
		return "", 0
	}
	return workloadVersionFrom(s.k8sClient, kind, name, namespace)
}

// workloadVersionFrom 从任意 client-go 客户端采集目标工作负载的版本。
// 抽成 kubernetes.Interface 仅为可测；调用方仍需保留具体指针判空。
func workloadVersionFrom(c kubernetes.Interface, kind, name, namespace string) (string, int64) {
	if c == nil {
		return "", 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var rv string
	var gen int64
	switch kind {
	case "StatefulSet":
		if o, err := c.AppsV1().StatefulSets(namespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
			rv, gen = o.ResourceVersion, o.Generation
		}
	case "DaemonSet":
		if o, err := c.AppsV1().DaemonSets(namespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
			rv, gen = o.ResourceVersion, o.Generation
		}
	default:
		if o, err := c.AppsV1().Deployments(namespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
			rv, gen = o.ResourceVersion, o.Generation
		}
	}
	return rv, gen
}

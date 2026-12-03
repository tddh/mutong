package mcp

import (
	"context"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	diagnosis_svc "gitee.com/tddh/mutong/services/diagnosis"
)

// handleGetOwnershipChain 图读工具：Pod 归属链 + 可修复性判定 + 建议工具。
// 存活走图（OwnedBy 边，is_deleted:false），图查不到回退 API ownerReferences；
// API NotFound（资源已删除）转历史链，绝不输出「裸 Pod」误导结论。
func (s *Server) handleGetOwnershipChain(ctx context.Context, args map[string]string) (string, error) {
	kind := args["resource_type"]
	name := args["resource_name"]
	namespace := args["namespace"]
	if kind == "" || name == "" {
		return "", fmt.Errorf("resource_type and resource_name are required")
	}
	if !isValidResourceType(kind) {
		return "", fmt.Errorf("invalid resource type: %s", kind)
	}
	if !isValidResourceName(name) {
		return "", fmt.Errorf("invalid resource name: %s", name)
	}
	if namespace != "" && !isValidNamespace(namespace) {
		return "", fmt.Errorf("invalid namespace: %s", namespace)
	}
	if s.diagnosisEngine == nil {
		return "", fmt.Errorf("diagnosis engine not configured")
	}
	q := s.diagnosisEngine.GetTopologyQuerier()
	chain := q.QueryOwnershipChain(kind, name, namespace)
	if chain == nil || len(chain.Links) == 0 {
		// 图查不到（刚建的资源/图滞后/已删除）：回退 API ownerReferences
		if fb := s.ownershipChainFromAPI(ctx, kind, name, namespace); fb != "" {
			return fb, nil
		}
		// API 也拿不到：Pod 可能已删除（换镜像/重建）。ResolveUID 不筛 is_deleted，
		// 命中即走历史链（child 放开删除过滤、owner 限存活），禁止「裸 Pod」结论。
		if kind == "Pod" {
			if q.ResolveUID("Pod", name, namespace) != "" {
				if dc := q.QueryDeletedOwnershipChain(kind, name, namespace); dc != nil {
					var sb strings.Builder
					sb.WriteString(fmt.Sprintf("Pod/%s 已删除（K8s API 无此 Pod，图留存历史）。历史归属链:\n", name))
					sb.WriteString(diagnosis_svc.RenderOwnershipChain(dc))
					sb.WriteString("现存副本请查上述存活 owner；历史日志用 get_pod_logs_es。这是终态结论，请勿重复查询。\n")
					return sb.String(), nil
				}
			}
			// API 无此 Pod 且图无记录：无法区分「已删除」与「从未存在」，
			// 绝不沿用存活路径的「裸 Pod」判定（对已删除 Pod 是误导结论）
			return fmt.Sprintf("Pod/%s 在 K8s API 中不存在，图中也无记录（可能已删除/重建或超出留存期）。无法判定归属，这是终态结论，请勿重复查询；若为控制器管理的 Pod，现存副本请查其所属工作负载。", name), nil
		}
		if chain != nil && chain.Reason != "" {
			return fmt.Sprintf("%s/%s 归属链:\n%s", kind, name, chain.Reason), nil
		}
		return fmt.Sprintf("未找到 %s/%s 的归属链（图中无此节点或无 owner）", kind, name), nil
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("%s/%s 归属链:\n", kind, name))
	sb.WriteString(diagnosis_svc.RenderOwnershipChain(chain))
	if chain.ResourceVersion != "" {
		sb.WriteString("resourceVersion(图快照): " + chain.ResourceVersion + "（执行前将与 API 实时值复核）\n")
	}
	return sb.String(), nil
}

// ownershipChainFromAPI 图查不到时的回退：沿 API ownerReferences 上溯（最多 3 跳）。
func (s *Server) ownershipChainFromAPI(ctx context.Context, kind, name, namespace string) string {
	if s.k8sClient == nil || kind != "Pod" || namespace == "" {
		return ""
	}
	pod, err := s.k8sClient.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Pod/%s 归属链（图未命中，回退 API）:\n", name))
	curKind, curName := "Pod", name
	found := false
	for hop := 0; hop < 3; hop++ {
		var refs []ownerRef
		switch curKind {
		case "Pod":
			if hop == 0 {
				refs = toOwnerRefs(pod.OwnerReferences)
			} else {
				return sb.String()
			}
		case "ReplicaSet":
			rs, e := s.k8sClient.AppsV1().ReplicaSets(namespace).Get(ctx, curName, metav1.GetOptions{})
			if e != nil {
				return sb.String()
			}
			refs = toOwnerRefs(rs.OwnerReferences)
		default:
			return sb.String()
		}
		var controller *ownerRef
		for i := range refs {
			if refs[i].Controller {
				controller = &refs[i]
				break
			}
		}
		if controller == nil {
			break
		}
		found = true
		sb.WriteString(fmt.Sprintf("  └─ OwnedBy → %s/%s\n", controller.Kind, controller.Name))
		curKind, curName = controller.Kind, controller.Name
		if controller.Kind == "Deployment" || controller.Kind == "StatefulSet" || controller.Kind == "DaemonSet" {
			sb.WriteString(fmt.Sprintf("可修复性: 支持（建议工具: update_workload_image，kind=%s）\n", controller.Kind))
			return sb.String()
		}
	}
	if !found {
		sb.WriteString("可修复性: 不支持（无控制器，裸 Pod 删除/重启后不会重建，需人工处理）\n")
	} else {
		sb.WriteString(fmt.Sprintf("可修复性: 不支持通用执行工具（最终 owner %s/%s，需改其 spec 或人工处理）\n", curKind, curName))
	}
	return sb.String()
}

type ownerRef struct {
	Kind       string
	Name       string
	Controller bool
}

func toOwnerRefs(refs []metav1.OwnerReference) []ownerRef {
	out := make([]ownerRef, 0, len(refs))
	for _, r := range refs {
		out = append(out, ownerRef{Kind: r.Kind, Name: r.Name, Controller: r.Controller != nil && *r.Controller})
	}
	return out
}

// handleListWorkloadRevisions 图读工具：工作负载历史版本（revision → 镜像 → 是否生效）。
// Deployment 查 ReplicaSet 顶点；StatefulSet/DaemonSet 查 ControllerRevision 顶点。
func (s *Server) handleListWorkloadRevisions(ctx context.Context, args map[string]string) (string, error) {
	kind := args["kind"]
	name := args["name"]
	namespace := args["namespace"]
	if kind == "" || name == "" || namespace == "" {
		return "", fmt.Errorf("kind、name、namespace 均为必填")
	}
	if !isValidResourceType(kind) {
		return "", fmt.Errorf("invalid kind: %s", kind)
	}
	if !isValidResourceName(name) {
		return "", fmt.Errorf("invalid name: %s", name)
	}
	if !isValidNamespace(namespace) {
		return "", fmt.Errorf("invalid namespace: %s", namespace)
	}
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet":
	default:
		return "", fmt.Errorf("%s 无 revision 历史（仅 Deployment/StatefulSet/DaemonSet 支持）", kind)
	}
	if s.diagnosisEngine == nil {
		return "", fmt.Errorf("diagnosis engine not configured")
	}
	q := s.diagnosisEngine.GetTopologyQuerier()
	revisions := q.QueryWorkloadRevisions(kind, name, namespace)
	if len(revisions) == 0 {
		return fmt.Sprintf("%s/%s/%s 在图中无历史版本记录", kind, namespace, name), nil
	}
	return fmt.Sprintf("%s/%s/%s 历史版本（新→旧）:\n%s", kind, namespace, name, diagnosis_svc.RenderRevisions(revisions)), nil
}

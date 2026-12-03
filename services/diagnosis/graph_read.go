package diagnosis

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.uber.org/zap"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"gitee.com/tddh/mutong/models/diagnosis"
	"gitee.com/tddh/mutong/pkg/ngql"
)

// repairableKinds 支持通用执行工具在线改 podTemplate 的工作负载类型。
// 其余（Job/CronJob/CRD/Node/裸 Pod）在工具契约层拒绝，不产生必然失败的计划。
var repairableKinds = map[string]bool{
	"Deployment":  true,
	"StatefulSet": true,
	"DaemonSet":   true,
}

// imagePullWaitingReasons 容器因镜像/配置问题无法拉起的等待原因。
// 这类故障重启 Pod 无效，必须修正上层工作负载的模板。
var imagePullWaitingReasons = map[string]bool{
	"ImagePullBackOff":           true,
	"ErrImagePull":               true,
	"InvalidImageName":           true,
	"CreateContainerConfigError": true,
}

// IsImagePullReason 判断 waiting reason 是否属于镜像/配置拉取失败类。
func IsImagePullReason(reason string) bool { return imagePullWaitingReasons[reason] }

// QueryOwnershipChain 沿 OwnedBy 边多跳上溯（最多 3 跳），返回归属链与可修复性判定。
// 存活路径：全部走图（is_deleted:false）；图查不到时返回空链，由调用方决定是否回退 API。
func (q *TopologyQuerier) QueryOwnershipChain(kind, name, namespace string) *diagnosis.OwnershipChain {
	return q.queryOwnershipChain(kind, name, namespace, false)
}

// QueryDeletedOwnershipChain 已删除资源的历史归属链：起点与每跳 child 允许 is_deleted=true，
// owner 侧仍要求存活——活着的 owner 才是可修复目标；owner 也已删除则链到删除边界为止。
// 与存活路径的关键区别：查不到链时绝不判「裸 Pod」（资源已删除，无链 ≠ 无控制器）。
func (q *TopologyQuerier) QueryDeletedOwnershipChain(kind, name, namespace string) *diagnosis.OwnershipChain {
	return q.queryOwnershipChain(kind, name, namespace, true)
}

// queryOwnershipChain 归属链共用实现：includeDeletedChild=false 为存活路径（原契约），
// true 为已删除历史路径（child 不筛 is_deleted，空链不判裸资源）。
func (q *TopologyQuerier) queryOwnershipChain(kind, name, namespace string, includeDeletedChild bool) *diagnosis.OwnershipChain {
	sanitizer := ngql.NewSanitizer()
	if kind == "" || name == "" {
		return nil
	}
	// MATCH 模式属性只接受 key:value，IN 是 WHERE 谓词；已删除路径直接省略
	// is_deleted 过滤（true/false 全覆盖），owner 侧仍限定存活
	childFilter := "is_deleted:false"
	if includeDeletedChild {
		childFilter = ""
	}
	// 逐跳上溯：每跳取 controller_type=true 的 OwnedBy 边（一个资源可能有多个 owner，
	// 如 Pod 同时被 RS 与 Node 引用，只有 controller 才是模板归属）
	chain := &diagnosis.OwnershipChain{}
	curKind, curName, curNS := kind, name, namespace
	for range 3 {
		cp := fmt.Sprintf(`kind:%s, name:%s`,
			sanitizer.QuoteString(curKind), sanitizer.QuoteString(curName))
		if childFilter != "" {
			cp += ", " + childFilter
		}
		if curNS != "" {
			cp += fmt.Sprintf(`, name_space:%s`, sanitizer.QuoteString(curNS))
		}
		query := fmt.Sprintf(
			`MATCH (child:K8sResource{%s})-[e:OwnedBy]->(owner:K8sResource{is_deleted:false})
			 WHERE e.controller_type == true
			 RETURN owner.K8sResource.kind AS kind, owner.K8sResource.name AS name,
			 		owner.K8sResource.name_space AS ns, owner.K8sResource.uid AS uid
			 LIMIT 1`, cp)
		rs, err := q.graphDB.ExecuteAndCheck(query)
		if err != nil || rs == nil || rs.GetRowSize() == 0 {
			break
		}
		row, rerr := rs.GetRowValuesByIndex(0)
		if rerr != nil {
			break
		}
		link := diagnosis.OwnershipLink{
			Kind:      getStr(row, 0),
			Name:      getStr(row, 1),
			Namespace: getStr(row, 2),
			UID:       getStr(row, 3),
		}
		if link.Kind == "" || link.Name == "" {
			break
		}
		chain.Links = append(chain.Links, link)
		curKind, curName, curNS = link.Kind, link.Name, link.Namespace
		// Deployment/StatefulSet/DaemonSet 是模板终点，不再上溯（其 owner 可能是 CRD/operator，
		// 但改模板仍然有效——operator 会 reconcile 还原的情况由 Reason 提示）
		if repairableKinds[link.Kind] {
			break
		}
	}

	if len(chain.Links) == 0 {
		if includeDeletedChild {
			chain.Reason = "资源已删除且图中无存活控制器链（owner 可能也已删除或链超出留存期）：不能据此判定为裸资源，现存副本请查同名工作负载"
		} else {
			chain.Reason = "无控制器归属（裸 " + kind + "）：删除/重启后不会重建，需人工处理"
		}
		return chain
	}
	chain.FinalOwner = chain.Links[len(chain.Links)-1]
	switch {
	case repairableKinds[chain.FinalOwner.Kind]:
		chain.Repairable = true
		chain.SuggestedTool = "update_workload_image"
		chain.Reason = fmt.Sprintf("最终 owner 为 %s/%s，支持在线改模板（update_workload_image / rollout_restart_workload）",
			chain.FinalOwner.Kind, chain.FinalOwner.Name)
		if chain.FinalOwner.Kind == "StatefulSet" {
			chain.Reason += "；禁止修改 volumeClaimTemplates"
		}
		// 取链尾快照的 resourceVersion，供执行前复核
		chain.ResourceVersion = q.FetchResourceVersion(chain.FinalOwner.UID)
	case chain.FinalOwner.Kind == "Job" || chain.FinalOwner.Kind == "CronJob":
		chain.Reason = fmt.Sprintf("owner 为 %s/%s：Job 的 podTemplate 不可变，需删除重建；CronJob 需改 spec.jobTemplate（下次触发生效）。不生成执行计划，给人工建议",
			chain.FinalOwner.Kind, chain.FinalOwner.Name)
	case chain.FinalOwner.Kind == "Node":
		chain.Reason = "owner 为 Node（静态 Pod）：需修改节点上的 static pod 清单，不能通过 API 修复"
	default:
		chain.Reason = fmt.Sprintf("owner 为 CRD %s/%s：通用工具改不了内部模板，需修改该 CR 的 spec（由 operator reconcile）。不生成执行计划，给人工建议",
			chain.FinalOwner.Kind, chain.FinalOwner.Name)
	}
	if includeDeletedChild {
		chain.Reason = "（历史归属链，资源已删除；修复动作只作用于存活 owner）" + chain.Reason
	}
	return chain
}

// FetchResourceVersion 从图快照 resource_define 提取 resourceVersion（执行前复核基准）。
func (q *TopologyQuerier) FetchResourceVersion(uid string) string {
	if uid == "" {
		return ""
	}
	rd := q.FetchResourceDefine(uid)
	if rd == nil {
		return ""
	}
	rv, _, _ := unstructured.NestedString(rd.Object, "metadata", "resourceVersion")
	return rv
}

// FetchResourceDefine 从图取资源完整对象快照（spec+status）。不存在返回 nil。
func (q *TopologyQuerier) FetchResourceDefine(uid string) *unstructured.Unstructured {
	sanitizer := ngql.NewSanitizer()
	query := fmt.Sprintf(
		`FETCH PROP ON K8sResource %s YIELD K8sResource.resource_define AS rd, K8sResource.is_deleted AS deleted`,
		sanitizer.QuoteString(uid))
	rs, err := q.graphDB.ExecuteAndCheck(query)
	if err != nil || rs == nil || rs.GetRowSize() == 0 {
		return nil
	}
	row, rerr := rs.GetRowValuesByIndex(0)
	if rerr != nil {
		return nil
	}
	rdStr := getStr(row, 0)
	if rdStr == "" {
		return nil
	}
	// 图内 resource_define 是双重 JSON 编码（写入侧对字符串再 json.Marshal，
	// 与 services/k8sresource_relationships.go unmarshalResourceDefine 的存储契约一致）：
	// 先解出内层字符串，再反序列化为对象。
	inner, err := strconv.Unquote(rdStr)
	if err != nil {
		q.logger.Warn("FetchResourceDefine: unquote failed", zap.String("uid", uid), zap.Error(err))
		return nil
	}
	obj := &unstructured.Unstructured{}
	if err := obj.UnmarshalJSON([]byte(inner)); err != nil {
		q.logger.Warn("FetchResourceDefine: unmarshal failed", zap.String("uid", uid), zap.Error(err))
		return nil
	}
	return obj
}

// QueryWorkloadRevisions 从图取工作负载历史版本（Deployment→ReplicaSet 顶点；
// StatefulSet/DaemonSet→ControllerRevision 顶点），从 resource_define 提取各版镜像。
func (q *TopologyQuerier) QueryWorkloadRevisions(kind, name, namespace string) []diagnosis.WorkloadRevision {
	sanitizer := ngql.NewSanitizer()
	if !repairableKinds[kind] || name == "" || namespace == "" {
		return nil
	}
	var query string
	if kind == "Deployment" {
		// RS 的 ownerReferences 指向 Deployment；revision 在注解里，快照含全量对象
		query = fmt.Sprintf(
			`MATCH (rs:K8sResource{kind:"ReplicaSet", name_space:%s, is_deleted:false})-[:OwnedBy]->(d:K8sResource{kind:"Deployment", name:%s, name_space:%s, is_deleted:false})
			 RETURN rs.K8sResource.name AS name, rs.K8sResource.resource_define AS rd
			 LIMIT 30`,
			sanitizer.QuoteString(namespace), sanitizer.QuoteString(name), sanitizer.QuoteString(namespace))
	} else {
		query = fmt.Sprintf(
			`MATCH (cr:K8sResource{kind:"ControllerRevision", name_space:%s, is_deleted:false})-[:OwnedBy]->(w:K8sResource{kind:%s, name:%s, name_space:%s, is_deleted:false})
			 RETURN cr.K8sResource.name AS name, cr.K8sResource.resource_define AS rd
			 LIMIT 30`,
			sanitizer.QuoteString(namespace), sanitizer.QuoteString(kind),
			sanitizer.QuoteString(name), sanitizer.QuoteString(namespace))
	}
	rs, err := q.graphDB.ExecuteAndCheck(query)
	if err != nil || rs == nil {
		return nil
	}
	var revisions []diagnosis.WorkloadRevision
	for i := 0; i < rs.GetRowSize(); i++ {
		row, rerr := rs.GetRowValuesByIndex(i)
		if rerr != nil {
			continue
		}
		objName := getStr(row, 0)
		rdStr := getStr(row, 1)
		if rdStr == "" {
			continue
		}
		// 与 FetchResourceDefine 相同的存储契约：双重 JSON 编码，先 Unquote。
		inner, uerr := strconv.Unquote(rdStr)
		if uerr != nil {
			continue
		}
		obj := &unstructured.Unstructured{}
		if err := obj.UnmarshalJSON([]byte(inner)); err != nil {
			continue
		}
		rev := revisionOf(obj, kind)
		if rev <= 0 {
			continue
		}
		images := templateImages(obj, kind)
		active := false
		if kind == "Deployment" {
			replicas, found, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
			active = found && replicas > 0
		}
		revisions = append(revisions, diagnosis.WorkloadRevision{
			Revision: rev, Name: objName, Images: images, Active: active,
		})
	}
	sort.Slice(revisions, func(i, j int) bool { return revisions[i].Revision > revisions[j].Revision })
	return revisions
}

// revisionOf 提取版本号：Deployment 的 RS 用注解 deployment.kubernetes.io/revision；
// STS/DS 的 ControllerRevision 用顶层 revision 字段。
func revisionOf(obj *unstructured.Unstructured, ownerKind string) int64 {
	if ownerKind == "Deployment" {
		ann := obj.GetAnnotations()
		if v, err := strconv.ParseInt(ann["deployment.kubernetes.io/revision"], 10, 64); err == nil {
			return v
		}
		return 0
	}
	v, found, _ := unstructured.NestedInt64(obj.Object, "revision")
	if found {
		return v
	}
	return 0
}

// templateImages 从快照提取 podTemplate 的容器镜像列表。
// ControllerRevision 的模板在 data.spec（raw JSON 字段），RS/Deployment 在 spec.template。
func templateImages(obj *unstructured.Unstructured, ownerKind string) []string {
	var containers []interface{}
	if ownerKind == "Deployment" {
		c, found, _ := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
		if found {
			containers = c
		}
	} else {
		// ControllerRevision.data 是 RawExtension：JSON 里即模板对象 {"spec":{"containers":[...]}}
		data, found, _ := unstructured.NestedMap(obj.Object, "data")
		if found {
			c, ok, _ := unstructured.NestedSlice(data, "spec", "containers")
			if ok {
				containers = c
			}
		}
	}
	var images []string
	for _, c := range containers {
		cm, ok := c.(map[string]interface{})
		if !ok {
			continue
		}
		if img, ok := cm["image"].(string); ok && img != "" {
			images = append(images, img)
		}
	}
	return images
}

// QueryResourceEvents 从图的 Events 边取资源关联事件（含 API 侧 TTL 过期后仅图留存的历史）。
func (q *TopologyQuerier) QueryResourceEvents(uid string, limit int) []diagnosis.ResourceEvent {
	sanitizer := ngql.NewSanitizer()
	if uid == "" {
		return nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	query := fmt.Sprintf(
		`MATCH (ev:K8sResource{kind:"Event"})-[e:Events]->(target:K8sResource)
		 WHERE id(target) == %s
		 RETURN e.reason AS reason, e.type AS type, e.note AS note, e.eventTime AS et,
		 		ev.K8sResource.is_deleted AS deleted
		 LIMIT %d`,
		sanitizer.QuoteString(uid), limit)
	rs, err := q.graphDB.ExecuteAndCheck(query)
	if err != nil || rs == nil {
		return nil
	}
	var events []diagnosis.ResourceEvent
	for i := 0; i < rs.GetRowSize(); i++ {
		row, rerr := rs.GetRowValuesByIndex(i)
		if rerr != nil {
			continue
		}
		ev := diagnosis.ResourceEvent{
			Reason: getStr(row, 0),
			Type:   getStr(row, 1),
			Note:   getStr(row, 2),
		}
		if v, verr := row.GetValueByIndex(3); verr == nil {
			if v.IsString() {
				ev.EventTime, _ = v.AsString()
			} else if v.IsInt() {
				// timestamp() 存为 int（秒）
				iv, _ := v.AsInt()
				ev.EventTime = strconv.FormatInt(iv, 10)
			}
		}
		if v, verr := row.GetValueByIndex(4); verr == nil && v.IsBool() {
			ev.Deleted, _ = v.AsBool()
		}
		if ev.Reason != "" || ev.Note != "" {
			events = append(events, ev)
		}
	}
	return events
}

// PodSnapshotDetail 从图快照提取 Pod 的故障关键细节（waiting reason / 镜像 / rv）。
// 返回人类可读摘要与首个镜像类 waiting reason（供条件增强判定）。
func PodSnapshotDetail(obj *unstructured.Unstructured) (detail string, imagePullReason string) {
	if obj == nil || obj.GetKind() != "Pod" {
		return "", ""
	}
	var sb strings.Builder
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
	rv, _, _ := unstructured.NestedString(obj.Object, "metadata", "resourceVersion")
	sb.WriteString(fmt.Sprintf("phase=%s resourceVersion=%s\n", phase, rv))
	statuses, _, _ := unstructured.NestedSlice(obj.Object, "status", "containerStatuses")
	for _, s := range statuses {
		sm, ok := s.(map[string]interface{})
		if !ok {
			continue
		}
		cname, _ := sm["name"].(string)
		img, _ := sm["image"].(string)
		restarts, _ := sm["restartCount"].(int64)
		sb.WriteString(fmt.Sprintf("container %s: image=%s restarts=%d", cname, img, restarts))
		if waiting, ok, _ := unstructured.NestedMap(sm, "state", "waiting"); ok {
			reason, _ := waiting["reason"].(string)
			msg, _ := waiting["message"].(string)
			sb.WriteString(fmt.Sprintf(" waiting=%s (%s)", reason, truncateMsg(msg, 200)))
			if imagePullReason == "" && IsImagePullReason(reason) {
				imagePullReason = reason
			}
		}
		if term, ok, _ := unstructured.NestedMap(sm, "state", "terminated"); ok {
			reason, _ := term["reason"].(string)
			exitCode, _ := term["exitCode"].(int64)
			sb.WriteString(fmt.Sprintf(" terminated=%s exitCode=%d", reason, exitCode))
		}
		sb.WriteString("\n")
	}
	// spec 镜像（waiting 时 status.image 可能为空）
	specContainers, _, _ := unstructured.NestedSlice(obj.Object, "spec", "containers")
	for _, c := range specContainers {
		cm, ok := c.(map[string]interface{})
		if !ok {
			continue
		}
		cname, _ := cm["name"].(string)
		img, _ := cm["image"].(string)
		sb.WriteString(fmt.Sprintf("spec container %s: image=%s\n", cname, img))
	}
	secrets, _, _ := unstructured.NestedSlice(obj.Object, "spec", "imagePullSecrets")
	if len(secrets) > 0 {
		var names []string
		for _, s := range secrets {
			if sm, ok := s.(map[string]interface{}); ok {
				if n, ok := sm["name"].(string); ok {
					names = append(names, n)
				}
			}
		}
		sb.WriteString("imagePullSecrets: " + strings.Join(names, ",") + "\n")
	}
	return sb.String(), imagePullReason
}

func truncateMsg(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// RenderOwnershipChain 把归属链渲染为提示词/工具输出可读文本。
func RenderOwnershipChain(chain *diagnosis.OwnershipChain) string {
	if chain == nil {
		return ""
	}
	var sb strings.Builder
	for i, l := range chain.Links {
		sb.WriteString(strings.Repeat("  ", i))
		sb.WriteString(fmt.Sprintf("└─ OwnedBy → %s/%s", l.Kind, l.Name))
		if l.Namespace != "" {
			sb.WriteString(" (ns: " + l.Namespace + ")")
		}
		sb.WriteString("\n")
	}
	sb.WriteString("可修复性: ")
	if chain.Repairable {
		sb.WriteString("支持（建议工具: " + chain.SuggestedTool + "）")
	} else {
		sb.WriteString("不支持通用执行工具")
	}
	sb.WriteString("\n" + chain.Reason + "\n")
	return sb.String()
}

// RenderRevisions 把历史版本渲染为可读文本。
func RenderRevisions(revisions []diagnosis.WorkloadRevision) string {
	if len(revisions) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, r := range revisions {
		active := ""
		if r.Active {
			active = " [当前生效]"
		}
		sb.WriteString(fmt.Sprintf("revision %d%s: %s (%s)\n", r.Revision, active, strings.Join(r.Images, ", "), r.Name))
	}
	return sb.String()
}

// RenderEvents 把事件渲染为可读文本。
func RenderEvents(events []diagnosis.ResourceEvent) string {
	if len(events) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, ev := range events {
		hist := ""
		if ev.Deleted {
			hist = " [历史,API已过期]"
		}
		sb.WriteString(fmt.Sprintf("%s %s%s: %s (%s)\n", ev.Type, ev.Reason, hist, truncateMsg(ev.Note, 200), ev.EventTime))
	}
	return sb.String()
}

// buildOwnershipSummary 从快照已取回的节点与边推导 Pod 归属链（零额外遍历查询），
// 渲染为提示词摘要。链尾 workload 的 resourceVersion 需一次 FETCH（执行前复核基准）。
func (q *TopologyQuerier) buildOwnershipSummary(root diagnosis.TopologyNode, snapshot *diagnosis.TopologySnapshot) string {
	byUID := make(map[string]diagnosis.TopologyNode, len(snapshot.Nodes))
	for _, n := range snapshot.Nodes {
		byUID[n.UID] = n
	}
	// OwnedBy 出边：child → owner
	ownerOf := make(map[string]diagnosis.TopologyNode)
	for _, e := range snapshot.Edges {
		if e.Type != "OwnedBy" {
			continue
		}
		if owner, ok := byUID[e.To]; ok {
			ownerOf[e.From] = owner
		}
	}
	chain := &diagnosis.OwnershipChain{}
	cur := root.UID
	for hop := 0; hop < 3; hop++ {
		owner, ok := ownerOf[cur]
		if !ok || owner.UID == "" {
			break
		}
		chain.Links = append(chain.Links, diagnosis.OwnershipLink{
			Kind: owner.Kind, Name: owner.Name, Namespace: owner.Namespace, UID: owner.UID,
		})
		if repairableKinds[owner.Kind] {
			break
		}
		cur = owner.UID
	}
	if len(chain.Links) > 0 {
		chain.FinalOwner = chain.Links[len(chain.Links)-1]
	}
	// 快照边可能不全（LIMIT 截断）：链为空、或链尾不是模板终点/明确不可修复类型
	// （如只取到 ReplicaSet 这一中间层）时，回退完整图查询，避免把截断误判为 CRD。
	terminal := len(chain.Links) > 0 && (repairableKinds[chain.FinalOwner.Kind] ||
		chain.FinalOwner.Kind == "Job" || chain.FinalOwner.Kind == "CronJob" || chain.FinalOwner.Kind == "Node")
	if !terminal {
		if full := q.QueryOwnershipChain(root.Kind, root.Name, root.Namespace); full != nil && len(full.Links) > 0 {
			return RenderOwnershipChain(full)
		}
		if len(chain.Links) == 0 {
			return ""
		}
	}
	switch {
	case repairableKinds[chain.FinalOwner.Kind]:
		chain.Repairable = true
		chain.SuggestedTool = "update_workload_image"
		chain.Reason = fmt.Sprintf("最终 owner 为 %s/%s，支持在线改模板（update_workload_image / rollout_restart_workload）",
			chain.FinalOwner.Kind, chain.FinalOwner.Name)
		if chain.FinalOwner.Kind == "StatefulSet" {
			chain.Reason += "；禁止修改 volumeClaimTemplates"
		}
		chain.ResourceVersion = q.FetchResourceVersion(chain.FinalOwner.UID)
	case chain.FinalOwner.Kind == "Job" || chain.FinalOwner.Kind == "CronJob":
		chain.Reason = fmt.Sprintf("owner 为 %s/%s：Job 模板不可变需删除重建，CronJob 需改 jobTemplate。不生成执行计划",
			chain.FinalOwner.Kind, chain.FinalOwner.Name)
	case chain.FinalOwner.Kind == "Node":
		chain.Reason = "owner 为 Node（静态 Pod）：需改节点清单，不能通过 API 修复"
	default:
		chain.Reason = fmt.Sprintf("owner 为 CRD %s/%s：需修改该 CR 的 spec（operator reconcile），不生成执行计划",
			chain.FinalOwner.Kind, chain.FinalOwner.Name)
	}
	return RenderOwnershipChain(chain)
}

// refinePodCauseBySnapshot 用图快照的 waiting.reason 精化规则根因：
// 规则分析（analyzeRootCause）先于采集执行，拿不到快照细节；采集完成后，
// 若快照命中镜像类 waiting reason（K8s 标准枚举，不受自定义告警名影响），
// 把对应 Pod 根因置信度提到 0.9 并补证据，使 composite 判定跳过 LLM。
func refinePodCauseBySnapshot(causes []diagnosis.RootCause, ctx *PipelineContext) []diagnosis.RootCause {
	if ctx == nil || ctx.Topology == nil || ctx.Topology.ImagePullReason == "" {
		return causes
	}
	reason := ctx.Topology.ImagePullReason
	found := false
	for i := range causes {
		if causes[i].ResourceType != "Pod" {
			continue
		}
		found = true
		if causes[i].Confidence < 0.9 {
			causes[i].Confidence = 0.9
		}
		causes[i].Evidence = append(causes[i].Evidence,
			fmt.Sprintf("图快照 waiting.reason=%s（镜像拉取失败，重启无效）", reason))
	}
	if !found && ctx.Alert != nil {
		// alertname 未命中任何规则分支且无 summary 时 causes 为空——
		// 快照 waiting.reason 是确定性证据，直接补建 Pod 根因（规则直判）。
		causes = append(causes, diagnosis.RootCause{
			ResourceType: "Pod",
			ResourceName: ctx.Alert.ResourceName,
			Namespace:    ctx.Alert.Namespace,
			Confidence:   0.9,
			Evidence: []string{
				fmt.Sprintf("图快照 waiting.reason=%s（镜像拉取失败，重启无效）", reason),
				fmt.Sprintf("告警: %s", ctx.Alert.Labels["alertname"]),
			},
		})
	}
	return causes
}

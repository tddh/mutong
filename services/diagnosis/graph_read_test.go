package diagnosis

import (
	"strings"
	"testing"

	nebula "github.com/vesoft-inc/nebula-go/v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"gitee.com/tddh/mutong/models/diagnosis"
)

// 归属摘要：Pod→RS→Deployment 两跳，边方向已归一（child→owner）
func TestBuildOwnershipSummary_DeploymentChain(t *testing.T) {
	q := &TopologyQuerier{logger: &mockDiagLogger{}, graphDB: &mockDiagGraphDB{}}
	root := diagnosis.TopologyNode{UID: "pod-uid", Kind: "Pod", Name: "nginx-abc", Namespace: "default"}
	snapshot := &diagnosis.TopologySnapshot{
		Nodes: []diagnosis.TopologyNode{
			root,
			{UID: "rs-uid", Kind: "ReplicaSet", Name: "nginx-579d", Namespace: "default"},
			{UID: "dep-uid", Kind: "Deployment", Name: "nginx", Namespace: "default"},
		},
		Edges: []diagnosis.TopologyEdge{
			{From: "pod-uid", To: "rs-uid", Type: "OwnedBy"},
			{From: "rs-uid", To: "dep-uid", Type: "OwnedBy"},
		},
	}
	summary := q.buildOwnershipSummary(root, snapshot)
	if summary == "" {
		t.Fatal("expected ownership summary")
	}
	for _, want := range []string{"Deployment/nginx", "支持", "update_workload_image"} {
		if !contains(summary, want) {
			t.Errorf("summary missing %q: %s", want, summary)
		}
	}
}

// CRD owner → 不可修复，不产生执行计划指引
func TestBuildOwnershipSummary_CRDNotRepairable(t *testing.T) {
	q := &TopologyQuerier{logger: &mockDiagLogger{}, graphDB: &mockDiagGraphDB{}}
	root := diagnosis.TopologyNode{UID: "pod-uid", Kind: "Pod", Name: "pg-1", Namespace: "dg-one"}
	snapshot := &diagnosis.TopologySnapshot{
		Nodes: []diagnosis.TopologyNode{
			root,
			{UID: "cr-uid", Kind: "Cluster", Name: "pg", Namespace: "dg-one"},
		},
		Edges: []diagnosis.TopologyEdge{
			{From: "pod-uid", To: "cr-uid", Type: "OwnedBy"},
		},
	}
	summary := q.buildOwnershipSummary(root, snapshot)
	if !contains(summary, "CRD") || !contains(summary, "不生成执行计划") {
		t.Errorf("CRD owner must be marked non-repairable: %s", summary)
	}
}

// 裸 Pod（无 OwnedBy 边）→ 回退完整查询（mock 返回空）→ 空摘要不 panic
func TestBuildOwnershipSummary_BarePod(t *testing.T) {
	q := &TopologyQuerier{logger: &mockDiagLogger{}, graphDB: &mockDiagGraphDB{}}
	root := diagnosis.TopologyNode{UID: "pod-uid", Kind: "Pod", Name: "bare", Namespace: "default"}
	snapshot := &diagnosis.TopologySnapshot{Nodes: []diagnosis.TopologyNode{root}}
	_ = q.buildOwnershipSummary(root, snapshot) // 不 panic 即可（mock 图无数据）
}

// PodSnapshotDetail：镜像类 waiting reason 识别
func TestPodSnapshotDetail_ImagePullReason(t *testing.T) {
	obj := podUnstructured("bad-pod", "default", "ImagePullBackOff", "Back-off pulling image")
	detail, reason := PodSnapshotDetail(obj)
	if reason != "ImagePullBackOff" {
		t.Errorf("expected ImagePullBackOff, got %q", reason)
	}
	if !contains(detail, "image=bad:tag") || !contains(detail, "resourceVersion=42") {
		t.Errorf("detail missing image/rv: %s", detail)
	}
}

// 非镜像类 waiting（CrashLoop）不触发镜像增强
func TestPodSnapshotDetail_CrashLoopNotImagePull(t *testing.T) {
	obj := podUnstructured("crash-pod", "default", "CrashLoopBackOff", "back-off")
	_, reason := PodSnapshotDetail(obj)
	if reason != "" {
		t.Errorf("CrashLoopBackOff must not be image-pull reason, got %q", reason)
	}
}

func TestIsImagePullReason(t *testing.T) {
	for _, r := range []string{"ImagePullBackOff", "ErrImagePull", "InvalidImageName", "CreateContainerConfigError"} {
		if !IsImagePullReason(r) {
			t.Errorf("%s should be image-pull reason", r)
		}
	}
	for _, r := range []string{"CrashLoopBackOff", "ContainerCreating", ""} {
		if IsImagePullReason(r) {
			t.Errorf("%s must not be image-pull reason", r)
		}
	}
}

// revisionOf：Deployment RS 用注解；ControllerRevision 用顶层字段
func TestRevisionOf(t *testing.T) {
	rs := rsUnstructured("nginx-1", "3")
	if got := revisionOf(rs, "Deployment"); got != 3 {
		t.Errorf("RS revision = %d, want 3", got)
	}
	cr := crUnstructured("db-2", 2)
	if got := revisionOf(cr, "StatefulSet"); got != 2 {
		t.Errorf("CR revision = %d, want 2", got)
	}
}

// templateImages：RS 从 spec.template；CR 从 data.spec
func TestTemplateImages(t *testing.T) {
	rs := rsUnstructured("nginx-1", "3")
	imgs := templateImages(rs, "Deployment")
	if len(imgs) != 1 || imgs[0] != "nginx:1.0" {
		t.Errorf("RS images = %v", imgs)
	}
	cr := crUnstructured("db-2", 2)
	imgs = templateImages(cr, "StatefulSet")
	if len(imgs) != 1 || imgs[0] != "db:2.0" {
		t.Errorf("CR images = %v", imgs)
	}
}

// queryCaptureGraphDB 记录查询语句并返回空结果，用于断言 nGQL 过滤条件
type queryCaptureGraphDB struct{ queries []string }

func (m *queryCaptureGraphDB) Execute(query string) (*nebula.ResultSet, error) {
	m.queries = append(m.queries, query)
	return nil, nil
}

func (m *queryCaptureGraphDB) ExecuteAndCheck(query string) (*nebula.ResultSet, error) {
	return m.Execute(query)
}

// 已删除 Pod 的历史链：child 侧放开 is_deleted，owner 侧仍要求存活；
// 空链绝不判「裸 Pod」（已删除 ≠ 无控制器）
func TestQueryDeletedOwnershipChain_NoBarePodVerdict(t *testing.T) {
	g := &queryCaptureGraphDB{}
	q := &TopologyQuerier{logger: &mockDiagLogger{}, graphDB: g}
	chain := q.QueryDeletedOwnershipChain("Pod", "old-pod-abc", "default")
	if chain == nil {
		t.Fatal("expected chain object")
	}
	if contains(chain.Reason, "无控制器归属（裸") {
		t.Errorf("deleted pod must not be judged bare: %s", chain.Reason)
	}
	if !contains(chain.Reason, "已删除") {
		t.Errorf("reason must state deleted: %s", chain.Reason)
	}
	if len(g.queries) == 0 {
		t.Fatal("expected graph query")
	}
	q0 := g.queries[0]
	// 已删除路径：child 不带 is_deleted 过滤（MATCH 属性内不能用 IN）
	if contains(q0, "is_deleted:false})-[e:OwnedBy]") || contains(q0, "IN [false,true]") {
		t.Errorf("deleted path child must not filter is_deleted: %s", q0)
	}
	if !contains(q0, "owner:K8sResource{is_deleted:false}") {
		t.Errorf("owner filter must stay live-only: %s", q0)
	}
}

// 存活路径回归：child/owner 均 is_deleted:false，空链仍判裸 Pod（原契约不变）
func TestQueryOwnershipChain_LivePathUnchanged(t *testing.T) {
	g := &queryCaptureGraphDB{}
	q := &TopologyQuerier{logger: &mockDiagLogger{}, graphDB: g}
	chain := q.QueryOwnershipChain("Pod", "bare-pod", "default")
	if chain == nil || !contains(chain.Reason, "裸 Pod") {
		t.Errorf("live bare pod verdict must stay: %+v", chain)
	}
	if len(g.queries) == 0 || !contains(g.queries[0], "is_deleted:false") {
		t.Errorf("live path must keep strict filter: %v", g.queries)
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

// podUnstructured 构造带容器状态的 Pod 快照
func podUnstructured(name, ns, waitingReason, waitingMsg string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "v1", "kind": "Pod",
		"metadata": map[string]interface{}{"name": name, "namespace": ns, "resourceVersion": "42"},
		"spec": map[string]interface{}{
			"containers": []interface{}{map[string]interface{}{"name": "app", "image": "bad:tag"}},
		},
		"status": map[string]interface{}{
			"phase": "Pending",
			"containerStatuses": []interface{}{map[string]interface{}{
				"name": "app", "image": "bad:tag", "restartCount": int64(0),
				"state": map[string]interface{}{"waiting": map[string]interface{}{"reason": waitingReason, "message": waitingMsg}},
			}},
		},
	}}
}

// rsUnstructured 构造带 revision 注解与模板镜像的 ReplicaSet 快照
func rsUnstructured(name, revision string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apps/v1", "kind": "ReplicaSet",
		"metadata": map[string]interface{}{
			"name": name, "annotations": map[string]interface{}{"deployment.kubernetes.io/revision": revision},
		},
		"spec": map[string]interface{}{
			"replicas": int64(1),
			"template": map[string]interface{}{"spec": map[string]interface{}{
				"containers": []interface{}{map[string]interface{}{"name": "app", "image": "nginx:1.0"}},
			}},
		},
	}}
}

// crUnstructured 构造 ControllerRevision 快照（模板在 data.spec）
func crUnstructured(name string, revision int64) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "apps/v1", "kind": "ControllerRevision",
		"metadata": map[string]interface{}{"name": name},
		"revision": revision,
		"data": map[string]interface{}{"spec": map[string]interface{}{
			"containers": []interface{}{map[string]interface{}{"name": "app", "image": "db:2.0"}},
		}},
	}}
}

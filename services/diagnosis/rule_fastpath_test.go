package diagnosis

import (
	"encoding/json"
	"strings"
	"testing"

	nebula "github.com/vesoft-inc/nebula-go/v3"
	nebula0 "github.com/vesoft-inc/nebula-go/v3/nebula"
	nebulaGraph "github.com/vesoft-inc/nebula-go/v3/nebula/graph"

	alert_models "gitee.com/tddh/mutong/models/alert"
	"gitee.com/tddh/mutong/models/diagnosis"
)

// 1a-2：OOM/CPU 建议必须是 advisory（kubelet 已自动重启，restart_pod 无意义）
func TestKbOOMCPUAdvisory(t *testing.T) {
	kb := NewKnowledgeBase()
	for _, ev := range [][]string{
		{"Pod exceeded memory limit", "OOMKilled"},
		{"CPU throttling detected"},
	} {
		for _, s := range kb.GetSuggestions("Pod", ev) {
			if s.AutoFixable {
				t.Errorf("OOM/CPU 建议不应 AutoFixable（证据 %v）", ev)
			}
			if s.Action == "restart_pod" {
				t.Errorf("OOM/CPU 建议不应是 restart_pod（证据 %v）", ev)
			}
		}
	}
}

// 1b：ImagePull 规则分支 0.9 分
func TestAnalyzePodRootCause_ImagePull(t *testing.T) {
	e := &Engine{}
	alert := &alert_models.ProcessedAlert{
		EnrichedAlert: alert_models.EnrichedAlert{
			ResourceType: "Pod", ResourceName: "bad-pod", Namespace: "default",
			Alert: alert_models.Alert{
				Labels:      map[string]string{"alertname": "KubePodImagePullBackOff"},
				Annotations: map[string]string{},
			},
		},
	}
	causes := e.analyzePodRootCause(nil, "default", "bad-pod", alert)
	if len(causes) == 0 || causes[0].Confidence < 0.9 {
		t.Fatalf("ImagePull 规则应给 ≥0.9 分，got %+v", causes)
	}
}

// 1b：快照精化——自定义告警名（不含 ImagePull）也能被 waiting.reason 提分
func TestRefinePodCauseBySnapshot(t *testing.T) {
	causes := []diagnosis.RootCause{
		{ResourceType: "Pod", ResourceName: "p", Namespace: "default", Confidence: 0.5, Evidence: []string{"自定义告警"}},
	}
	ctx := &PipelineContext{Topology: &diagnosis.TopologySnapshot{ImagePullReason: "ImagePullBackOff"}}
	causes = refinePodCauseBySnapshot(causes, ctx)
	if causes[0].Confidence != 0.9 {
		t.Errorf("快照命中应提分到 0.9，got %v", causes[0].Confidence)
	}
	if !strings.Contains(strings.Join(causes[0].Evidence, " "), "ImagePullBackOff") {
		t.Error("证据应含 waiting.reason")
	}
	// 无快照/非镜像 reason 不动
	causes2 := []diagnosis.RootCause{{ResourceType: "Pod", Confidence: 0.5}}
	causes2 = refinePodCauseBySnapshot(causes2, &PipelineContext{})
	if causes2[0].Confidence != 0.5 {
		t.Error("无快照不应改分")
	}
	// causes 为空（alertname 未命中规则且无 summary）时快照补建根因
	ctx3 := &PipelineContext{
		Alert: &alert_models.ProcessedAlert{
			EnrichedAlert: alert_models.EnrichedAlert{
				ResourceType: "Pod", ResourceName: "p", Namespace: "default",
				Alert: alert_models.Alert{Labels: map[string]string{"alertname": "KubePodNotReady"}},
			},
		},
		Topology: &diagnosis.TopologySnapshot{ImagePullReason: "ErrImagePull"},
	}
	causes3 := refinePodCauseBySnapshot(nil, ctx3)
	if len(causes3) != 1 || causes3[0].Confidence != 0.9 || causes3[0].ResourceType != "Pod" {
		t.Errorf("空 causes 应补建 0.9 Pod 根因，got %+v", causes3)
	}
}

// 1b：知识库 ImagePull 条目命中
func TestKbImagePullSuggestion(t *testing.T) {
	kb := NewKnowledgeBase()
	suggestions := kb.GetSuggestions("Pod", []string{"告警: KubePodImagePullBackOff"})
	found := false
	for _, s := range suggestions {
		if strings.Contains(s.Description, "镜像拉取失败") {
			found = true
			if s.AutoFixable {
				t.Error("ImagePull 建议不应 AutoFixable")
			}
		}
	}
	if !found {
		t.Fatal("ImagePull 关键词应命中知识库条目")
	}
}

// rdResultSet 构造单行 resource_define 结果集（模拟图内存储形态）。
func rdResultSet(t *testing.T, rd string) *nebula.ResultSet {
	t.Helper()
	sv := []byte(rd)
	deleted := false
	ds := &nebula0.DataSet{
		ColumnNames: [][]byte{[]byte("rd"), []byte("deleted")},
		Rows: []*nebula0.Row{{Values: []*nebula0.Value{
			{SVal: sv},
			{BVal: &deleted},
		}}},
	}
	rs, err := nebula.GenResultSet(&nebulaGraph.ExecutionResponse{ErrorCode: 0, Data: ds})
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

type rdStubGraphDB struct{ rs *nebula.ResultSet }

func (m *rdStubGraphDB) Execute(string) (*nebula.ResultSet, error)         { return m.rs, nil }
func (m *rdStubGraphDB) ExecuteAndCheck(string) (*nebula.ResultSet, error) { return m.rs, nil }

// 1b：图内 resource_define 为双重 JSON 编码（写入侧对字符串再 json.Marshal），
// FetchResourceDefine 必须先 Unquote 再反序列化，否则快照增强链全断（2026-12-02 线上事故）。
func TestFetchResourceDefine_DoubleEncoded(t *testing.T) {
	podJSON := `{"apiVersion":"v1","kind":"Pod","metadata":{"name":"bad-pod","namespace":"default","resourceVersion":"123"},"status":{"phase":"Pending","containerStatuses":[{"name":"nginx","state":{"waiting":{"reason":"ImagePullBackOff","message":"not found"}}}]}}`
	encoded, _ := json.Marshal(podJSON) // 图内实际存储形态：JSON 字符串字面量
	q := &TopologyQuerier{logger: &mockDiagLogger{}, graphDB: &rdStubGraphDB{rs: rdResultSet(t, string(encoded))}}
	obj := q.FetchResourceDefine("uid-1")
	if obj == nil {
		t.Fatal("双重编码的 resource_define 应能解出对象")
	}
	if obj.GetKind() != "Pod" {
		t.Fatalf("kind 应为 Pod，got %s", obj.GetKind())
	}
	detail, ipr := PodSnapshotDetail(obj)
	if ipr != "ImagePullBackOff" {
		t.Fatalf("应提取 ImagePullBackOff，got %q", ipr)
	}
	if !strings.Contains(detail, "waiting=ImagePullBackOff") {
		t.Fatalf("detail 应含 waiting reason，got %q", detail)
	}
}
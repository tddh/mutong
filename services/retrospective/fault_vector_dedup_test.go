package retrospective

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"gitee.com/tddh/mutong/interfaces"
	diag_model "gitee.com/tddh/mutong/models/diagnosis"
	"gitee.com/tddh/mutong/models/retrospective"
)

// fakeEmbedLLM 只实现 GenerateEmbedding；Diagnose/Insights 不参与本测试。
type fakeEmbedLLM struct{ emb []float32 }

func (f *fakeEmbedLLM) Diagnose(ctx context.Context, prompt interfaces.DiagnosisPrompt) (*interfaces.LLMDiagnosisResult, error) {
	return nil, nil
}
func (f *fakeEmbedLLM) GeneratePostmortemInsights(ctx context.Context, prompt interfaces.PostmortemInsightsPrompt) (*interfaces.PostmortemInsightsResult, error) {
	return nil, nil
}
func (f *fakeEmbedLLM) GenerateEmbedding(ctx context.Context, text string) ([]float32, error) {
	return f.emb, nil
}

func newVectorTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// sqlite 无 pgvector：embedding 列以 TEXT 承载（写入侧本就格式化字符串后 ::vector，
	// sqlite 方言下 ::vector 不可用，故本测试不注入 embedding，只验证元数据去重路径）。
	if err := db.AutoMigrate(&diag_model.FaultReportVector{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// 重生成复盘不得累积同指纹多条向量：事务内删旧插新，且历史重复行一并清掉。
func TestSaveFaultReportVectorDedupByFingerprint(t *testing.T) {
	db := newVectorTestDB(t)
	svc := NewService(&mockRetroLogger{}, &mockRetroGraphDB{}, &mockRetroAlertProcessor{}, db, nil, nil)
	alert := makeRetroAlert("fp-dedup", "Pod", "pod-1", "default", "node-1", "KubePodNotReady", time.Now())

	// 预置历史重复行（模拟线上旧版按 report_id UPSERT 留下的两条）
	for _, rid := range []string{"old-report-1", "old-report-2"} {
		if err := db.Create(&diag_model.FaultReportVector{
			ReportID: rid, AlertFingerprint: "fp-dedup", Summary: "旧版本",
		}).Error; err != nil {
			t.Fatal(err)
		}
	}

	report := &retrospective.PostmortemReport{
		ID: "new-report-1", IncidentTitle: "KubePodNotReady on Pod/pod-1", Severity: "warning",
		RootCause:  retrospective.EditableField{Final: "镜像拉取失败"},
		Resolution: retrospective.EditableField{Final: "修正镜像 tag"},
	}
	svc.saveFaultReportVector(report, alert)

	var rows []diag_model.FaultReportVector
	if err := db.Where("alert_fingerprint = ?", "fp-dedup").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("重生成后同指纹应只剩 1 条，got %d", len(rows))
	}
	if rows[0].ReportID != "new-report-1" || !strings.Contains(rows[0].Summary, "修正镜像 tag") {
		t.Errorf("保留行应为最新内容: %+v", rows[0])
	}

	// 再生成一次：仍只有 1 条，report_id 更新
	report2 := &retrospective.PostmortemReport{
		ID: "new-report-2", IncidentTitle: report.IncidentTitle, Severity: "warning",
		RootCause:  retrospective.EditableField{Final: "镜像拉取失败"},
		Resolution: retrospective.EditableField{Final: "第二次修正"},
	}
	svc.saveFaultReportVector(report2, alert)
	var count int64
	db.Model(&diag_model.FaultReportVector{}).Where("alert_fingerprint = ?", "fp-dedup").Count(&count)
	if count != 1 {
		t.Fatalf("第二次重生成后应仍为 1 条，got %d", count)
	}
	var row diag_model.FaultReportVector
	db.Where("alert_fingerprint = ?", "fp-dedup").First(&row)
	if row.ReportID != "new-report-2" {
		t.Errorf("report_id 应更新为最新: %s", row.ReportID)
	}

	// 不同指纹不受影响
	other := makeRetroAlert("fp-other", "Pod", "pod-2", "default", "node-1", "KubePodNotReady", time.Now())
	svc.saveFaultReportVector(&retrospective.PostmortemReport{
		ID: "other-report", IncidentTitle: "t", Severity: "warning",
		RootCause: retrospective.EditableField{Final: "x"}, Resolution: retrospective.EditableField{Final: "y"},
	}, other)
	db.Model(&diag_model.FaultReportVector{}).Count(&count)
	if count != 2 {
		t.Fatalf("两个指纹应共 2 条，got %d", count)
	}
}

// Embedding 字段不得出现在 JSON 输出：检索侧不 SELECT 该列，恒 null 曾误导 agent
// 判定「向量化链路未生效」。
func TestFaultReportVectorJSONOmitsEmbedding(t *testing.T) {
	rec := diag_model.FaultReportVector{
		ReportID: "r1", AlertFingerprint: "fp1", Summary: "s",
		Embedding: []float32{0.1, 0.2},
	}
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "Embedding") || strings.Contains(string(data), "embedding") {
		t.Errorf("JSON 不应暴露 embedding 字段: %s", data)
	}
}

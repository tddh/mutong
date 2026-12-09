package retrospective

import (
	"context"
	"encoding/json"
	"testing"

	"gitee.com/tddh/mutong/models/retrospective"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newUpdateTestService(t *testing.T) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&retrospective.PostmortemModel{}, &retrospective.PostmortemRevision{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	report := retrospective.PostmortemReport{
		ID:        "r1",
		RootCause: retrospective.EditableField{AIGenerated: "AI 原始根因", Final: "AI 原始根因"},
	}
	payload, _ := json.Marshal(report)
	if err := db.Create(&retrospective.PostmortemModel{Fingerprint: "fp1", ReportJSON: string(payload)}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	return NewService(&mockRetroLogger{}, &mockRetroGraphDB{}, &mockRetroAlertProcessor{}, db, nil, nil)
}

// N6：修正只改 Final，保留 AIGenerated；UpdatedBy 落库；revision +1。
func TestUpdatePostmortemPreservesAIAndRecordsRevision(t *testing.T) {
	s := newUpdateTestService(t)
	ctx := context.Background()
	newCause := "routes 配置 3 节点但 sts 仅 1 副本，无 quorum"

	report, err := s.UpdatePostmortem(ctx, "fp1", UpdatePostmortemRequest{
		RootCause: &newCause,
		UpdatedBy: "u2",
		Reason:    "对话中读取 cm 确证",
	})
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if report.RootCause.Final != newCause {
		t.Errorf("Final = %q", report.RootCause.Final)
	}
	if report.RootCause.AIGenerated != "AI 原始根因" {
		t.Errorf("AIGenerated 被改动: %q", report.RootCause.AIGenerated)
	}

	model, err := s.GetPostmortemByFingerprint(ctx, "fp1")
	if err != nil {
		t.Fatal(err)
	}
	if model.UpdatedBy != "u2" {
		t.Errorf("UpdatedBy = %q", model.UpdatedBy)
	}

	revs, err := s.ListRevisions(ctx, "fp1")
	if err != nil {
		t.Fatal(err)
	}
	if len(revs) != 1 {
		t.Fatalf("revisions = %d, want 1", len(revs))
	}
	if revs[0].UpdatedBy != "u2" || revs[0].Reason != "对话中读取 cm 确证" {
		t.Errorf("revision 留痕不全: %+v", revs[0])
	}

	// 第二次修正 → history 再 +1
	another := "第二次修正"
	if _, err := s.UpdatePostmortem(ctx, "fp1", UpdatePostmortemRequest{RootCause: &another, UpdatedBy: "u3", Reason: "补充"}); err != nil {
		t.Fatal(err)
	}
	revs, _ = s.ListRevisions(ctx, "fp1")
	if len(revs) != 2 {
		t.Fatalf("revisions = %d, want 2", len(revs))
	}
}

// 无字段变更的请求不得产生空 revision。
func TestUpdatePostmortemNoChangeNoRevision(t *testing.T) {
	s := newUpdateTestService(t)
	ctx := context.Background()
	if _, err := s.UpdatePostmortem(ctx, "fp1", UpdatePostmortemRequest{UpdatedBy: "u1", Reason: "空修正"}); err != nil {
		t.Fatal(err)
	}
	revs, _ := s.ListRevisions(ctx, "fp1")
	if len(revs) != 0 {
		t.Fatalf("空修正不应留痕, revisions = %d", len(revs))
	}
}

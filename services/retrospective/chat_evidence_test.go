package retrospective

import (
	"context"
	"strings"
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosis_model "gitee.com/tddh/mutong/models/diagnosis"
	"gitee.com/tddh/mutong/models/retrospective"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newChatEvidenceService(t *testing.T) *Service {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&diagnosis_model.ChatSessionModel{}, &diagnosis_model.ChatMessageModel{}); err != nil {
		t.Fatal(err)
	}
	return NewService(&mockRetroLogger{}, &mockRetroGraphDB{}, &mockRetroAlertProcessor{}, db, nil, nil)
}

func natsAlert() *alert_models.ProcessedAlert {
	return &alert_models.ProcessedAlert{
		EnrichedAlert: alert_models.EnrichedAlert{
			Alert:        alert_models.Alert{Fingerprint: "fp-nats", StartsAt: time.Now().Add(-2 * time.Hour)},
			ResourceType: "Pod",
			ResourceName: "nats-0",
			Namespace:    "runai-backend",
		},
	}
}

// N7：资源入口会话（alert_fingerprint 为空）必须经资源匹配路径命中；
// 重复归档消息去重后摘录；对话确证覆盖贫瘠快照根因。
func TestChatEvidenceResourceMatchAndDedup(t *testing.T) {
	s := newChatEvidenceService(t)
	ctx := context.Background()

	// 资源入口创建的会话：无 fingerprint
	sess := diagnosis_model.ChatSessionModel{
		ID: "sess_e97866be", ResourceKind: "Pod", ResourceName: "nats-0", Namespace: "runai-backend",
		CreatedAt: time.Now().Add(-90 * time.Minute),
	}
	if err := s.db.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	confirmation := "确认根因：routes 配置了 3 节点但 sts 只有 1 副本，无法形成 quorum 多数派"
	msgs := []diagnosis_model.ChatMessageModel{
		{SessionID: sess.ID, MsgID: "m1", Role: "user", Content: "nats 一直重启", CreatedAt: time.Now().Add(-80 * time.Minute)},
		{SessionID: sess.ID, MsgID: "m2", Role: "assistant", Content: confirmation, CreatedAt: time.Now().Add(-70 * time.Minute)},
		{SessionID: sess.ID, MsgID: "m3", Role: "user", Content: "已人工扩容到 3 副本处置", CreatedAt: time.Now().Add(-60 * time.Minute)},
	}
	// 模拟存量重复归档：同一批消息再插两遍
	for range 2 {
		for _, m := range msgs {
			dup := m
			dup.ID = 0
			dup.MsgID = ""
			if err := s.db.Create(&dup).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.db.Create(&msgs).Error; err != nil {
		t.Fatal(err)
	}

	report := &retrospective.PostmortemReport{
		RootCause: retrospective.EditableField{AIGenerated: "Pod 处于 CrashLoopBackOff", Final: "Pod 处于 CrashLoopBackOff"},
	}
	s.enrichFromChatEvidence(ctx, report, natsAlert(), "fp-nats")

	if len(report.ChatConfirmations) != 3 {
		t.Fatalf("去重后应摘录 3 条确证, got %d: %v", len(report.ChatConfirmations), report.ChatConfirmations)
	}
	if !strings.Contains(report.RootCause.Final, "quorum") {
		t.Fatalf("对话确证应覆盖贫瘠快照根因: %s", report.RootCause.Final)
	}
	if report.RootCause.AIGenerated != "Pod 处于 CrashLoopBackOff" {
		t.Fatalf("AIGenerated 必须保留: %s", report.RootCause.AIGenerated)
	}
	found := false
	for _, src := range report.EvidenceSources {
		if src == "chat_session:sess_e97866be" {
			found = true
		}
	}
	if !found {
		t.Fatalf("evidence_sources 应含该 session: %v", report.EvidenceSources)
	}
}

// N7：fingerprint 匹配路径同样命中。
func TestChatEvidenceFingerprintMatch(t *testing.T) {
	s := newChatEvidenceService(t)
	ctx := context.Background()
	sess := diagnosis_model.ChatSessionModel{ID: "sess_fp", AlertFingerprint: "fp-nats", CreatedAt: time.Now()}
	if err := s.db.Create(&sess).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.db.Create(&diagnosis_model.ChatMessageModel{
		SessionID: sess.ID, Role: "assistant", Content: "根因确认为配置错误", CreatedAt: time.Now(),
	}).Error; err != nil {
		t.Fatal(err)
	}
	report := &retrospective.PostmortemReport{}
	s.enrichFromChatEvidence(ctx, report, natsAlert(), "fp-nats")
	if len(report.ChatConfirmations) != 1 {
		t.Fatalf("fingerprint 路径应命中: %v", report.ChatConfirmations)
	}
}

// N7：有成功执行记录时，LLM resolution 不得抹掉审计事实。
func TestResolutionKeepsExecutionFacts(t *testing.T) {
	report := &retrospective.PostmortemReport{
		ExecutionActions: []retrospective.ExecutionActionRecord{
			{Action: "scale_workload", Target: "runai-backend/nats", Success: true, ApprovedBy: "alice", Message: "scaled to 3"},
		},
	}
	if !hasSuccessfulExecution(report) {
		t.Fatal("应识别成功执行")
	}
	summary := executionSummaryText(report)
	if !strings.Contains(summary, "scale_workload") || !strings.Contains(summary, "成功") {
		t.Fatalf("执行摘要缺失: %s", summary)
	}
}

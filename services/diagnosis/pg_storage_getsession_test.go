package diagnosis

import (
	"context"
	"testing"
	"time"

	diagnosis_model "gitee.com/tddh/mutong/models/diagnosis"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// 读取侧 dedup 兜底：存量重复归档不得进 GetSession 返回（前端大会话卡顿根因之一）。
func TestGetSessionDedupsLegacyDuplicates(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&diagnosis_model.ChatSessionModel{}, &diagnosis_model.ChatMessageModel{}, &diagnosis_model.DiagnosisContextModel{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&diagnosis_model.ChatSessionModel{ID: "sess1", UserID: 1, Status: 1}).Error; err != nil {
		t.Fatal(err)
	}

	base := time.Now().Add(-time.Hour)
	// 3 条真实消息 + 模拟历史全量重插：同 (role,content) 无 id 的重复行 ×3 轮
	rows := []diagnosis_model.ChatMessageModel{
		{SessionID: "sess1", Role: "user", Content: "nats 一直重启", CreatedAt: base},
		{SessionID: "sess1", Role: "assistant", Content: "根因是 quorum 不足", CreatedAt: base.Add(time.Second)},
		{SessionID: "sess1", Role: "user", Content: "怎么修", CreatedAt: base.Add(2 * time.Second)},
	}
	for range 3 {
		for _, r := range rows {
			dup := r
			dup.ID = 0
			dup.CreatedAt = dup.CreatedAt.Add(time.Minute)
			if err := db.Create(&dup).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}

	store := NewPostgresStorage(db, &mockDiagLogger{})
	session, err := store.GetSession(context.Background(), "sess1")
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Messages) != 3 {
		t.Fatalf("去重后应 3 条, got %d", len(session.Messages))
	}
	if session.Messages[0].Content != "nats 一直重启" || session.Messages[2].Content != "怎么修" {
		t.Fatalf("顺序被破坏: %+v", session.Messages)
	}
}

// 带稳定 msg_id 的消息按 id 去重；同内容不同 id 保留（真实重复发言）。
func TestGetSessionDedupByID(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&diagnosis_model.ChatSessionModel{}, &diagnosis_model.ChatMessageModel{}, &diagnosis_model.DiagnosisContextModel{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&diagnosis_model.ChatSessionModel{ID: "sess2", UserID: 1, Status: 1}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	rows := []diagnosis_model.ChatMessageModel{
		{SessionID: "sess2", MsgID: "m1", Role: "user", Content: "同一句", CreatedAt: now},
		{SessionID: "sess2", MsgID: "m1", Role: "user", Content: "同一句", CreatedAt: now.Add(time.Second)},
		{SessionID: "sess2", MsgID: "m2", Role: "user", Content: "同一句", CreatedAt: now.Add(2 * time.Second)},
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	store := NewPostgresStorage(db, &mockDiagLogger{})
	session, err := store.GetSession(context.Background(), "sess2")
	if err != nil {
		t.Fatal(err)
	}
	if len(session.Messages) != 2 {
		t.Fatalf("同 id 去重、异 id 保留, got %d", len(session.Messages))
	}
}
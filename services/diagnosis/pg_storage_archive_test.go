package diagnosis

import (
	"context"
	"testing"
	"time"

	diagnosis_model "gitee.com/tddh/mutong/models/diagnosis"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newArchiveTestStore(t *testing.T) *PostgresStorage {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&diagnosis_model.ChatMessageModel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return NewPostgresStorage(db, &mockDiagLogger{})
}

func countArchived(t *testing.T, store *PostgresStorage, sessionID string) []diagnosis_model.ChatMessageModel {
	t.Helper()
	var rows []diagnosis_model.ChatMessageModel
	if err := store.db.Where("session_id = ?", sessionID).Order("id ASC").Find(&rows).Error; err != nil {
		t.Fatalf("query archived: %v", err)
	}
	return rows
}

// F4：前端每轮回传全量历史，归档必须按去重键只写增量（实测线上 515 行→去重 27 条）。
func TestArchiveMessagesDedup(t *testing.T) {
	store := newArchiveTestStore(t)
	ctx := context.Background()

	u1 := ChatMessage{Role: "user", Content: "nats 一直重启"}
	if err := store.ArchiveMessages(ctx, "sess1", []ChatMessage{u1}); err != nil {
		t.Fatal(err)
	}
	if got := len(countArchived(t, store, "sess1")); got != 1 {
		t.Fatalf("round1 rows = %d, want 1", got)
	}

	// 第二轮：前端回传 u1 + 带稳定 id 的 assistant 回答 + 新提问
	a1 := ChatMessage{ID: "msg_a1", Role: "assistant", Content: "根因是 PVC 只读", Timestamp: time.Now()}
	u2 := ChatMessage{Role: "user", Content: "怎么修"}
	history := []ChatMessage{u1, a1, u2}
	if err := store.ArchiveMessages(ctx, "sess1", history); err != nil {
		t.Fatal(err)
	}
	if got := len(countArchived(t, store, "sess1")); got != 3 {
		t.Fatalf("round2 rows = %d, want 3 (only new messages)", got)
	}

	// 第三轮：同一份历史重复回传，不得新增
	if err := store.ArchiveMessages(ctx, "sess1", history); err != nil {
		t.Fatal(err)
	}
	if got := len(countArchived(t, store, "sess1")); got != 3 {
		t.Fatalf("round3 rows = %d, want 3 (no duplicates)", got)
	}

	// 同内容不同角色必须区分
	dup := ChatMessage{Role: "assistant", Content: u1.Content}
	if err := store.ArchiveMessages(ctx, "sess1", []ChatMessage{dup}); err != nil {
		t.Fatal(err)
	}
	if got := len(countArchived(t, store, "sess1")); got != 4 {
		t.Fatalf("role-differentiated row = %d, want 4", got)
	}
}

// F5：无 timestamp 的历史也必须落真实递增时间，不再被 autoCreateTime 填成同一时刻。
func TestArchiveMessagesTimestamps(t *testing.T) {
	store := newArchiveTestStore(t)
	ctx := context.Background()

	history := []ChatMessage{
		{Role: "user", Content: "问题一"},
		{Role: "assistant", Content: "回答一"},
		{Role: "user", Content: "问题二"},
	}
	if err := store.ArchiveMessages(ctx, "sess2", history); err != nil {
		t.Fatal(err)
	}

	rows := countArchived(t, store, "sess2")
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
	for i, r := range rows {
		if r.CreatedAt.IsZero() {
			t.Fatalf("row %d createdAt is zero", i)
		}
		if i > 0 && !r.CreatedAt.After(rows[i-1].CreatedAt) {
			t.Fatalf("createdAt not strictly increasing: row %d=%v prev=%v", i, r.CreatedAt, rows[i-1].CreatedAt)
		}
	}

	// 显式时间原样落库
	explicit := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	if err := store.ArchiveMessages(ctx, "sess2", []ChatMessage{
		{ID: "msg_x", Role: "assistant", Content: "带时间", Timestamp: explicit},
	}); err != nil {
		t.Fatal(err)
	}
	var row diagnosis_model.ChatMessageModel
	if err := store.db.Where("session_id = ? AND msg_id = ?", "sess2", "msg_x").First(&row).Error; err != nil {
		t.Fatal(err)
	}
	if !row.CreatedAt.Equal(explicit) {
		t.Fatalf("explicit timestamp not preserved: got %v want %v", row.CreatedAt, explicit)
	}
}

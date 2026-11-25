package auth

import (
	"context"
	"testing"

	"gitee.com/tddh/mutong/models/oauth2"
	"github.com/ory/fosite"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newStorageTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&oauth2.AuthorizationCode{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func newStorageTestRequest(id string) fosite.Requester {
	req := fosite.NewRequest()
	req.SetID(id)
	req.SetSession(&fosite.DefaultSession{Subject: "alice"})
	req.Client = &fosite.DefaultClient{ID: "test-cli"}
	req.RequestedScope = fosite.Arguments{"read"}
	req.GrantedScope = fosite.Arguments{"read"}
	return req
}

func countCode(t *testing.T, db *gorm.DB, sig string) int64 {
	t.Helper()
	var n int64
	if err := db.Model(&oauth2.AuthorizationCode{}).Where("code = ?", sig).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// 轮换按授权请求 ID 撤销整个家族（refresh + access，与 fosite 参考实现一致），
// 不影响其他请求家族。
func TestRotateRefreshTokenRevokesFamily(t *testing.T) {
	db := newStorageTestDB(t)
	s := &GormStore{db: db}
	ctx := context.Background()

	req := newStorageTestRequest("req-1")
	if err := s.CreateAccessTokenSession(ctx, "access-sig-1", req); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRefreshTokenSession(ctx, "refresh-sig-1", "access-sig-1", req); err != nil {
		t.Fatal(err)
	}
	other := newStorageTestRequest("req-2")
	if err := s.CreateRefreshTokenSession(ctx, "refresh-sig-other", "access-sig-x", other); err != nil {
		t.Fatal(err)
	}

	if err := s.RotateRefreshToken(ctx, "req-1", "refresh-sig-1"); err != nil {
		t.Fatal(err)
	}

	if n := countCode(t, db, "refresh-sig-1"); n != 0 {
		t.Fatalf("old refresh token must be revoked, %d rows remain", n)
	}
	if n := countCode(t, db, "access-sig-1"); n != 0 {
		t.Fatalf("old access token of same family must be revoked, %d rows remain", n)
	}
	if n := countCode(t, db, "refresh-sig-other"); n != 1 {
		t.Fatalf("other request family must survive rotation, got %d rows", n)
	}
	if _, err := s.GetRefreshTokenSession(ctx, "refresh-sig-1", new(fosite.DefaultSession)); err == nil {
		t.Fatal("revoked refresh token must not resolve")
	}
}

// /oauth2/revoke 走 RevokeRefreshToken/RevokeAccessToken(requestID)：按类型各自生效。
func TestRevokeByRequestID(t *testing.T) {
	db := newStorageTestDB(t)
	s := &GormStore{db: db}
	ctx := context.Background()

	req := newStorageTestRequest("req-1")
	if err := s.CreateAccessTokenSession(ctx, "access-sig-1", req); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateRefreshTokenSession(ctx, "refresh-sig-1", "access-sig-1", req); err != nil {
		t.Fatal(err)
	}

	if err := s.RevokeRefreshToken(ctx, "req-1"); err != nil {
		t.Fatal(err)
	}
	if n := countCode(t, db, "refresh-sig-1"); n != 0 {
		t.Fatalf("refresh token must be revoked by request ID, %d rows remain", n)
	}
	if n := countCode(t, db, "access-sig-1"); n != 1 {
		t.Fatalf("refresh revocation must not delete access token, got %d rows", n)
	}

	if err := s.RevokeAccessToken(ctx, "req-1"); err != nil {
		t.Fatal(err)
	}
	if n := countCode(t, db, "access-sig-1"); n != 0 {
		t.Fatalf("access token must be revoked by request ID, %d rows remain", n)
	}
}

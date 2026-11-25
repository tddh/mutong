package oauth2

import "time"

type AuthorizationCode struct {
	ID                  uint   `gorm:"primaryKey"`
	Code                string `gorm:"uniqueIndex;size:255;not null"`
	CodeChallenge       string `gorm:"size:128"`
	CodeChallengeMethod string `gorm:"size:10;default:S256"`
	ClientID            string `gorm:"index;size:255"`
	UserID              uint   `gorm:"index"`
	Scope               string `gorm:"size:1024"`
	RedirectURI         string `gorm:"size:2048"`
	Request             string `gorm:"type:text"`
	Session             string `gorm:"type:text"`
	// RequestID 是 fosite 授权请求 ID：同一授权衍生的 code/access/refresh 共享，
	// 轮换与撤销按它定位 token 家族（code 列存的是签名，不能混用）。
	RequestID string `gorm:"index;size:64"`
	// TokenKind 区分会话类型（authorize_code/access_token/refresh_token），
	// 撤销按类型精确过滤（轮换则撤销整个家族，与 fosite 参考实现一致）。
	TokenKind string    `gorm:"size:32"`
	ExpiresAt time.Time `gorm:"index;not null"`
	CreatedAt time.Time
}

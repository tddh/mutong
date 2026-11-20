package alert

import "time"

// InhibitionRecord 声明式抑制决策审计（手册 §5.4：每次规则抑制落库留痕）
type InhibitionRecord struct {
	ID           uint      `gorm:"primaryKey" json:"id"`
	Fingerprint  string    `gorm:"index;size:64;not null" json:"fingerprint"`
	SuppressedBy string    `gorm:"size:64" json:"suppressedBy"`
	RuleName     string    `gorm:"size:128;index" json:"ruleName"`
	Reason       string    `gorm:"size:512" json:"reason"`
	SuppressedAt time.Time `gorm:"index" json:"suppressedAt"`
}

// TableName 指定审计表名
func (InhibitionRecord) TableName() string {
	return "inhibition_records"
}

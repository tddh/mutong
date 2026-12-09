package audit

import "time"

// OperationAuditLog is a dedicated audit record for execution operations.
// It is a lightweight, operation-focused audit log stored in MySQL.
type OperationAuditLog struct {
	ID           uint   `gorm:"primaryKey"`
	Operator     string `gorm:"index"`
	Action       string
	ResourceType string
	ResourceName string
	Namespace    string
	Result       string
	Reason       string
	Timestamp    time.Time `gorm:"index"`
	Details      string
}

// SecretAccessAudit 记录 Secret 明文 reveal 请求（含被拒绝的），只存元数据不存明文值。
type SecretAccessAudit struct {
	ID        uint      `gorm:"primaryKey"`
	UserUUID  string    `gorm:"index"`
	Kind      string
	Namespace string
	Name      string
	Cluster   string
	ClientIP  string
	Allowed   bool      `gorm:"index"`
	Reason    string
	Timestamp time.Time `gorm:"index"`
}

func (SecretAccessAudit) TableName() string { return "secret_access_audit" }

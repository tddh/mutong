package diagnosis

import "time"

// FaultReportVector 故障复盘报告的向量化存储（基于 pgvector）
// 同时作为图增强混合检索的数据源——向量语义搜索 + 结构化字段过滤
type FaultReportVector struct {
	ID               uint      `gorm:"primaryKey;autoIncrement"`
	ReportID         string    `gorm:"uniqueIndex;size:64;not null"`
	// 同一告警指纹只保留最新一条：写入侧事务内先删同指纹旧行再插入（不加唯一索引——
	// 存量库已有重复指纹，AutoMigrate 建唯一索引会失败并中断后续迁移）
	AlertFingerprint string    `gorm:"index;size:64"`
	Summary          string    `gorm:"type:text;not null"`
	// json:"-"：检索侧刻意不 SELECT 该列（pgvector 字符串无法 Scan），序列化恒为 null，
	// 曾误导下游 agent 判定「向量化链路未生效」；API/MCP 输出一律不暴露此字段
	Embedding        []float32 `gorm:"type:vector(1024)" json:"-"`

	ResourceKind string `gorm:"type:varchar(64);index" json:"resource_kind"`
	ResourceName string `gorm:"type:varchar(256);index" json:"resource_name"`
	Namespace    string `gorm:"type:varchar(256)" json:"namespace"`
	FaultType    string `gorm:"type:varchar(64);index" json:"fault_type"`

	CreatedAt time.Time `gorm:"autoCreateTime"`
}

func (FaultReportVector) TableName() string {
	return "fault_report_vectors"
}

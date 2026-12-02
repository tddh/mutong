package diagnosis

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"gitee.com/tddh/mutong/interfaces"
	"gitee.com/tddh/mutong/models/diagnosis"
)

type VectorRetriever struct {
	db *gorm.DB
}

func NewVectorRetriever(db *gorm.DB) *VectorRetriever {
	return &VectorRetriever{db: db}
}

func formatVector(v []float32) string {
	parts := make([]string, len(v))
	for i, f := range v {
		parts[i] = fmt.Sprintf("%f", f)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// parseVector 解析 pgvector 的字符串形态 "[0.1,0.2,...]"。
func parseVector(s string) ([]float32, error) {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, fmt.Errorf("invalid vector literal")
	}
	parts := strings.Split(s[1:len(s)-1], ",")
	out := make([]float32, 0, len(parts))
	for _, p := range parts {
		f, err := strconv.ParseFloat(strings.TrimSpace(p), 32)
		if err != nil {
			return nil, err
		}
		out = append(out, float32(f))
	}
	return out, nil
}


func (r *VectorRetriever) SearchSimilarCases(ctx context.Context, embedding []float32, limit int, threshold float64) ([]diagnosis.FaultReportVector, error) {
	if limit <= 0 {
		limit = 5
	}
	if threshold <= 0 {
		threshold = 0.8
	}

	var results []diagnosis.FaultReportVector
	vecStr := formatVector(embedding)
	// 不 SELECT embedding：pgvector 以字符串返回，GORM 无法 Scan 进 []float32
	// （历史上检索链即使 SQL 命中也在 Scan 层全灭）；检索结果只需元数据。
	err := r.db.WithContext(ctx).
		Raw(
			"SELECT id, report_id, alert_fingerprint, summary, resource_kind, resource_name, namespace, fault_type, created_at FROM fault_report_vectors WHERE embedding <=> ?::vector < ? ORDER BY embedding <=> ?::vector ASC LIMIT ?",
			vecStr, threshold, vecStr, limit,
		).
		Scan(&results).Error
	if err != nil {
		return nil, fmt.Errorf("vector search failed: %w", err)
	}
	return results, nil
}

func (r *VectorRetriever) SearchSimilarByFingerprint(ctx context.Context, fingerprint string, limit int) ([]diagnosis.FaultReportVector, error) {
	if limit <= 0 {
		limit = 5
	}

	// 源向量以字符串取出再解析：直接 First 进结构体会触发同样的 Scan 失败
	var row struct {
		Embedding string
	}
	err := r.db.WithContext(ctx).
		Model(&diagnosis.FaultReportVector{}).
		Select("embedding").
		Where("alert_fingerprint = ? AND embedding IS NOT NULL", fingerprint).
		Order("created_at DESC").
		Limit(1).
		Scan(&row).Error
	if err != nil {
		return nil, fmt.Errorf("find source vector by fingerprint: %w", err)
	}
	if row.Embedding == "" {
		return nil, nil
	}
	sourceEmb, perr := parseVector(row.Embedding)
	if perr != nil || len(sourceEmb) == 0 {
		return nil, nil
	}

	return r.SearchSimilarCases(ctx, sourceEmb, limit, 0.7)
}

// BackfillEmbeddings 为缺失 embedding 的存量复盘记录补向量（启动后异步执行）。
// 逐条生成并更新，单条失败跳过不阻断；返回成功补齐条数。
func (r *VectorRetriever) BackfillEmbeddings(ctx context.Context, embedder interface {
	GenerateEmbedding(ctx context.Context, text string) ([]float32, error)
}, logger interfaces.Logger) int {
	var records []diagnosis.FaultReportVector
	if err := r.db.WithContext(ctx).Where("embedding IS NULL").Find(&records).Error; err != nil {
		logger.Warn("BackfillEmbeddings: query failed", zap.Error(err))
		return 0
	}
	filled := 0
	for _, rec := range records {
		if ctx.Err() != nil {
			break
		}
		emb, err := embedder.GenerateEmbedding(ctx, rec.Summary)
		if err != nil || len(emb) == 0 {
			logger.Warn("BackfillEmbeddings: embedding failed",
				zap.String("fingerprint", rec.AlertFingerprint), zap.Error(err))
			continue
		}
		// GORM 把 []float32 绑定为 record，pgvector 拒绝；显式 ::vector 转换
		if err := r.db.WithContext(ctx).
			Exec("UPDATE fault_report_vectors SET embedding = ?::vector WHERE id = ?", formatVector(emb), rec.ID).Error; err != nil {
			logger.Warn("BackfillEmbeddings: update failed", zap.Uint("id", rec.ID), zap.Error(err))
			continue
		}
		filled++
	}
	logger.Info("BackfillEmbeddings completed", zap.Int("filled", filled), zap.Int("total_missing", len(records)))
	return filled
}

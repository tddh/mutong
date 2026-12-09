package diagnosis

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gitee.com/tddh/mutong/interfaces"
	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosis_model "gitee.com/tddh/mutong/models/diagnosis"
)

type PostgresStorage struct {
	db     *gorm.DB
	logger interfaces.Logger
}

func NewPostgresStorage(db *gorm.DB, logger interfaces.Logger) *PostgresStorage {
	return &PostgresStorage{
		db:     db,
		logger: logger,
	}
}

func (p *PostgresStorage) ArchiveSession(ctx context.Context, session *ChatSession, userID uint, title string) error {
	sessionModel := &diagnosis_model.ChatSessionModel{
		ID:           session.ID,
		UserID:       userID,
		Title:        title,
		Status:       1,
		CreatedAt:    session.CreatedAt,
		LastActiveAt: session.LastActive,
	}

	if session.Context != nil {
		if session.Context.Alert != nil {
			sessionModel.AlertFingerprint = session.Context.Alert.Fingerprint
		}
		sessionModel.ResourceKind = session.Context.ResourceKind
		sessionModel.ResourceName = session.Context.ResourceName
		sessionModel.Namespace = session.Context.Namespace
	}

	if err := p.db.WithContext(ctx).Create(sessionModel).Error; err != nil {
		p.logger.Error("PG ArchiveSession failed", zap.Error(err), zap.Uint("user_id", userID))
		return fmt.Errorf("pg archive session: %w", err)
	}

	if session.Context != nil {
		contextModel := &diagnosis_model.DiagnosisContextModel{
			SessionID: session.ID,
			CreatedAt: session.CreatedAt,
		}

		if session.Context.Alert != nil {
			alertInfoJSON, _ := json.Marshal(session.Context.Alert)
			s := string(alertInfoJSON)
			contextModel.AlertInfo = &s
		}

		if session.Context.Topology != nil {
			topologyRefJSON, _ := json.Marshal(map[string]interface{}{
				"resource_kind": session.Context.ResourceKind,
				"resource_name": session.Context.ResourceName,
				"namespace":     session.Context.Namespace,
			})
			s := string(topologyRefJSON)
			contextModel.TopologyRef = &s
		}

		if len(session.Context.Metrics) > 0 {
			metricsJSON, _ := json.Marshal(session.Context.Metrics)
			s := string(metricsJSON)
			contextModel.MetricsQueries = &s
		}

		if len(session.Context.Logs) > 0 {
			logsJSON, _ := json.Marshal(session.Context.Logs)
			s := string(logsJSON)
			contextModel.LogsQueries = &s
		}

		if err := p.db.WithContext(ctx).Create(contextModel).Error; err != nil {
			p.logger.Warn("PG archive context failed", zap.Error(err))
		}
	}

	p.logger.Info("Session archived to PG", zap.String("session_id", session.ID), zap.Uint("user_id", userID))
	return nil
}

// archiveDedupKey 归档去重键：优先稳定 msg_id；前端历史无 id 时退化为 (role, content) 哈希。
// 与存量重复数据的读取侧 dedup 口径一致（实测 sess_e97866be 按此口径 515→27）。
func archiveDedupKey(msg ChatMessage) string {
	if msg.ID != "" {
		return "id:" + msg.ID
	}
	sum := md5.Sum([]byte(msg.Role + "\x00" + msg.Content))
	return "rc:" + hex.EncodeToString(sum[:])
}

func (p *PostgresStorage) ArchiveMessages(ctx context.Context, sessionID string, messages []ChatMessage) error {
	if len(messages) == 0 {
		return nil
	}

	// F4：前端每轮回传全量历史，纯 Create 会按轮数平方级重复插入。
	// 先取已归档去重键集合，只写本轮新增；批内同样去重。
	var existing []diagnosis_model.ChatMessageModel
	if err := p.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		Find(&existing).Error; err != nil {
		p.logger.Error("ArchiveMessages load existing failed", zap.Error(err))
		return fmt.Errorf("archive messages load existing: %w", err)
	}
	seen := make(map[string]bool, len(existing)+len(messages))
	for _, m := range existing {
		seen[archiveDedupKey(ChatMessage{ID: m.MsgID, Role: m.Role, Content: m.Content})] = true
	}

	now := time.Now()
	var messageModels []diagnosis_model.ChatMessageModel
	for i, msg := range messages {
		key := archiveDedupKey(msg)
		if seen[key] {
			continue
		}
		seen[key] = true
		// F5：显式赋真实时间，不再依赖 autoCreateTime 把零值批量填成同一时刻。
		// 无原始时间（前端历史不带 timestamp）按消息序推算，保证严格递增可排序。
		ts := msg.Timestamp
		if ts.IsZero() {
			ts = now.Add(time.Duration(i) * time.Millisecond)
		}
		messageModels = append(messageModels, diagnosis_model.ChatMessageModel{
			SessionID: sessionID,
			MsgID:     msg.ID,
			Role:      msg.Role,
			Content:   msg.Content,
			CreatedAt: ts,
		})
	}
	if len(messageModels) == 0 {
		return nil
	}

	if err := p.db.WithContext(ctx).Create(&messageModels).Error; err != nil {
		p.logger.Error("ArchiveMessages failed", zap.Error(err))
		return fmt.Errorf("archive messages: %w", err)
	}

	p.logger.Info("Messages archived", zap.String("session_id", sessionID), zap.Int("count", len(messageModels)))
	return nil
}

func (p *PostgresStorage) GetSessionByAlert(ctx context.Context, fingerprint string) (*ChatSession, error) {
	var sessionModel diagnosis_model.ChatSessionModel
	if err := p.db.WithContext(ctx).
		Where("alert_fingerprint = ? AND status = ?", fingerprint, 1).
		Order("created_at DESC").
		First(&sessionModel).Error; err != nil {
		return nil, fmt.Errorf("pg get session by alert: %w", err)
	}

	session := &ChatSession{
		ID:         sessionModel.ID,
		CreatedAt:  sessionModel.CreatedAt,
		LastActive: sessionModel.LastActiveAt,
		SSEChan:    make(chan *SSEEvent, 100),
		Context: &DiagnosisContext{
			ResourceKind: sessionModel.ResourceKind,
			ResourceName: sessionModel.ResourceName,
			Namespace:    sessionModel.Namespace,
		},
	}

	var contextModel diagnosis_model.DiagnosisContextModel
	if err := p.db.WithContext(ctx).Where("session_id = ?", sessionModel.ID).First(&contextModel).Error; err == nil {
		if contextModel.AlertInfo != nil && *contextModel.AlertInfo != "" {
			var alertInfo alert_models.ProcessedAlert
			if err := json.Unmarshal([]byte(*contextModel.AlertInfo), &alertInfo); err == nil {
				session.Context.Alert = &alertInfo
			}
		}
	}

	var messageModels []diagnosis_model.ChatMessageModel
	if err := p.db.WithContext(ctx).
		Where("session_id = ?", sessionModel.ID).
		Order("created_at ASC").
		Find(&messageModels).Error; err == nil {
		for _, msgModel := range messageModels {
			session.Messages = append(session.Messages, ChatMessage{
				ID:        msgModel.MsgID,
				Role:      msgModel.Role,
				Content:   msgModel.Content,
				Timestamp: msgModel.CreatedAt,
			})
		}
	}

	return session, nil
}

func (p *PostgresStorage) UpdateSessionStatus(ctx context.Context, sessionID string, status int8) error {
	updates := map[string]interface{}{
		"status": status,
	}
	if status == 2 {
		now := time.Now()
		updates["closed_at"] = &now
	}

	if err := p.db.WithContext(ctx).
		Model(&diagnosis_model.ChatSessionModel{}).
		Where("id = ?", sessionID).
		Updates(updates).Error; err != nil {
		return fmt.Errorf("pg update session status: %w", err)
	}

	return nil
}

func (p *PostgresStorage) ListSessions(ctx context.Context, userID uint, limit, offset int) ([]diagnosis_model.ChatSessionModel, int64, error) {
	var sessions []diagnosis_model.ChatSessionModel
	var total int64

	query := p.db.WithContext(ctx).
		Model(&diagnosis_model.ChatSessionModel{}).
		Where("user_id = ? AND status IN (1, 2)", userID)

	if err := query.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("count sessions: %w", err)
	}

	if err := query.
		Order("last_active_at DESC").
		Limit(limit).
		Offset(offset).
		Find(&sessions).Error; err != nil {
		return nil, 0, fmt.Errorf("list sessions: %w", err)
	}

	return sessions, total, nil
}

func (p *PostgresStorage) GetSession(ctx context.Context, sessionID string) (*ChatSession, error) {
	var sessionModel diagnosis_model.ChatSessionModel
	if err := p.db.WithContext(ctx).Where("id = ?", sessionID).First(&sessionModel).Error; err != nil {
		return nil, fmt.Errorf("get session: %w", err)
	}

	session := &ChatSession{
		ID:         sessionModel.ID,
		UserID:     sessionModel.UserID,
		CreatedAt:  sessionModel.CreatedAt,
		LastActive: sessionModel.LastActiveAt,
		SSEChan:    make(chan *SSEEvent, 100),
		Context: &DiagnosisContext{
			ResourceKind: sessionModel.ResourceKind,
			ResourceName: sessionModel.ResourceName,
			Namespace:    sessionModel.Namespace,
		},
	}

	var contextModel diagnosis_model.DiagnosisContextModel
	if err := p.db.WithContext(ctx).
		Where("session_id = ?", sessionID).
		First(&contextModel).Error; err == nil {
		if contextModel.AlertInfo != nil {
			var alert alert_models.ProcessedAlert
			if err := json.Unmarshal([]byte(*contextModel.AlertInfo), &alert); err == nil {
				session.Context.Alert = &alert
			}
		}
	}

	var messageModels []diagnosis_model.ChatMessageModel
	if err := p.db.WithContext(ctx).
		Where("session_id = ?", sessionModel.ID).
		Order("created_at ASC").
		Find(&messageModels).Error; err == nil {
		// 读取侧 dedup 兜底：存量重复归档（F4 修复前的全量重插）不再进前端，
		// 口径与 archiveDedupKey 一致（msg_id 优先，无 id 按 role+content）。
		seen := make(map[string]bool, len(messageModels))
		for _, msgModel := range messageModels {
			msg := ChatMessage{
				ID:        msgModel.MsgID,
				Role:      msgModel.Role,
				Content:   msgModel.Content,
				Timestamp: msgModel.CreatedAt,
			}
			key := archiveDedupKey(msg)
			if seen[key] {
				continue
			}
			seen[key] = true
			session.Messages = append(session.Messages, msg)
		}
	}

	return session, nil
}

func (p *PostgresStorage) UpdateTitle(ctx context.Context, sessionID string, title string) error {
	return p.db.WithContext(ctx).
		Model(&diagnosis_model.ChatSessionModel{}).
		Where("id = ?", sessionID).
		Update("title", title).Error
}

func (p *PostgresStorage) CleanupExpired(ctx context.Context, ttl time.Duration) error {
	expiredAt := time.Now().Add(-ttl)

	var expiredSessions []diagnosis_model.ChatSessionModel
	if err := p.db.WithContext(ctx).
		Where("last_active_at < ? AND status = ?", expiredAt, 1).
		Find(&expiredSessions).Error; err != nil {
		return fmt.Errorf("pg find expired sessions: %w", err)
	}

	if len(expiredSessions) == 0 {
		return nil
	}

	sessionIDs := make([]string, 0, len(expiredSessions))
	for _, s := range expiredSessions {
		sessionIDs = append(sessionIDs, s.ID)
	}

	p.db.WithContext(ctx).Model(&diagnosis_model.ChatSessionModel{}).Where("id IN ?", sessionIDs).Update("status", 3)
	p.db.WithContext(ctx).Where("session_id IN ?", sessionIDs).Delete(&diagnosis_model.ChatMessageModel{})
	p.db.WithContext(ctx).Where("session_id IN ?", sessionIDs).Delete(&diagnosis_model.DiagnosisContextModel{})

	p.logger.Info("Cleaned up expired sessions from PG", zap.Int("count", len(expiredSessions)))
	return nil
}

func (p *PostgresStorage) SaveDiagnosisResult(ctx context.Context, fingerprint string, result *diagnosis_model.DiagnosisResult, source string) error {
	jsonData, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("marshal diagnosis result: %w", err)
	}

	confidence := 0.0
	if len(result.RootCauses) > 0 {
		confidence = result.RootCauses[0].Confidence
	}
	if source == "" {
		source = "llm"
		if confidence < 0.8 && len(result.RootCauses) > 0 {
			source = "rule"
		}
	}

	model := diagnosis_model.DiagnosisResultModel{
		Fingerprint: fingerprint,
		ResultJSON:  string(jsonData),
		Source:      source,
		Confidence:  confidence,
	}

	if err := p.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "fingerprint"}},
		DoUpdates: clause.AssignmentColumns([]string{"result_json", "source", "confidence", "updated_at"}),
	}).Create(&model).Error; err != nil {
		p.logger.Error("Save diagnosis result failed", zap.Error(err))
		return fmt.Errorf("save diagnosis result: %w", err)
	}

	p.logger.Info("Diagnosis result saved to PG", zap.String("fingerprint", fingerprint))
	return nil
}

func (p *PostgresStorage) GetDiagnosisResult(ctx context.Context, fingerprint string) (*diagnosis_model.DiagnosisResult, error) {
	var model diagnosis_model.DiagnosisResultModel
	if err := p.db.WithContext(ctx).
		Where("fingerprint = ?", fingerprint).
		First(&model).Error; err != nil {
		return nil, fmt.Errorf("get diagnosis result: %w", err)
	}

	var result diagnosis_model.DiagnosisResult
	if err := json.Unmarshal([]byte(model.ResultJSON), &result); err != nil {
		return nil, fmt.Errorf("unmarshal diagnosis result: %w", err)
	}

	return &result, nil
}

func (p *PostgresStorage) CleanupOldResults(ctx context.Context, retentionDays int) error {
	cutoff := time.Now().AddDate(0, 0, -retentionDays)
	result := p.db.WithContext(ctx).
		Where("created_at < ?", cutoff).
		Delete(&diagnosis_model.DiagnosisResultModel{})

	if result.Error != nil {
		return fmt.Errorf("cleanup old diagnosis results: %w", result.Error)
	}

	if result.RowsAffected > 0 {
		p.logger.Info("Cleaned up expired diagnosis results",
			zap.Int64("count", result.RowsAffected),
			zap.Int("retention_days", retentionDays))
	}
	return nil
}

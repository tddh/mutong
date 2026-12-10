package alert

import (
	"context"
	"fmt"
	"sync"
	"time"

	"go.uber.org/zap"

	"gitee.com/tddh/mutong/interfaces"
	alert_interfaces "gitee.com/tddh/mutong/interfaces/alert"
	alert_models "gitee.com/tddh/mutong/models/alert"
)

type AlertSuppressor struct {
	logger           interfaces.Logger
	graphDB          interfaces.GraphDB
	activeAlerts     map[string]*alert_models.EnrichedAlert
	activeMu         sync.RWMutex
	bizAppAlertIndex map[string]map[string]struct{}
	indexMu          sync.RWMutex
	config           SuppressionConfig
	inhibitionRules  []InhibitionRule
	lastCleanup      time.Time // 由 activeMu 保护
}

// SuppressorStatus 表示抑制器状态
type SuppressorStatus struct {
	RuleEngineEnabled     bool     `json:"ruleEngineEnabled"`
	RuleChainID           string   `json:"ruleChainId,omitempty"`
	TimeWindowSeconds     int      `json:"timeWindowSeconds"`
	MaxDepth              int      `json:"maxDepth"`
	ActiveAlertsCount     int      `json:"activeAlertsCount"`
	SeverityExceptions    []string `json:"severityExceptions"`
	CriticalityExceptions []string `json:"criticalityExceptions"`
}

// GetStatus 返回当前抑制器状态信息
func (s *AlertSuppressor) GetStatus() SuppressorStatus {
	s.activeMu.RLock()
	count := len(s.activeAlerts)
	s.activeMu.RUnlock()

	status := SuppressorStatus{
		TimeWindowSeconds:     s.config.TimeWindowSeconds,
		MaxDepth:              s.config.MaxDepth,
		ActiveAlertsCount:     count,
		SeverityExceptions:    s.config.SeverityExceptions,
		CriticalityExceptions: s.config.CriticalityExceptions,
	}

	return status
}

// SuppressionConfig 抑制配置
type SuppressionConfig struct {
	TimeWindowSeconds     int      // 时间窗口 (秒)
	MaxDepth              int      // 最大抑制深度
	SeverityExceptions    []string // 不抑制的严重级别
	CriticalityExceptions []string // 不抑制的业务关键级别 (critical/P0)
	MaxAlertAgeMinutes    int      // 活跃告警最大保留时间 (分钟)，0=不限制
	CleanupIntervalSec    int      // 过期告警清理间隔 (秒)，0=默认60
}

// NewAlertSuppressor 创建告警抑制器实例
func NewAlertSuppressor(
	logger interfaces.Logger,
	graphDB interfaces.GraphDB,
	inhibitionRules []InhibitionRule,
	config SuppressionConfig,
) (alert_interfaces.AlertSuppressor, error) {
	suppressor := &AlertSuppressor{
		logger:           logger,
		graphDB:          graphDB,
		activeAlerts:     make(map[string]*alert_models.EnrichedAlert),
		bizAppAlertIndex: make(map[string]map[string]struct{}),
		config:           config,
		inhibitionRules:  inhibitionRules,
	}

	// Apply defaults for zero values
	// 窗口/老化按 LastReceivedAt（最近收到 firing 信号）判定，默认值须覆盖 Alertmanager
	// 重发间隔（repeat_interval 默认 4h），否则长燃根因会在两次重发之间被误判失活、停止抑制。
	if suppressor.config.TimeWindowSeconds <= 0 {
		suppressor.config.TimeWindowSeconds = 14400
	}
	if suppressor.config.MaxAlertAgeMinutes <= 0 {
		suppressor.config.MaxAlertAgeMinutes = 360
	}
	if suppressor.config.CleanupIntervalSec <= 0 {
		suppressor.config.CleanupIntervalSec = 60
	}
	if suppressor.config.SeverityExceptions == nil {
		suppressor.config.SeverityExceptions = []string{}
	}
	if suppressor.config.CriticalityExceptions == nil {
		suppressor.config.CriticalityExceptions = []string{}
	}

	return suppressor, nil
}

// WithConfig 设置抑制配置
func (s *AlertSuppressor) WithConfig(config SuppressionConfig) *AlertSuppressor {
	if config.TimeWindowSeconds > 0 {
		s.config.TimeWindowSeconds = config.TimeWindowSeconds
	}
	s.config.MaxDepth = config.MaxDepth
	s.config.SeverityExceptions = config.SeverityExceptions
	return s
}

// CheckSuppression 检查告警是否应该被抑制
func (s *AlertSuppressor) CheckSuppression(ctx context.Context, a *alert_models.EnrichedAlert) (*alert_models.SuppressionResult, error) {
	s.evictStaleAlerts()

	result := &alert_models.SuppressionResult{
		IsSuppressed: false,
		SuppressedAt: time.Now(),
	}

	s.updateActiveAlerts(a)

	for _, exc := range s.config.SeverityExceptions {
		if a.EnrichTags["severity"] == exc {
			return result, nil
		}
	}

	// 业务关键级别告警跳过拓扑抑制
	if s.isCriticalityException(a) {
		return result, nil
	}

	if suppressed, reason := s.checkTopologySuppression(a); suppressed {
		result.IsSuppressed = true
		result.SuppressionReason = reason
		return result, nil
	}

	if match := s.checkInhibitionRules(a); match != nil {
		result.IsSuppressed = true
		result.SuppressionReason = inhibitionReason(match)
		result.SuppressedBy = []string{match.SourceFingerprint}
		s.logger.Debug("alert suppressed by inhibition rule",
			zap.String("fingerprint", a.Fingerprint),
			zap.String("rule", match.RuleName),
			zap.String("source", match.SourceFingerprint))
		return result, nil
	}

	if suppressed, reason := s.checkCausalSuppression(a); suppressed {
		result.IsSuppressed = true
		result.SuppressionReason = reason
		s.logger.Debug("alert suppressed by causal chain",
			zap.String("fingerprint", a.Fingerprint),
			zap.String("reason", reason))
		return result, nil
	}

	return result, nil
}

// checkInhibitionRules 声明式规则检查（手册 §5：source/target 条件 + topologyScope + timeWindow）
func (s *AlertSuppressor) checkInhibitionRules(a *alert_models.EnrichedAlert) *inhibitionMatch {
	if len(s.inhibitionRules) == 0 {
		return nil
	}
	s.activeMu.RLock()
	active := make([]*alert_models.EnrichedAlert, 0, len(s.activeAlerts))
	for _, alert := range s.activeAlerts {
		active = append(active, alert)
	}
	s.activeMu.RUnlock()
	return evaluateInhibitionRules(a, active, s.inhibitionRules, s.config.TimeWindowSeconds)
}

// checkTopologySuppression 检查拓扑抑制规则
func (s *AlertSuppressor) checkTopologySuppression(a *alert_models.EnrichedAlert) (bool, string) {
	path := ParseTopologyPath(a.TopologyPath)
	if len(path) == 0 {
		return false, ""
	}

	cutoff := time.Now().Add(-time.Duration(s.config.TimeWindowSeconds) * time.Second)
	maxDepth := s.config.MaxDepth
	if maxDepth <= 0 || maxDepth > len(path) {
		maxDepth = len(path)
	}

	for i := 0; i < maxDepth; i++ {
		parent := path[i]
		// 按身份跳过自身资源（而非按位置砍尾）：路径形如 [Node, Pod(自身), Owner]，
		// 自身在中间、Owner 在末尾；旧逻辑 maxDepth=len-1 砍尾会漏掉 Owner 父节点，
		// 导致 Deployment 告警压不了自己的 Pod。按身份跳自身后 Node 与 Owner 都受检。
		if parent.Type == a.ResourceType && parent.Name == a.ResourceName {
			continue
		}
		parentAlerts := s.getParentAlerts(parent.Type, parent.Name, a.Namespace)
		for _, parentAlert := range parentAlerts {
			// 跳过自身：告警不应抑制自己（自身已先登记进活跃表，按节点匹配会命中自己）
			if parentAlert.Fingerprint == a.Fingerprint {
				continue
			}
			if parentAlert.Status != "firing" {
				continue
			}
			if livenessTime(parentAlert).Before(cutoff) {
				continue
			}
			reason := fmt.Sprintf("被父节点告警抑制: %s:%s (告警: %s)",
				parent.Type, parent.Name, parentAlert.Labels["alertname"])
			return true, reason
		}
	}

	return false, ""
}

// livenessTime 返回告警存活时间基准：优先 LastReceivedAt（最近收到 firing 信号），
// 缺失时回退 StartsAt（兼容未经 updateActiveAlerts 登记的历史数据）。
func livenessTime(a *alert_models.EnrichedAlert) time.Time {
	if !a.LastReceivedAt.IsZero() {
		return a.LastReceivedAt
	}
	return a.StartsAt
}

// isCriticalityException 检查告警是否属于业务关键级别
func (s *AlertSuppressor) isCriticalityException(a *alert_models.EnrichedAlert) bool {
	criticality := a.BusinessContext.Criticality
	if criticality == "" {
		criticality = a.EnrichTags["criticality"]
	}
	if criticality == "" {
		return false
	}
	for _, exc := range s.config.CriticalityExceptions {
		if criticality == exc {
			return true
		}
	}
	return false
}

// getParentAlerts 获取父节点的活跃告警（Node 为集群级资源不限 namespace，
// 其余资源要求同 namespace，避免跨 ns 同名误抑制）
func (s *AlertSuppressor) getParentAlerts(resourceType, resourceName, namespace string) []*alert_models.EnrichedAlert {
	s.activeMu.RLock()
	defer s.activeMu.RUnlock()
	var alerts []*alert_models.EnrichedAlert
	for _, alert := range s.activeAlerts {
		if resourceType == "Node" {
			// Node 父告警只认 Node 自身的告警，不认运行在该节点上的兄弟 Pod 告警，
			// 否则同节点兄弟 Pod 会互相误抑制（把真实兄弟故障藏掉）。
			if alert.ResourceType == "Node" && alert.ResourceName == resourceName {
				alerts = append(alerts, alert)
			}
			continue
		}
		if alert.ResourceType == resourceType && alert.ResourceName == resourceName && alert.Namespace == namespace {
			alerts = append(alerts, alert)
		}
	}
	return alerts
}

// updateActiveAlerts 更新活跃告警缓存
func (s *AlertSuppressor) updateActiveAlerts(a *alert_models.EnrichedAlert) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	switch a.Status {
	case "firing":
		a.LastReceivedAt = time.Now()
		s.activeAlerts[a.Fingerprint] = a
		s.indexByBusinessApp(a)
	case "resolved":
		s.removeFromBizAppIndex(a)
		delete(s.activeAlerts, a.Fingerprint)
	}
}

func (s *AlertSuppressor) indexByBusinessApp(a *alert_models.EnrichedAlert) {
	appName := a.BusinessContext.AppName
	if appName == "" {
		return
	}
	key := appName + "|" + a.BusinessContext.Namespace
	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	if s.bizAppAlertIndex[key] == nil {
		s.bizAppAlertIndex[key] = make(map[string]struct{})
	}
	s.bizAppAlertIndex[key][a.Fingerprint] = struct{}{}
}

func (s *AlertSuppressor) removeFromBizAppIndex(a *alert_models.EnrichedAlert) {
	appName := a.BusinessContext.AppName
	if appName == "" {
		return
	}
	key := appName + "|" + a.BusinessContext.Namespace
	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	delete(s.bizAppAlertIndex[key], a.Fingerprint)
	if len(s.bizAppAlertIndex[key]) == 0 {
		delete(s.bizAppAlertIndex, key)
	}
}

func (s *AlertSuppressor) checkCausalSuppression(a *alert_models.EnrichedAlert) (bool, string) {
	if a.BusinessContext.AppName == "" || a.BusinessCalls == nil || len(a.BusinessCalls.Downstreams) == 0 {
		return false, ""
	}
	// 锁序统一为 activeMu → indexMu（与 updateActiveAlerts/evictStaleAlerts 一致）。
	// 旧实现持 indexMu.RLock 期间再取 activeMu.RLock，与写路径交叉等锁死锁，
	// worker 永久挂起导致 webhook 不回复、AM 丢弃 resolved（2026-12-09 事故）。
	// 现改为 activeMu 读锁内快照下游指纹并读活跃表，全程不嵌套反向锁。
	s.activeMu.RLock()
	defer s.activeMu.RUnlock()
	s.indexMu.RLock()
	type candidate struct {
		fp  string
		app string
	}
	var candidates []candidate
	for _, ds := range a.BusinessCalls.Downstreams {
		// 下游索引按下游应用自己的 ns 建立，key 须用下游 ns 才能匹配跨 ns 调用；
		// ds.Namespace 缺失时回退调用方 ns（兼容未填充 ns 的历史数据）。
		dsNS := ds.Namespace
		if dsNS == "" {
			dsNS = a.BusinessContext.Namespace
		}
		key := ds.AppName + "|" + dsNS
		for fp := range s.bizAppAlertIndex[key] {
			// 跳过自身：自身告警已先登记进索引，下游包含自身应用时不应自我抑制
			if fp == a.Fingerprint {
				continue
			}
			candidates = append(candidates, candidate{fp: fp, app: ds.AppName})
		}
	}
	s.indexMu.RUnlock()
	for _, c := range candidates {
		// 严重度守卫：下游低级别告警（warning/info）不压上游 error 及以上——
		// 下游磁盘 warning 不该藏掉上游服务 error（S3）。
		src := s.activeAlerts[c.fp]
		if src != nil && !causalSeverityAllows(src, a) {
			continue
		}
		return true, fmt.Sprintf("causal: downstream %s is firing", c.app)
	}
	return false, ""
}

// causalSeverityAllows 因果抑制严重度守卫：源（下游）为 warning/info 时
// 不抑制 target（上游）error/critical 及以上；其余组合放行。
// severity 取 EnrichTags 优先、Labels 兜底（与 matchInhibitionSource 一致）。
func causalSeverityAllows(src, target *alert_models.EnrichedAlert) bool {
	sev := func(a *alert_models.EnrichedAlert) string {
		if s := a.EnrichTags["severity"]; s != "" {
			return s
		}
		return a.Labels["severity"]
	}
	srcSev, tgtSev := sev(src), sev(target)
	lowSrc := srcSev == "warning" || srcSev == "info"
	highTgt := tgtSev == "error" || tgtSev == "critical"
	return !(lowSrc && highTgt)
}

func (s *AlertSuppressor) evictStaleAlerts() {
	maxAge := s.config.MaxAlertAgeMinutes
	if maxAge <= 0 {
		maxAge = 60
	}
	interval := s.config.CleanupIntervalSec
	if interval <= 0 {
		interval = 60
	}

	s.activeMu.Lock()
	defer s.activeMu.Unlock()

	if time.Since(s.lastCleanup) < time.Duration(interval)*time.Second {
		return
	}

	cutoff := time.Now().Add(-time.Duration(maxAge) * time.Minute)
	for fp, alert := range s.activeAlerts {
		// 按 LastReceivedAt（多久没收到信号）老化，而非 StartsAt（firing 了多久）：
		// 长燃根因只要持续重发就保持活跃，不会因 firing 久了被踢出而停止抑制衍生告警。
		if livenessTime(alert).Before(cutoff) {
			delete(s.activeAlerts, fp)
			// 同步清理业务索引，否则过期下游告警会永久误抑制上游
			s.removeFromBizAppIndex(alert)
		}
	}
	s.lastCleanup = time.Now()
}

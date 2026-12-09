package executor

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"gitee.com/tddh/mutong/interfaces"
	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosisPkg "gitee.com/tddh/mutong/models/diagnosis"
	ex "gitee.com/tddh/mutong/models/executor"
	diagEngine "gitee.com/tddh/mutong/services/diagnosis"
)

// AutoDiagnosisPipeline watches for processed alerts and triggers diagnosis -> remediation
type AutoDiagnosisPipeline struct {
	logger        interfaces.Logger
	engine        *diagEngine.Engine
	bridge        *RemediationBridge
	executor      interfaces.Executor
	executorMu    sync.RWMutex
	alertQueue    chan *alert_models.ProcessedAlert
	enabled       bool
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	stopped       atomic.Bool
	redisStorage  *diagEngine.RedisStorage
	pgStorage     *diagEngine.PostgresStorage
	cacheTTL      time.Duration
	deepDiagnoser DeepDiagnoseFunc
	// resolvedRetroFn 告警恢复收尾钩子：生成复盘草稿（N8，不自动发布）
	resolvedRetroFn func(fingerprint string)
	// cycleMu 串行化「告警恢复作废」与「落待审批计划」：resolved 到达后不得再有该周期的 pending 落库，
	// 否则旧计划会残留并可被审批执行。resolvedFP 记录当前已恢复的 fingerprint。
	cycleMu    sync.Mutex
	resolvedFP map[string]time.Time // fingerprint → 恢复时刻；超过 resolvedFlagTTL 自动清除
}

// DeepDiagnoseFunc 调工具 Agent 对告警做深度排查，返回更完整的诊断结果；
// 返回 nil 表示沿用基础诊断结果。
type DeepDiagnoseFunc func(ctx context.Context, alert *alert_models.ProcessedAlert, base *diagnosisPkg.DiagnosisResult) (*diagnosisPkg.DiagnosisResult, error)

// SetDeepDiagnoser 注入深度排查能力（置信度不足时自动触发）
func (p *AutoDiagnosisPipeline) SetDeepDiagnoser(fn DeepDiagnoseFunc) {
	p.deepDiagnoser = fn
}

// SetResolvedRetroHook 注入恢复收尾钩子（resolved 且周期内有诊断/处置记录时生成复盘草稿）。
func (p *AutoDiagnosisPipeline) SetResolvedRetroHook(fn func(fingerprint string)) {
	p.resolvedRetroFn = fn
}

// NewAutoDiagnosisPipeline creates a new auto-diagnosis pipeline instance
func NewAutoDiagnosisPipeline(logger interfaces.Logger, engine *diagEngine.Engine, bridge *RemediationBridge, executor interfaces.Executor, enabled bool) *AutoDiagnosisPipeline {
	return &AutoDiagnosisPipeline{
		logger:     logger,
		engine:     engine,
		bridge:     bridge,
		executor:   executor,
		alertQueue: make(chan *alert_models.ProcessedAlert, 100),
		enabled:    enabled,
		resolvedFP: make(map[string]time.Time),
	}
}

// SetExecutor updates the executor used by the pipeline
func (p *AutoDiagnosisPipeline) SetExecutor(executor interfaces.Executor) {
	p.executorMu.Lock()
	defer p.executorMu.Unlock()
	p.executor = executor
}

// SetDiagnosisResultStore 注入诊断结果存储，让自动诊断结果可被前端复用（否则点开告警会现场重新诊断）
func (p *AutoDiagnosisPipeline) SetDiagnosisResultStore(redis *diagEngine.RedisStorage, pg *diagEngine.PostgresStorage, cacheTTL time.Duration) {
	p.redisStorage = redis
	p.pgStorage = pg
	p.cacheTTL = cacheTTL
}

func (p *AutoDiagnosisPipeline) getExecutor() interfaces.Executor {
	p.executorMu.RLock()
	defer p.executorMu.RUnlock()
	return p.executor
}

// OnAlertProcessed is the callback invoked when an alert has been processed by the alert pipeline
func (p *AutoDiagnosisPipeline) OnAlertProcessed(ctx context.Context, alert *alert_models.ProcessedAlert) {
	if !p.enabled || p.stopped.Load() {
		return
	}
	if alert == nil {
		return
	}
	select {
	case p.alertQueue <- alert:
	default:
		if p.logger != nil {
			p.logger.Warn("AutoDiagnosis queue full, dropping alert for auto-diagnosis", zap.String("fingerprint", alert.Fingerprint))
		}
	}
}

// markResolved 记录告警恢复并作废该周期的待审批计划（返回前完成，保证之后不再有该周期 pending 落库）
func (p *AutoDiagnosisPipeline) markResolved(alert *alert_models.ProcessedAlert) {
	// 全程持锁：与落 pending 串行，保证不会「先放行新周期落库，再被本函数误作废」
	p.cycleMu.Lock()
	defer p.cycleMu.Unlock()
	now := time.Now()
	// 顺带清理过期标记：恢复后不再复发的 fingerprint 不会永久累积
	for fp, at := range p.resolvedFP {
		if now.Sub(at) > resolvedFlagTTL {
			delete(p.resolvedFP, fp)
		}
	}
	p.resolvedFP[alert.Fingerprint] = now
	if exec := p.getExecutor(); exec != nil {
		if err := exec.CancelPendingPlans(alert.Fingerprint, alert.StartsAt); err != nil && p.logger != nil {
			p.logger.Warn("Auto-diagnosis failed to cancel pending plans on resolve",
				zap.String("fingerprint", alert.Fingerprint), zap.Error(err))
		}
	}
	// N8：resolved 收尾——周期内有诊断/处置记录时生成复盘草稿（不自动发布）。
	if p.resolvedRetroFn != nil {
		fp := alert.Fingerprint
		go p.resolvedRetroFn(fp)
	}
}

// markFiring 新故障周期开始：清除恢复标记
func (p *AutoDiagnosisPipeline) markFiring(alert *alert_models.ProcessedAlert) {
	p.cycleMu.Lock()
	delete(p.resolvedFP, alert.Fingerprint)
	p.cycleMu.Unlock()
}

// resolvedFlagTTL 恢复标记保留时长：只需覆盖在途诊断的最长时间（含 LLM 深度排查），
// 之后靠 DB 的 startsAt 周期边界兜底。
const resolvedFlagTTL = 30 * time.Minute

// ShouldAutoDiagnose determines if the given alert should trigger auto-diagnosis
func (p *AutoDiagnosisPipeline) ShouldAutoDiagnose(alert *alert_models.ProcessedAlert) bool {
	if alert == nil {
		return false
	}
	// 1. status firing
	if alert.Status != "firing" {
		return false
	}
	// 2. severity must be warning or critical
	sev := strings.ToLower(alert.Routing.Severity)
	if sev != "warning" && sev != "critical" {
		return false
	}
	// 3. not suppressed
	if alert.Suppression.IsSuppressed {
		return false
	}
	// 4. recognizable resource type（N8：扩到 StatefulSet/DaemonSet/Service）
	switch alert.ResourceType {
	case "Pod", "Node", "Deployment", "StatefulSet", "DaemonSet", "Service":
		return true
	}
	return false
}

// Start launches a background worker to process incoming alerts
func (p *AutoDiagnosisPipeline) Start(ctx context.Context) {
	if !p.enabled {
		return
	}
	// Use a child context so we can cancel this pipeline independently
	childCtx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			select {
			case a, ok := <-p.alertQueue:
				if !ok {
					return
				}
				p.processAlert(childCtx, a)
			case <-childCtx.Done():
				return
			}
		}
	}()
}

// Stop stops the background processing
func (p *AutoDiagnosisPipeline) Stop() {
	if !p.stopped.CompareAndSwap(false, true) {
		return
	}
	if p.cancel != nil {
		p.cancel()
	}
	close(p.alertQueue)
	p.wg.Wait()
}

// buildDiagnosisRequest 把告警字段一一映射到诊断请求（F6：此前 Resource 被塞入 Kind，
// ResourceKind/ResourceName/AlertName/Severity 全空，只能靠 fingerprint 兜底）。
func buildDiagnosisRequest(alert *alert_models.ProcessedAlert) diagnosisPkg.DiagnosisRequest {
	return diagnosisPkg.DiagnosisRequest{
		Fingerprint:  alert.Fingerprint,
		Namespace:    alert.Namespace,
		Resource:     alert.ResourceName,
		ResourceKind: alert.ResourceType,
		ResourceName: alert.ResourceName,
		AlertName:    alert.Labels["alertname"],
		Severity:     alert.Routing.Severity,
	}
}

// processAlert runs the diagnosis and potential remediation for a single alert
func (p *AutoDiagnosisPipeline) processAlert(ctx context.Context, alert *alert_models.ProcessedAlert) {
	if alert == nil {
		return
	}
	// 告警恢复：作废该周期待审批计划，不进诊断（resolved 必须先于 ShouldAutoDiagnose 的 firing 门槛处理）
	if alert.Status == "resolved" {
		p.markResolved(alert)
		return
	}
	p.markFiring(alert)
	if !p.ShouldAutoDiagnose(alert) {
		return
	}
	req := buildDiagnosisRequest(alert)

	// Run in a separate goroutine so as not to block this worker
	go func() {
		res, err := p.engine.Diagnose(ctx, req)
		if err != nil {
			if p.logger != nil {
				p.logger.Warn("Auto-diagnosis diagnosis failed", zap.Error(err))
			}
			return
		}
		if res == nil {
			return
		}

		// F7：证据贫瘠（只有状态描述，无日志/事件/指标/配置证据）或置信度不足时深度排查。
		// 此前仅看置信度：nats 案例快照恰 80% 且证据只有一句状态描述，贫瘠结论直接入库供复盘引用。
		if p.deepDiagnoser != nil && needsDeepDiagnosis(res) {
			if p.logger != nil {
				p.logger.Info("Auto-diagnosis evidence insufficient or confidence low, running deep tool-based diagnosis",
					zap.String("fingerprint", alert.Fingerprint),
					zap.Float64("confidence", maxRootCauseConfidence(res)),
					zap.Bool("evidence_poor", !hasSubstantiveEvidence(res)))
			}
			if deep, derr := p.deepDiagnoser(ctx, alert, res); derr != nil {
				if p.logger != nil {
					p.logger.Warn("Deep diagnosis failed, using base result", zap.String("fingerprint", alert.Fingerprint), zap.Error(derr))
				}
			} else if deep != nil {
				res = deep
				if p.logger != nil {
					p.logger.Info("Deep diagnosis completed",
						zap.String("fingerprint", alert.Fingerprint),
						zap.Float64("confidence", maxRootCauseConfidence(res)))
				}
			}
		}

		if p.redisStorage != nil {
			if err := p.redisStorage.CacheDiagnosisResult(ctx, alert.Fingerprint, res, p.cacheTTL); err != nil && p.logger != nil {
				p.logger.Warn("Auto-diagnosis failed to cache diagnosis result", zap.String("fingerprint", alert.Fingerprint), zap.Error(err))
			}
		}
		if p.pgStorage != nil {
			if err := p.pgStorage.SaveDiagnosisResult(ctx, alert.Fingerprint, res, ""); err != nil && p.logger != nil {
				p.logger.Warn("Auto-diagnosis failed to persist diagnosis result", zap.String("fingerprint", alert.Fingerprint), zap.Error(err))
			}
		}

		exec := p.getExecutor()
		autoMode := false
		if exec != nil {
			autoMode = exec.IsAutoMode()
		}
		plan, shouldAuto := p.bridge.CreatePlanFromDiagnosis(res, autoMode)
		if plan == nil {
			return
		}
		plan.Fingerprint = alert.Fingerprint
		if shouldAuto {
			if exec != nil {
				if _, err := p.bridge.ExecuteRemediation(ctx, plan, exec); err != nil {
					if p.logger != nil {
						p.logger.Error("Auto-diagnosis remediation execution failed", zap.Error(err))
					}
				}
			} else {
				if p.logger != nil {
					p.logger.Warn("Auto-diagnosis cannot execute: executor not configured", zap.String("plan_id", plan.ID))
				}
			}
		} else {
			if exec != nil {
				// AM 对持续 firing 的告警每 10s~4h 重发，每次重发都走到这里；
				// 同一故障周期已有待审批计划时不重复落审计（2026-10-04 曾因此刷出 58.9 万条 pending 记录）。
				// 与 markResolved 共用 cycleMu：诊断在途期间告警恢复，这里要么在作废前落库（随后被作废），
				// 要么看到恢复标记直接放弃，不会产生「恢复后才落库」的孤儿计划。
				p.cycleMu.Lock()
				defer p.cycleMu.Unlock()
				if shouldSkipPending(!p.resolvedFP[alert.Fingerprint].IsZero(), exec, alert) {
					return
				}
				audit := ex.AuditLog{
					ID:           generateAuditID(),
					Plan:         *plan,
					Result:       ex.ExecutionResult{Success: false, Message: "pending approval (not auto-executed)", Timestamp: time.Now()},
					AutoExecuted: false,
					ApprovedBy:   "",
					Timestamp:    time.Now(),
				}
				if err := exec.RecordAudit(ctx, audit); err != nil && p.logger != nil {
					p.logger.Warn("Auto-diagnosis failed to record pending plan", zap.String("plan_id", plan.ID), zap.Error(err))
				}
			} else {
				if p.logger != nil {
					p.logger.Info("Auto-diagnosis produced remediation plan but manual approval required", zap.String("plan_id", plan.ID))
				}
			}
		}
	}()
}

// maxRootCauseConfidence 返回诊断结果中最高的根因置信度
func maxRootCauseConfidence(res *diagnosisPkg.DiagnosisResult) float64 {
	if res == nil {
		return 0
	}
	var m float64
	for _, rc := range res.RootCauses {
		if rc.Confidence > m {
			m = rc.Confidence
		}
	}
	return m
}

// needsDeepDiagnosis 深度排查触发：证据不足 OR 置信度 < 0.8（F7）。
func needsDeepDiagnosis(res *diagnosisPkg.DiagnosisResult) bool {
	return !hasSubstantiveEvidence(res) || maxRootCauseConfidence(res) < 0.8
}

// hasSubstantiveEvidence 判断快照是否含实质证据：日志/指标/事件/资源细节/副本健康，
// 而非只有"Pod 处于 CrashLoopBackOff"这类状态描述。
func hasSubstantiveEvidence(res *diagnosisPkg.DiagnosisResult) bool {
	if res == nil {
		return false
	}
	if len(res.RecentLogs) > 0 || len(res.Metrics) > 0 {
		return true
	}
	if topo := res.TopologySnapshot; topo != nil {
		if topo.EventHistory != "" || topo.ResourceDetail != "" || topo.RevisionHistory != "" {
			return true
		}
	}
	for _, rc := range res.RootCauses {
		for _, ev := range rc.Evidence {
			if strings.Contains(ev, "副本健康") || strings.Contains(ev, "日志") || strings.Contains(ev, "事件") {
				return true
			}
		}
	}
	return false
}

// shouldSkipPending 落待审批计划前的判定：告警已恢复，或同一故障周期已有待审批计划。
// 查重出错时保守放行（宁可多一条 pending 也不丢计划，由 HasPendingPlan 的索引查询保证低错误率）。
func shouldSkipPending(resolved bool, exec interfaces.Executor, alert *alert_models.ProcessedAlert) bool {
	if resolved {
		return true
	}
	pending, err := exec.HasPendingPlan(alert.Fingerprint, alert.StartsAt)
	return err == nil && pending
}

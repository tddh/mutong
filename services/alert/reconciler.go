package alert

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.uber.org/zap"

	"gitee.com/tddh/mutong/interfaces"
	alert_interfaces "gitee.com/tddh/mutong/interfaces/alert"
)

// ReconcileConfig 告警状态对账配置（2026-12-09 事故治本：发送端漏发/丢弃
// resolved 时，以 vmalert 经 remoteWrite 落入 VM 的 ALERTS 状态为权威兜底）。
type ReconcileConfig struct {
	Enabled       bool   `yaml:"enabled" json:"enabled"`
	PrometheusURL string `yaml:"prometheusUrl" json:"prometheusUrl"` // 空则回退 prometheus.url
	IntervalSec   int    `yaml:"intervalSec" json:"intervalSec"`
	GraceMin      int    `yaml:"graceMin" json:"graceMin"` // firing 静默超过该分钟数才判定孤儿
}

// AlertReconciler 定时比对本地 firing 与 VM ALERTS 活跃集，孤儿标 resolved。
type AlertReconciler struct {
	logger  interfaces.Logger
	storage alert_interfaces.AlertStorage
	cfg     ReconcileConfig
	client  *http.Client
	stopCh  chan struct{}
}

// NewAlertReconciler 创建对账器；未启用或无 URL 返回 nil（不启动）。
func NewAlertReconciler(logger interfaces.Logger, storage alert_interfaces.AlertStorage, cfg ReconcileConfig) *AlertReconciler {
	if !cfg.Enabled || cfg.PrometheusURL == "" || storage == nil {
		return nil
	}
	if cfg.IntervalSec <= 0 {
		cfg.IntervalSec = 60
	}
	if cfg.GraceMin <= 0 {
		cfg.GraceMin = 10
	}
	return &AlertReconciler{
		logger:  logger,
		storage: storage,
		cfg:     cfg,
		client:  &http.Client{Timeout: 10 * time.Second},
		stopCh:  make(chan struct{}),
	}
}

// Start 启动后台对账循环。
func (r *AlertReconciler) Start() {
	go func() {
		t := time.NewTicker(time.Duration(r.cfg.IntervalSec) * time.Second)
		defer t.Stop()
		for {
			select {
			case <-r.stopCh:
				return
			case <-t.C:
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				n, err := r.ReconcileOnce(ctx)
				cancel()
				if err != nil {
					r.logger.Warn("alert reconcile failed", zap.Error(err))
				} else if n > 0 {
					r.logger.Info("alert reconcile resolved orphans", zap.Int("count", n))
				}
				// 对账直接改存储，不经 Process；每轮刷新活跃 gauge，避免面板滞留旧值
				stats := r.storage.GetStats()
				(&AlertMetrics{}).SetActiveFiring(stats["firing"])
				(&AlertMetrics{}).SetActiveResolved(stats["resolved"])
			}
		}
	}()
}

// Stop 停止对账循环。
func (r *AlertReconciler) Stop() { close(r.stopCh) }

// ReconcileOnce 执行一轮对账，返回标记 resolved 的孤儿数。
// 权威集查询失败或为空时不做任何标记（防 VM 故障/规则全删时误清真实告警）。
func (r *AlertReconciler) ReconcileOnce(ctx context.Context) (int, error) {
	active, err := r.fetchActiveKeys(ctx)
	if err != nil {
		return 0, err
	}
	if len(active) == 0 {
		return 0, nil
	}
	firing, err := r.storage.GetActiveAlerts(ctx, nil) // 缺省 status=firing；status 键在内存存储会走标签匹配
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-time.Duration(r.cfg.GraceMin) * time.Minute)
	resolved := 0
	for _, a := range firing {
		if a == nil {
			continue
		}
		if _, ok := active[reconcileKey(a.Labels)]; ok {
			continue
		}
		if a.ProcessedAt.After(cutoff) {
			continue // 仍在静默宽限期，可能只是重发间隔未到
		}
		a.Status = "resolved"
		a.EndsAt = time.Now()
		if err := r.storage.Save(ctx, a); err != nil {
			r.logger.Warn("reconcile save failed", zap.String("fingerprint", a.Fingerprint), zap.Error(err))
			continue
		}
		resolved++
	}
	return resolved, nil
}

// reconcileKey 状态身份键：alertname+namespace+pod+container+cluster。
// 不用 fingerprint：发送端指纹算法可能与本地不一致，标签身份才是语义权威。
func reconcileKey(labels map[string]string) string {
	return strings.Join([]string{
		labels["alertname"], labels["namespace"], labels["pod"], labels["container"], labels["cluster"],
	}, "|")
}

type promQueryResponse struct {
	Status string `json:"status"`
	Data   struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
		} `json:"result"`
	} `json:"data"`
}

func (r *AlertReconciler) fetchActiveKeys(ctx context.Context) (map[string]struct{}, error) {
	q := url.Values{}
	q.Set("query", `ALERTS{alertstate="firing"}`)
	endpoint := strings.TrimRight(r.cfg.PrometheusURL, "/") + "/api/v1/query?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus query status %d", resp.StatusCode)
	}
	var pr promQueryResponse
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		return nil, err
	}
	if pr.Status != "success" {
		return nil, fmt.Errorf("prometheus query status %s", pr.Status)
	}
	keys := make(map[string]struct{}, len(pr.Data.Result))
	for _, s := range pr.Data.Result {
		keys[reconcileKey(s.Metric)] = struct{}{}
	}
	return keys, nil
}

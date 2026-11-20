package alert

import (
	"fmt"
	"strings"
	"sync"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
)

// AlertAggregator aggregates alerts into groups within a time window.
//   - groups: mapping from group key to AlertGroup
//   - mu: protects access to groups
//   - window: aggregation time window
type AlertAggregator struct {
	groups map[string]*AlertGroup
	mu     sync.RWMutex
	window time.Duration

	groupBy   []string      // 分组标签（默认 alertname+namespace+owner）
	groupWait time.Duration // 新组首次通知前的等待期

	ticker   *time.Ticker
	done     chan struct{}
	stopOnce sync.Once
}

// AlertGroup represents a collection of related alerts that should be notified together.
type AlertGroup struct {
	ID           string
	Alerts       []*alert_models.ProcessedAlert
	FirstSeen    time.Time
	LastSeen     time.Time
	CreatedAt    time.Time // 组创建墙钟时间（groupWait 组龄基准，不用事件时间）
	Summary      string
	ResourceKind string
	Namespace    string
}

// NewAlertAggregator creates a new aggregator with the specified time window.
func NewAlertAggregator(window time.Duration) *AlertAggregator {
	return &AlertAggregator{
		groups: make(map[string]*AlertGroup),
		window: window,
		done:   make(chan struct{}),
	}
}

// WithGroupBy 配置分组标签（支持 alertname/namespace/owner/resourceType 及任意告警标签）
func (ag *AlertAggregator) WithGroupBy(labels []string) *AlertAggregator {
	ag.groupBy = labels
	return ag
}

// WithGroupWait 配置新组首次通知等待期（groupWait 语义：组龄达到 wait 才随下次 flush 通知）
func (ag *AlertAggregator) WithGroupWait(wait time.Duration) *AlertAggregator {
	ag.groupWait = wait
	return ag
}

// GroupKey derives a grouping key for an alert.
// 配置了 groupBy 时按声明标签拼接；否则沿用 alertname + namespace + owner。
func (ag *AlertAggregator) GroupKey(pa *alert_models.ProcessedAlert) string {
	if pa == nil {
		return ""
	}
	if len(ag.groupBy) > 0 {
		parts := make([]string, 0, len(ag.groupBy))
		for _, label := range ag.groupBy {
			parts = append(parts, ag.groupValue(pa, label))
		}
		return strings.Join(parts, "|")
	}
	var name, ns, owner string
	if pa.Labels != nil {
		if v := pa.Labels["alertname"]; v != "" {
			name = v
		}
	}
	if pa.Namespace != "" {
		ns = pa.Namespace
	}
	if pa.OwnerName != "" {
		owner = pa.OwnerName
	}
	return fmt.Sprintf("%s|%s|%s", name, ns, owner)
}

func (ag *AlertAggregator) groupValue(pa *alert_models.ProcessedAlert, label string) string {
	switch label {
	case "namespace":
		return pa.Namespace
	case "owner":
		return pa.OwnerName
	case "resourceType", "kind":
		return pa.ResourceType
	default:
		if pa.Labels != nil {
			return pa.Labels[label]
		}
		return ""
	}
}

// Add inserts an alert into its corresponding group, creating the group if needed.
func (ag *AlertAggregator) Add(alert *alert_models.ProcessedAlert) {
	if alert == nil {
		return
	}
	key := ag.GroupKey(alert)
	if key == "" {
		// ignore alerts without a usable key
		return
	}
	ag.mu.Lock()
	defer ag.mu.Unlock()

	grp, ok := ag.groups[key]
	if !ok {
		grp = &AlertGroup{
			ID:        key,
			Alerts:    []*alert_models.ProcessedAlert{alert},
			FirstSeen: alert.StartsAt,
			LastSeen:  alert.StartsAt,
			CreatedAt: time.Now(),
			Namespace: alert.Namespace,
		}
		if alert.ResourceType != "" {
			grp.ResourceKind = alert.ResourceType
		}
		ag.groups[key] = grp
		return
	}

	// append to existing group
	grp.Alerts = append(grp.Alerts, alert)
	// Update time bounds
	if !alert.StartsAt.IsZero() {
		if grp.FirstSeen.IsZero() || alert.StartsAt.Before(grp.FirstSeen) {
			grp.FirstSeen = alert.StartsAt
		}
		if alert.StartsAt.After(grp.LastSeen) {
			grp.LastSeen = alert.StartsAt
		}
	}
}

// Flush returns all current groups and clears the internal state.
func (ag *AlertAggregator) Flush() []*AlertGroup {
	ag.mu.Lock()
	defer ag.mu.Unlock()
	groups := make([]*AlertGroup, 0, len(ag.groups))
	for _, g := range ag.groups {
		// enrich summary for the group if not already set
		if g.Summary == "" {
			g.Summary = fmt.Sprintf("%d alert(s) in namespace %s", len(g.Alerts), g.Namespace)
		}
		groups = append(groups, g)
	}
	// clear current groups after flushing
	ag.groups = make(map[string]*AlertGroup)
	return groups
}

// FlushReady 返回组龄达到 minAge 的组并移除，未达龄的组保留到下次 flush（groupWait 语义）。
// minAge <= 0 时等价于 Flush。
func (ag *AlertAggregator) FlushReady(minAge time.Duration) []*AlertGroup {
	ag.mu.Lock()
	defer ag.mu.Unlock()
	now := time.Now()
	ready := make([]*AlertGroup, 0, len(ag.groups))
	for key, g := range ag.groups {
		if minAge > 0 && now.Sub(g.CreatedAt) < minAge {
			continue
		}
		if g.Summary == "" {
			g.Summary = fmt.Sprintf("%d alert(s) in namespace %s", len(g.Alerts), g.Namespace)
		}
		ready = append(ready, g)
		delete(ag.groups, key)
	}
	return ready
}

// StartFlushScheduler starts a periodic flush with the given interval. The callback is
// invoked with the list of aggregated groups on each flush.
func (ag *AlertAggregator) StartFlushScheduler(interval time.Duration, callback func([]*AlertGroup)) {
	ag.mu.Lock()
	if ag.ticker != nil {
		ag.mu.Unlock()
		return
	}
	ag.window = interval
	ticker := time.NewTicker(interval)
	ag.ticker = ticker
	done := ag.done
	wait := ag.groupWait
	ag.mu.Unlock()

	go func() {
		// Capture the ticker locally: Stop() may nil the field concurrently.
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				groups := ag.FlushReady(wait)
				if len(groups) > 0 && callback != nil {
					callback(groups)
				}
			case <-done:
				return
			}
		}
	}()
}

// Stop stops the flush scheduler
func (ag *AlertAggregator) Stop() {
	ag.stopOnce.Do(func() {
		ag.mu.Lock()
		defer ag.mu.Unlock()
		if ag.ticker != nil {
			ag.ticker.Stop()
			ag.ticker = nil
		}
		if ag.done != nil {
			close(ag.done)
			ag.done = nil
		}
	})
}

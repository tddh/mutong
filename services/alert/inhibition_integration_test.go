package alert

import (
	"context"
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
)

func TestCheckSuppression_InhibitionRuleIntegration(t *testing.T) {
	rules := []InhibitionRule{{
		Name:          "node-suppress-pods",
		Source:        InhibitionSource{ResourceType: "Node"},
		Target:        InhibitionTarget{ResourceType: "Pod"},
		TopologyScope: ScopeSameNode,
	}}
	sup, err := NewAlertSuppressor(&mockLogger{}, &mockGraphDBForSuppressor{}, rules, SuppressionConfig{
		TimeWindowSeconds:  300,
		SeverityExceptions: []string{"critical"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	nodeAlert := makeRuleAlert("node-fp", "Node", "n1", "", "n1", "", "", "", "critical")
	if _, err := sup.CheckSuppression(ctx, nodeAlert); err != nil {
		t.Fatal(err)
	}

	podAlert := makeRuleAlert("pod-fp", "Pod", "p1", "prod", "n1", "", "", "", "warning")
	res, err := sup.CheckSuppression(ctx, podAlert)
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsSuppressed {
		t.Fatal("pod on alerting node should be suppressed by rule")
	}
	if len(res.SuppressedBy) != 1 || res.SuppressedBy[0] != "node-fp" {
		t.Fatalf("SuppressedBy should carry source fingerprint, got %v", res.SuppressedBy)
	}
	if res.SuppressionReason != "rule: node-suppress-pods | scope: same_node" {
		t.Fatalf("unexpected reason: %s", res.SuppressionReason)
	}

	// critical 豁免：规则不得抑制 critical 告警
	criticalPod := makeRuleAlert("crit-fp", "Pod", "p2", "prod", "n1", "", "", "", "critical")
	res2, err := sup.CheckSuppression(ctx, criticalPod)
	if err != nil {
		t.Fatal(err)
	}
	if res2.IsSuppressed {
		t.Fatal("critical pod must be exempt from suppression")
	}
}

func TestCheckSuppression_CrossNamespaceNotSuppressed(t *testing.T) {
	sup, err := NewAlertSuppressor(&mockLogger{}, &mockGraphDBForSuppressor{}, nil, SuppressionConfig{TimeWindowSeconds: 300})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// 同名 Deployment 分属两个 namespace，拓扑路径父节点匹配不得跨 ns
	a1 := makeRuleAlert("fp1", "Deployment", "api", "team-a", "", "", "", "", "warning")
	a1.TopologyPath = []string{"Deployment:api"}
	a2 := makeRuleAlert("fp2", "Pod", "api-xyz", "team-b", "", "Deployment", "api", "", "warning")
	a2.TopologyPath = []string{"Deployment:api", "Pod:api-xyz"}
	if _, err := sup.CheckSuppression(ctx, a1); err != nil {
		t.Fatal(err)
	}
	res, err := sup.CheckSuppression(ctx, a2)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsSuppressed {
		t.Fatal("cross-namespace same-name parent must not suppress")
	}
}

func TestEvictStaleAlerts_CleansBizAppIndex(t *testing.T) {
	sup, err := NewAlertSuppressor(&mockLogger{}, &mockGraphDBForSuppressor{}, nil, SuppressionConfig{
		MaxAlertAgeMinutes: 1,
		CleanupIntervalSec: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	s := sup.(*AlertSuppressor)
	stale := makeRuleAlert("stale-fp", "Pod", "p1", "prod", "", "", "", "downstream-app", "warning")
	stale.StartsAt = time.Now().Add(-10 * time.Minute)
	s.updateActiveAlerts(stale)
	// 老化按 LastReceivedAt 判定：制造"很久没收到信号"的 stale 状态
	stale.LastReceivedAt = time.Now().Add(-10 * time.Minute)

	s.indexMu.RLock()
	_, indexed := s.bizAppAlertIndex["downstream-app|prod"]
	s.indexMu.RUnlock()
	if !indexed {
		t.Fatal("precondition: stale alert should be indexed")
	}

	s.lastCleanup = time.Now().Add(-2 * time.Second)
	s.evictStaleAlerts()

	s.activeMu.RLock()
	_, stillActive := s.activeAlerts["stale-fp"]
	s.activeMu.RUnlock()
	if stillActive {
		t.Fatal("stale alert should be evicted")
	}
	s.indexMu.RLock()
	_, stillIndexed := s.bizAppAlertIndex["downstream-app|prod"]
	s.indexMu.RUnlock()
	if stillIndexed {
		t.Fatal("eviction must clean bizAppAlertIndex, otherwise permanent false suppression")
	}
}

func TestAggregator_GroupByAndFlushReady(t *testing.T) {
	ag := NewAlertAggregator(30 * time.Second).
		WithGroupBy([]string{"alertname", "namespace"}).
		WithGroupWait(10 * time.Second)

	pa := &alert_models.ProcessedAlert{
		EnrichedAlert: alert_models.EnrichedAlert{
			Alert: alert_models.Alert{
				Labels:   map[string]string{"alertname": "HighCPU", "team": "t1"},
				StartsAt: time.Now(),
			},
			Namespace:    "prod",
			OwnerName:    "api",
			ResourceType: "Pod",
		},
	}
	if key := ag.GroupKey(pa); key != "HighCPU|prod" {
		t.Fatalf("groupBy key expected HighCPU|prod, got %s", key)
	}
	ag.Add(pa)

	// 组龄未达 groupWait：不通知（即使事件 StartsAt 很旧，组龄按创建墙钟算）
	if ready := ag.FlushReady(10 * time.Second); len(ready) != 0 {
		t.Fatalf("young group must be retained, got %d ready", len(ready))
	}
	// 组龄达标：通知并移除（回拨组创建时间模拟达龄）
	ag.mu.Lock()
	for _, g := range ag.groups {
		g.CreatedAt = time.Now().Add(-20 * time.Second)
	}
	ag.mu.Unlock()
	ready := ag.FlushReady(10 * time.Second)
	if len(ready) != 1 || len(ready[0].Alerts) != 1 {
		t.Fatalf("mature group should flush, got %d groups", len(ready))
	}
	if again := ag.FlushReady(0); len(again) != 0 {
		t.Fatal("flushed groups must be removed")
	}
}

func TestRouter_ImpactRoutingConfig(t *testing.T) {
	router := NewAlertRouter(&mockLogger{}, RoutingConfig{
		DefaultReceiver: "default",
		DefaultChannel:  "slack",
		TeamRouting:     map[string]string{"infra": "infra-oncall", "biz-a": "biz-a-oncall"},
		ImpactRouting: ImpactRoutingConfig{
			Enabled:                    true,
			MinOwnerSeverity:           "error",
			DefaultStakeholderChannel:  "dingtalk",
			StakeholderDefaultReceiver: "stakeholder-default",
			SeverityDowngrade:          map[string]string{"critical": "warning"},
			MaxHops:                    0, // 0=仅 direct：indirect 被排除
			ExcludeTeamSelf:            true,
		},
	})
	a := makeRuleAlert("fp", "Deployment", "kafka", "mw", "", "", "", "kafka", "critical")
	a.Labels["team"] = "infra"
	a.Stakeholders = []alert_models.StakeholderInfo{
		{Team: "infra", ImpactLevel: "direct", Reason: "self"},
		{Team: "biz-a", ImpactLevel: "direct", Reason: "depends on kafka"},
		{Team: "biz-b", ImpactLevel: "indirect", Reason: "two hops"},
	}
	res, err := router.Route(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.StakeholderNotices) != 1 {
		t.Fatalf("excludeTeamSelf drops infra, maxHops=0 drops indirect biz-b; only biz-a expected, got %d notices", len(res.StakeholderNotices))
	}
	for _, n := range res.StakeholderNotices {
		if n.Team == "infra" {
			t.Fatal("owner team must be excluded")
		}
		if n.Channel != "dingtalk" {
			t.Fatalf("stakeholder channel should follow config, got %s", n.Channel)
		}
		if n.Severity != "warning" {
			t.Fatalf("severity downgrade map critical→warning expected, got %s", n.Severity)
		}
	}
	if res.StakeholderNotices[0].Receiver != "biz-a-oncall" {
		t.Fatalf("team routing receiver expected, got %s", res.StakeholderNotices[0].Receiver)
	}

	// maxHops 语义：显式 1 保留 indirect；config 层缺省归一为 1（防 enricher 全 indirect 被静默过滤）
	router2 := NewAlertRouter(&mockLogger{}, RoutingConfig{
		ImpactRouting: ImpactRoutingConfig{Enabled: true, MinOwnerSeverity: "error", MaxHops: 1},
	})
	res2, _ := router2.Route(context.Background(), a)
	if len(res2.StakeholderNotices) != 3 {
		t.Fatalf("without excludeTeamSelf all 3 stakeholders expected, got %d", len(res2.StakeholderNotices))
	}

	// enabled=false：不产生 stakeholder 通知
	router3 := NewAlertRouter(&mockLogger{}, RoutingConfig{
		ImpactRouting: ImpactRoutingConfig{Enabled: false},
	})
	res3, _ := router3.Route(context.Background(), a)
	if len(res3.StakeholderNotices) != 0 {
		t.Fatal("disabled impactRouting must not produce notices")
	}
}

package alert

import (
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosis_models "gitee.com/tddh/mutong/models/diagnosis"
)

func makeRuleAlert(fp, kind, name, ns, node, ownerKind, ownerName, app, severity string) *alert_models.EnrichedAlert {
	return &alert_models.EnrichedAlert{
		Alert: alert_models.Alert{
			Fingerprint: fp,
			Status:      "firing",
			StartsAt:    time.Now(),
			Labels:      map[string]string{"alertname": kind + "Alert", "severity": severity},
		},
		ResourceType: kind,
		ResourceName: name,
		Namespace:    ns,
		NodeName:     node,
		OwnerKind:    ownerKind,
		OwnerName:    ownerName,
		EnrichTags:   map[string]string{"severity": severity},
		BusinessContext: alert_models.BusinessContext{
			AppName:   app,
			Namespace: ns,
		},
	}
}

func TestEvaluateInhibitionRules_SourceTargetMatch(t *testing.T) {
	source := makeRuleAlert("src", "Node", "node-1", "", "node-1", "", "", "", "critical")
	target := makeRuleAlert("tgt", "Pod", "pod-1", "prod", "node-1", "Deployment", "api", "api-app", "warning")
	rules := []InhibitionRule{{
		Name:          "node-suppress-pods",
		Source:        InhibitionSource{ResourceType: "Node", Severity: []string{"critical", "error"}},
		Target:        InhibitionTarget{ResourceType: "Pod"},
		TopologyScope: ScopeSameNode,
		TimeWindow:    300,
	}}
	m := evaluateInhibitionRules(target, []*alert_models.EnrichedAlert{source, target}, rules, 300)
	if m == nil {
		t.Fatal("expected rule match, got nil")
	}
	if m.RuleName != "node-suppress-pods" || m.SourceFingerprint != "src" {
		t.Fatalf("unexpected match: %+v", m)
	}
	if got := inhibitionReason(m); got != "rule: node-suppress-pods | scope: same_node" {
		t.Fatalf("unexpected reason: %s", got)
	}
}

func TestEvaluateInhibitionRules_SelfNeverSuppressed(t *testing.T) {
	a := makeRuleAlert("self", "Pod", "pod-1", "prod", "node-1", "", "", "app", "warning")
	rules := []InhibitionRule{{Name: "r", Target: InhibitionTarget{ResourceType: "Pod"}}}
	if m := evaluateInhibitionRules(a, []*alert_models.EnrichedAlert{a}, rules, 300); m != nil {
		t.Fatalf("alert must not suppress itself, got %+v", m)
	}
}

func TestEvaluateInhibitionRules_TimeWindow(t *testing.T) {
	source := makeRuleAlert("src", "Node", "node-1", "", "node-1", "", "", "", "critical")
	source.StartsAt = time.Now().Add(-10 * time.Minute)
	target := makeRuleAlert("tgt", "Pod", "pod-1", "prod", "node-1", "", "", "", "warning")
	rules := []InhibitionRule{{
		Name: "r", Source: InhibitionSource{ResourceType: "Node"},
		Target: InhibitionTarget{ResourceType: "Pod"}, TopologyScope: ScopeSameNode, TimeWindow: 300,
	}}
	if m := evaluateInhibitionRules(target, []*alert_models.EnrichedAlert{source}, rules, 300); m != nil {
		t.Fatal("source outside time window must not suppress")
	}
	rules[0].TimeWindow = 0 // 回落全局窗口
	if m := evaluateInhibitionRules(target, []*alert_models.EnrichedAlert{source}, rules, 3600); m == nil {
		t.Fatal("global window 3600s should cover 10min-old source")
	}
}

func TestEvaluateInhibitionRules_ResolvedSourceIgnored(t *testing.T) {
	source := makeRuleAlert("src", "Node", "node-1", "", "node-1", "", "", "", "critical")
	source.Status = "resolved"
	target := makeRuleAlert("tgt", "Pod", "pod-1", "prod", "node-1", "", "", "", "warning")
	rules := []InhibitionRule{{Name: "r", Source: InhibitionSource{ResourceType: "Node"}, Target: InhibitionTarget{ResourceType: "Pod"}, TopologyScope: ScopeSameNode}}
	if m := evaluateInhibitionRules(target, []*alert_models.EnrichedAlert{source}, rules, 300); m != nil {
		t.Fatal("resolved source must not suppress")
	}
}

func TestEvaluateInhibitionRules_LabelVariableExpansion(t *testing.T) {
	source := makeRuleAlert("src", "Deployment", "kafka", "middleware", "", "", "", "kafka-app", "critical")
	target := makeRuleAlert("tgt", "Pod", "consumer-1", "prod", "", "Deployment", "consumer", "consumer-app", "warning")
	target.Labels["depends_on"] = "kafka-app"
	rules := []InhibitionRule{{
		Name:   "kafka-suppress-consumer",
		Source: InhibitionSource{ResourceType: "Deployment"},
		Target: InhibitionTarget{AlertLabels: map[string]string{"depends_on": "${source.appName}"}},
	}}
	if m := evaluateInhibitionRules(target, []*alert_models.EnrichedAlert{source}, rules, 300); m == nil {
		t.Fatal("variable expansion should match depends_on=kafka-app")
	}
	target.Labels["depends_on"] = "other-app"
	if m := evaluateInhibitionRules(target, []*alert_models.EnrichedAlert{source}, rules, 300); m != nil {
		t.Fatal("mismatched label must not suppress")
	}
}

func TestEvaluateInhibitionRules_TopologyScopes(t *testing.T) {
	cases := []struct {
		name   string
		scope  string
		setup  func(src, tgt *alert_models.EnrichedAlert)
		expect bool
	}{
		{"same_node hit", ScopeSameNode, func(s, tg *alert_models.EnrichedAlert) { s.NodeName = "n1"; tg.NodeName = "n1" }, true},
		{"same_node miss", ScopeSameNode, func(s, tg *alert_models.EnrichedAlert) { s.NodeName = "n1"; tg.NodeName = "n2" }, false},
		{"same_owner sibling", ScopeSameOwner, func(s, tg *alert_models.EnrichedAlert) {
			s.OwnerKind, s.OwnerName = "Deployment", "api"
			tg.OwnerKind, tg.OwnerName = "Deployment", "api"
		}, true},
		{"same_owner controller itself", ScopeSameOwner, func(s, tg *alert_models.EnrichedAlert) {
			s.ResourceType, s.ResourceName = "Deployment", "api"
			tg.OwnerKind, tg.OwnerName = "Deployment", "api"
		}, true},
		{"same_owner miss", ScopeSameOwner, func(s, tg *alert_models.EnrichedAlert) {
			s.OwnerKind, s.OwnerName = "Deployment", "other"
			tg.OwnerKind, tg.OwnerName = "Deployment", "api"
		}, false},
		{"calls_app_downstream kafka→consumer", ScopeCallsAppDownstream, func(s, tg *alert_models.EnrichedAlert) {
			s.BusinessContext.AppName = "kafka"
			tg.BusinessCalls = &diagnosis_models.BusinessAppCalls{
				Downstreams: []diagnosis_models.BusinessAppRef{{AppName: "kafka"}},
			}
		}, true},
		{"calls_app_upstream hit", ScopeCallsAppUpstream, func(s, tg *alert_models.EnrichedAlert) {
			s.BusinessContext.AppName = "gateway"
			tg.BusinessCalls = &diagnosis_models.BusinessAppCalls{
				Upstreams: []diagnosis_models.BusinessAppRef{{AppName: "gateway"}},
			}
		}, true},
		{"calls_app_upstream miss", ScopeCallsAppUpstream, func(s, tg *alert_models.EnrichedAlert) {
			s.BusinessContext.AppName = "gateway"
			tg.BusinessCalls = &diagnosis_models.BusinessAppCalls{
				Downstreams: []diagnosis_models.BusinessAppRef{{AppName: "gateway"}},
			}
		}, false},
		{"unknown scope rejects", "bogus_scope", func(s, tg *alert_models.EnrichedAlert) {}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := makeRuleAlert("src", "Pod", "s", "prod", "", "", "", "", "critical")
			tgt := makeRuleAlert("tgt", "Pod", "t", "prod", "", "", "", "", "warning")
			tc.setup(src, tgt)
			rules := []InhibitionRule{{Name: "r", TopologyScope: tc.scope}}
			m := evaluateInhibitionRules(tgt, []*alert_models.EnrichedAlert{src}, rules, 300)
			if (m != nil) != tc.expect {
				t.Fatalf("scope %s: expect match=%v, got %+v", tc.scope, tc.expect, m)
			}
		})
	}
}

func TestEvaluateInhibitionRules_FirstMatchWins(t *testing.T) {
	src := makeRuleAlert("src", "Node", "n1", "", "n1", "", "", "", "critical")
	tgt := makeRuleAlert("tgt", "Pod", "p1", "prod", "n1", "", "", "", "warning")
	rules := []InhibitionRule{
		{Name: "first", Source: InhibitionSource{ResourceType: "Node"}, Target: InhibitionTarget{ResourceType: "Pod"}, TopologyScope: ScopeSameNode},
		{Name: "second", Source: InhibitionSource{ResourceType: "Node"}, Target: InhibitionTarget{ResourceType: "Pod"}, TopologyScope: ScopeSameNode},
	}
	m := evaluateInhibitionRules(tgt, []*alert_models.EnrichedAlert{src}, rules, 300)
	if m == nil || m.RuleName != "first" {
		t.Fatalf("first match wins, got %+v", m)
	}
}

func TestEvaluateInhibitionRules_ServiceTypeCondition(t *testing.T) {
	src := makeRuleAlert("src", "Deployment", "kafka", "mw", "", "", "", "kafka", "critical")
	src.BusinessContext.ServiceType = "middleware"
	tgt := makeRuleAlert("tgt", "Pod", "c1", "prod", "", "", "", "consumer", "warning")
	rules := []InhibitionRule{{Name: "r", Source: InhibitionSource{ServiceType: "middleware"}}}
	if m := evaluateInhibitionRules(tgt, []*alert_models.EnrichedAlert{src}, rules, 300); m == nil {
		t.Fatal("middleware serviceType should match")
	}
	rules[0].Source.ServiceType = "database"
	if m := evaluateInhibitionRules(tgt, []*alert_models.EnrichedAlert{src}, rules, 300); m != nil {
		t.Fatal("database serviceType must not match middleware source")
	}
}

func TestEvaluateInhibitionRules_EmptyExpansionNoFalseMatch(t *testing.T) {
	src := makeRuleAlert("src", "Node", "n1", "", "n1", "", "", "", "critical")
	tgt := makeRuleAlert("tgt", "Pod", "p1", "prod", "n1", "", "", "", "warning")
	// 目标缺 depends_on 标签，未知变量展开为空：不得 ""=="" 误命中
	rules := []InhibitionRule{{
		Name:   "r",
		Target: InhibitionTarget{AlertLabels: map[string]string{"depends_on": "${source.unknownField}"}},
	}}
	if m := evaluateInhibitionRules(tgt, []*alert_models.EnrichedAlert{src}, rules, 300); m != nil {
		t.Fatal("empty expansion must not match missing target label")
	}
}

package config

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestAlertRoutingConfig_ExampleParses 确保 example 中的 inhibition/impactRouting/aggregation
// 段被结构体真实接收（此前这些键被 yaml.Unmarshal 静默丢弃）
func TestAlertRoutingConfig_ExampleParses(t *testing.T) {
	data, err := os.ReadFile("../configs/config.alert.yaml.example")
	if err != nil {
		t.Fatal(err)
	}
	var c Config
	if err := yaml.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}

	ir := c.Alert.Routing.ImpactRouting
	if ir.MinOwnerSeverity != "error" {
		t.Fatalf("minOwnerSeverity expected error, got %q", ir.MinOwnerSeverity)
	}
	if ir.DefaultStakeholderChannel != "slack" {
		t.Fatalf("defaultStakeholderChannel expected slack, got %q", ir.DefaultStakeholderChannel)
	}
	if ir.StakeholderRepeatInterval != 1800 {
		t.Fatalf("stakeholderRepeatInterval expected 1800, got %d", ir.StakeholderRepeatInterval)
	}
	if ir.StakeholderSeverityDowngrade["critical"] != "error" {
		t.Fatalf("severityDowngrade critical→error expected, got %v", ir.StakeholderSeverityDowngrade)
	}
	if ir.MaxStakeholderHops == nil || *ir.MaxStakeholderHops != 1 || !ir.ExcludeTeamSelf {
		t.Fatalf("maxHops/excludeTeamSelf not parsed: %+v", ir)
	}

	agg := c.Alert.Routing.Aggregation
	if !agg.Enabled {
		t.Fatal("aggregation.enabled should parse as true from example")
	}
	if len(agg.GroupBy) != 2 || agg.GroupBy[0] != "alertname" || agg.GroupBy[1] != "namespace" {
		t.Fatalf("groupBy not parsed: %v", agg.GroupBy)
	}
	if agg.GroupWait != "10s" || agg.GroupInterval != "30s" {
		t.Fatalf("groupWait/groupInterval not parsed: %+v", agg)
	}

	exc := c.Alert.Routing.Inhibition.Exceptions
	if len(exc.Severity) != 1 || exc.Severity[0] != "critical" {
		t.Fatalf("inhibition.exceptions.severity not parsed: %v", exc.Severity)
	}
	if len(exc.Criticality) != 1 || exc.Criticality[0] != "P0" {
		t.Fatalf("inhibition.exceptions.criticality not parsed: %v", exc.Criticality)
	}
}

func TestConvertInhibitionRules(t *testing.T) {
	rules := convertInhibitionRules([]AlertInhibitionRule{{
		Name:          "node-suppress-pods",
		Source:        AlertInhibitionSource{ResourceType: "Node", Severity: []string{"critical"}},
		Target:        AlertInhibitionTarget{ResourceType: "Pod", AlertLabels: map[string]string{"depends_on": "${source.appName}"}},
		TopologyScope: "same_node",
		TimeWindow:    600,
	}})
	if len(rules) != 1 {
		t.Fatalf("expected 1 rule, got %d", len(rules))
	}
	r := rules[0]
	if r.Name != "node-suppress-pods" || r.TopologyScope != "same_node" || r.TimeWindow != 600 {
		t.Fatalf("rule fields lost in conversion: %+v", r)
	}
	if r.Source.ResourceType != "Node" || r.Target.AlertLabels["depends_on"] != "${source.appName}" {
		t.Fatalf("source/target lost in conversion: %+v", r)
	}
	if convertInhibitionRules(nil) != nil {
		t.Fatal("nil rules should convert to nil")
	}
}

func TestMergeStringLists(t *testing.T) {
	got := mergeStringLists([]string{"critical", "error"}, []string{"error", "P0"})
	if len(got) != 3 {
		t.Fatalf("dedup merge expected 3 items, got %v", got)
	}
}

func TestBuildAlertAggregator_DurationFallback(t *testing.T) {
	if ag := buildAlertAggregator(AlertAggregation{Enabled: false}); ag != nil {
		t.Fatal("disabled aggregation must not construct aggregator")
	}
	ag := buildAlertAggregator(AlertAggregation{Enabled: true, GroupWait: "bad", GroupInterval: ""})
	if ag == nil {
		t.Fatal("enabled aggregator should be constructed with duration defaults")
	}
	ag2 := buildAlertAggregator(AlertAggregation{Enabled: true, GroupWait: "5s", GroupInterval: "1m", GroupBy: []string{"alertname"}})
	if ag2 == nil {
		t.Fatal("valid durations should construct aggregator")
	}
}

func TestConvertInhibitionRules_EmptyRuleSkipped(t *testing.T) {
	rules := convertInhibitionRules([]AlertInhibitionRule{
		{Name: "match-all-bogus"}, // 无任何条件：会抑制一切，必须跳过
		{Name: "valid", Source: AlertInhibitionSource{ResourceType: "Node"}},
	})
	if len(rules) != 1 || rules[0].Name != "valid" {
		t.Fatalf("empty rule must be skipped, got %+v", rules)
	}
}

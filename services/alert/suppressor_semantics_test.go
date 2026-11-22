package alert

import (
	"context"
	"testing"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
)

func semAlert(fp, kind, name, ns, node string, path []string) *alert_models.EnrichedAlert {
	return &alert_models.EnrichedAlert{
		Alert: alert_models.Alert{
			Status:      "firing",
			Fingerprint: fp,
			Labels:      map[string]string{"alertname": kind + "Alert"},
			StartsAt:    time.Now(),
		},
		ResourceType: kind,
		ResourceName: name,
		Namespace:    ns,
		NodeName:     node,
		TopologyPath: path,
	}
}

func newSemSuppressor(t *testing.T, rules []InhibitionRule) *AlertSuppressor {
	t.Helper()
	s, err := NewAlertSuppressor(&mockLogger{}, &mockGraphDBForSuppressor{}, rules, SuppressionConfig{})
	if err != nil {
		t.Fatalf("new suppressor: %v", err)
	}
	return s.(*AlertSuppressor)
}

// 方案2：同节点兄弟 Pod 告警不得互相抑制（Node 父告警只认 Node 自身）。
func TestSiblingPodsNotSuppressed(t *testing.T) {
	s := newSemSuppressor(t, nil)
	ctx := context.Background()
	path := []string{"Node:node-1", "Pod:pay-abc", "Deployment:pay"}
	sibling := semAlert("fp-abc", "Pod", "pay-abc", "default", "node-1", path)
	if r, _ := s.CheckSuppression(ctx, sibling); r.IsSuppressed {
		t.Fatalf("sibling source should not be suppressed: %s", r.SuppressionReason)
	}
	target := semAlert("fp-def", "Pod", "pay-def", "default", "node-1",
		[]string{"Node:node-1", "Pod:pay-def", "Deployment:pay"})
	r, _ := s.CheckSuppression(ctx, target)
	if r.IsSuppressed {
		t.Errorf("sibling pod must not suppress another sibling pod, got: %s", r.SuppressionReason)
	}
}

// 方案2：Node 自身告警仍抑制其上 Pod（合法抑制保留）。
func TestNodeAlertSuppressesPod(t *testing.T) {
	s := newSemSuppressor(t, nil)
	ctx := context.Background()
	node := semAlert("fp-node", "Node", "node-1", "", "node-1", []string{"Node:node-1"})
	s.CheckSuppression(ctx, node)
	pod := semAlert("fp-pod", "Pod", "pay-def", "default", "node-1",
		[]string{"Node:node-1", "Pod:pay-def", "Deployment:pay"})
	r, _ := s.CheckSuppression(ctx, pod)
	if !r.IsSuppressed {
		t.Error("Node alert should suppress its pod alert")
	}
}

// 方案2：Owner（Deployment）告警抑制其 Pod（修复 maxDepth=len-1 砍尾导致的 Owner 漏压）。
func TestOwnerAlertSuppressesPod(t *testing.T) {
	s := newSemSuppressor(t, nil)
	ctx := context.Background()
	owner := semAlert("fp-dep", "Deployment", "pay", "default", "", []string{"Deployment:pay"})
	s.CheckSuppression(ctx, owner)
	pod := semAlert("fp-pod", "Pod", "pay-def", "default", "",
		[]string{"Pod:pay-def", "Deployment:pay"})
	r, _ := s.CheckSuppression(ctx, pod)
	if !r.IsSuppressed {
		t.Error("Deployment (owner) alert should suppress its pod alert (owner-exclusion fix)")
	}
}

// 方案3：声明式 same_owner 跨 ns 同名 owner 不得互相抑制；同 ns 可以。
func TestSameOwnerCrossNamespace(t *testing.T) {
	rules := []InhibitionRule{{
		Name:          "same-owner",
		Source:        InhibitionSource{ResourceType: "Pod"},
		Target:        InhibitionTarget{ResourceType: "Pod"},
		TopologyScope: ScopeSameOwner,
	}}
	ctx := context.Background()

	mk := func(fp, ns string) *alert_models.EnrichedAlert {
		a := semAlert(fp, "Pod", "api-"+fp, ns, "", nil) // TopologyPath 空，隔离拓扑抑制，单测声明式
		a.OwnerKind, a.OwnerName = "Deployment", "api"
		return a
	}

	s := newSemSuppressor(t, rules)
	s.CheckSuppression(ctx, mk("src", "ns-a"))
	cross := mk("tgt", "ns-b")
	if r, _ := s.CheckSuppression(ctx, cross); r.IsSuppressed {
		t.Errorf("cross-namespace same-name owner must not suppress, got: %s", r.SuppressionReason)
	}

	s2 := newSemSuppressor(t, rules)
	s2.CheckSuppression(ctx, mk("src", "ns-a"))
	same := mk("tgt", "ns-a")
	if r, _ := s2.CheckSuppression(ctx, same); !r.IsSuppressed {
		t.Error("same-namespace same owner should suppress")
	}
}

// 方案4：长燃根因（StartsAt 很旧但持续重发 LastReceivedAt 新鲜）仍抑制衍生告警。
func TestLongBurningSourceStillSuppresses(t *testing.T) {
	s := newSemSuppressor(t, nil)
	ctx := context.Background()
	node := semAlert("fp-node", "Node", "node-1", "", "node-1", []string{"Node:node-1"})
	node.StartsAt = time.Now().Add(-2 * time.Hour) // firing 已 2 小时
	s.CheckSuppression(ctx, node)                  // 登记刷新 LastReceivedAt=now
	pod := semAlert("fp-pod", "Pod", "pay-def", "default", "node-1",
		[]string{"Node:node-1", "Pod:pay-def", "Deployment:pay"})
	r, _ := s.CheckSuppression(ctx, pod)
	if !r.IsSuppressed {
		t.Error("long-burning source (fresh LastReceivedAt) must keep suppressing derivatives")
	}
}

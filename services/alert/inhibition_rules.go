package alert

import (
	"fmt"
	"strings"
	"time"

	alert_models "gitee.com/tddh/mutong/models/alert"
	diagnosis_models "gitee.com/tddh/mutong/models/diagnosis"
)

// InhibitionRule 声明式抑制规则（服务层表示，由 config 层转换注入）。
// 评估语义：source 条件全部满足 + target 条件全部满足 + topologyScope 约束成立
// → 抑制 target 告警。多条规则按声明顺序评估，first match wins。
type InhibitionRule struct {
	Name          string
	Source        InhibitionSource
	Target        InhibitionTarget
	TopologyScope string
	TimeWindow    int // 秒；<=0 时回落抑制器全局 TimeWindowSeconds
}

// InhibitionSource 抑制源（根因告警）匹配条件，零值字段表示不约束
type InhibitionSource struct {
	ResourceType string
	ServiceType  string
	Severity     []string
}

// InhibitionTarget 被抑制方匹配条件，AlertLabels 值支持 ${source.xxx} 变量
type InhibitionTarget struct {
	ResourceType string
	AlertLabels  map[string]string
}

// 拓扑作用域枚举（对应 NebulaGraph 边语义，由 enricher 物化到告警字段）
const (
	ScopeSameNode           = "same_node"            // 同 Node（RunsOn）
	ScopeSameOwner          = "same_owner"           // 同控制器（OwnedBy）
	ScopeCallsAppUpstream   = "calls_app_upstream"   // source 是 target 的业务上游（CallsApp 入向）
	ScopeCallsAppDownstream = "calls_app_downstream" // source 是 target 的业务下游（CallsApp 出向）
)

// inhibitionMatch 单条规则命中结果
type inhibitionMatch struct {
	RuleName          string
	SourceFingerprint string
	Scope             string
}

// evaluateInhibitionRules 在活跃告警中寻找能抑制 target 的 source。
// active 由调用方在 activeMu 保护下快照传入；target 自身已被登记，按指纹跳过。
func evaluateInhibitionRules(target *alert_models.EnrichedAlert, active []*alert_models.EnrichedAlert, rules []InhibitionRule, defaultWindowSec int) *inhibitionMatch {
	if target == nil || len(rules) == 0 || len(active) == 0 {
		return nil
	}
	now := time.Now()
	for _, rule := range rules {
		window := rule.TimeWindow
		if window <= 0 {
			window = defaultWindowSec
		}
		cutoff := now.Add(-time.Duration(window) * time.Second)
		for _, src := range active {
			if src.Fingerprint == target.Fingerprint || src.Status != "firing" {
				continue
			}
			// 源新鲜度按 LastReceivedAt（最近收到 firing）判定，长燃根因持续重发就持续抑制
			if livenessTime(src).Before(cutoff) {
				continue
			}
			if !matchInhibitionSource(src, rule.Source) {
				continue
			}
			if !matchInhibitionTarget(target, src, rule.Target) {
				continue
			}
			if !matchTopologyScope(target, src, rule.TopologyScope) {
				continue
			}
			return &inhibitionMatch{
				RuleName:          rule.Name,
				SourceFingerprint: src.Fingerprint,
				Scope:             rule.TopologyScope,
			}
		}
	}
	return nil
}

func matchInhibitionSource(a *alert_models.EnrichedAlert, cond InhibitionSource) bool {
	if cond.ResourceType != "" && a.ResourceType != cond.ResourceType {
		return false
	}
	if cond.ServiceType != "" && a.BusinessContext.ServiceType != cond.ServiceType {
		return false
	}
	if len(cond.Severity) > 0 {
		sev := a.EnrichTags["severity"]
		if sev == "" {
			sev = a.Labels["severity"]
		}
		if !containsString(cond.Severity, sev) {
			return false
		}
	}
	return true
}

func matchInhibitionTarget(target, src *alert_models.EnrichedAlert, cond InhibitionTarget) bool {
	if cond.ResourceType != "" && target.ResourceType != cond.ResourceType {
		return false
	}
	for k, v := range cond.AlertLabels {
		expected := expandSourceVars(v, src)
		// 变量展开为空（未知变量/源缺字段）不得与目标缺标签的 "" 误匹配；
		// 规则显式配置的空值按字面比较
		if strings.Contains(v, "${source.") && expected == "" {
			return false
		}
		if target.Labels[k] != expected {
			return false
		}
	}
	return true
}

// expandSourceVars 展开 ${source.xxx} 变量。支持 appName/namespace/resourceName/
// resourceType/team/alertname/nodeName，未知变量展开为空串（与手册语义一致）。
func expandSourceVars(v string, src *alert_models.EnrichedAlert) string {
	if !strings.Contains(v, "${source.") {
		return v
	}
	replacer := strings.NewReplacer(
		"${source.appName}", src.BusinessContext.AppName,
		"${source.namespace}", src.Namespace,
		"${source.resourceName}", src.ResourceName,
		"${source.resourceType}", src.ResourceType,
		"${source.team}", src.BusinessContext.Team,
		"${source.alertname}", src.Labels["alertname"],
		"${source.nodeName}", src.NodeName,
	)
	return replacer.Replace(v)
}

func matchTopologyScope(target, src *alert_models.EnrichedAlert, scope string) bool {
	switch scope {
	case "":
		return true
	case ScopeSameNode:
		node := target.NodeName
		if node == "" {
			return false
		}
		return src.NodeName == node || (src.ResourceType == "Node" && src.ResourceName == node)
	case ScopeSameOwner:
		if target.OwnerKind == "" || target.OwnerName == "" {
			return false
		}
		// 控制器是 namespace 级资源，同 owner 必同 ns；跨 ns 同名 owner 不得互相抑制
		if src.Namespace != target.Namespace {
			return false
		}
		if src.OwnerKind == target.OwnerKind && src.OwnerName == target.OwnerName {
			return true
		}
		return src.ResourceType == target.OwnerKind && src.ResourceName == target.OwnerName
	case ScopeCallsAppUpstream:
		return businessCallsContain(target.BusinessCalls, src, true)
	case ScopeCallsAppDownstream:
		return businessCallsContain(target.BusinessCalls, src, false)
	default:
		return false
	}
}

func businessCallsContain(calls *diagnosis_models.BusinessAppCalls, src *alert_models.EnrichedAlert, upstream bool) bool {
	if calls == nil || src.BusinessContext.AppName == "" {
		return false
	}
	refs := calls.Downstreams
	if upstream {
		refs = calls.Upstreams
	}
	for _, ref := range refs {
		if ref.AppName != src.BusinessContext.AppName {
			continue
		}
		// 按应用实例 (name, ns) 匹配源应用，避免跨 ns 同名应用误抑制；
		// 跨 ns 的真实调用（ref.ns 与源应用 ns 一致）仍可抑制。ref.Namespace 缺失时回退仅按名字。
		if ref.Namespace == "" || ref.Namespace == src.BusinessContext.Namespace {
			return true
		}
	}
	return false
}

func containsString(list []string, v string) bool {
	for _, item := range list {
		if item == v {
			return true
		}
	}
	return false
}

// inhibitionReason 生成审计友好的抑制原因（手册 §5.4 格式）
func inhibitionReason(m *inhibitionMatch) string {
	if m.Scope == "" {
		return fmt.Sprintf("rule: %s", m.RuleName)
	}
	return fmt.Sprintf("rule: %s | scope: %s", m.RuleName, m.Scope)
}

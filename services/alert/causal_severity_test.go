package alert

import (
	"testing"

	alert_models "gitee.com/tddh/mutong/models/alert"
	"gitee.com/tddh/mutong/models/diagnosis"
)

func causalAlert(fp, app, ns, severity string) *alert_models.EnrichedAlert {
	return &alert_models.EnrichedAlert{
		Alert: alert_models.Alert{
			Fingerprint: fp,
			Status:      "firing",
			Labels:      map[string]string{"severity": severity},
		},
		ResourceType:    "Pod",
		ResourceName:    app + "-pod",
		Namespace:       ns,
		EnrichTags:      map[string]string{"severity": severity},
		BusinessContext: alert_models.BusinessContext{AppName: app, Namespace: ns},
	}
}

// S3：下游 warning 不压上游 error
func TestCausalSeverity_DownstreamWarningNotSuppressUpstreamError(t *testing.T) {
	src := causalAlert("fp-down", "kafka", "ecommerce", "warning")
	target := causalAlert("fp-up", "order-service", "ecommerce", "error")
	target.BusinessCalls = &diagnosis.BusinessAppCalls{
		Downstreams: []diagnosis.BusinessAppRef{{AppName: "kafka", Namespace: "ecommerce"}},
	}
	s := &AlertSuppressor{
		activeAlerts:     map[string]*alert_models.EnrichedAlert{"fp-down": src},
		bizAppAlertIndex: map[string]map[string]struct{}{"kafka|ecommerce": {"fp-down": {}}},
	}
	if suppressed, _ := s.checkCausalSuppression(target); suppressed {
		t.Error("下游 warning 不应压上游 error")
	}
}

// S3：下游 error 压上游 error（正常因果抑制保留）
func TestCausalSeverity_DownstreamErrorSuppressesUpstreamError(t *testing.T) {
	src := causalAlert("fp-down", "kafka", "ecommerce", "error")
	target := causalAlert("fp-up", "order-service", "ecommerce", "error")
	target.BusinessCalls = &diagnosis.BusinessAppCalls{
		Downstreams: []diagnosis.BusinessAppRef{{AppName: "kafka", Namespace: "ecommerce"}},
	}
	s := &AlertSuppressor{
		activeAlerts:     map[string]*alert_models.EnrichedAlert{"fp-down": src},
		bizAppAlertIndex: map[string]map[string]struct{}{"kafka|ecommerce": {"fp-down": {}}},
	}
	if suppressed, _ := s.checkCausalSuppression(target); !suppressed {
		t.Error("下游 error 应压上游 error")
	}
}

// S3：下游 info 不压上游 critical
func TestCausalSeverity_DownstreamInfoNotSuppressCritical(t *testing.T) {
	src := causalAlert("fp-down", "kafka", "ecommerce", "info")
	target := causalAlert("fp-up", "order-service", "ecommerce", "critical")
	target.BusinessCalls = &diagnosis.BusinessAppCalls{
		Downstreams: []diagnosis.BusinessAppRef{{AppName: "kafka", Namespace: "ecommerce"}},
	}
	s := &AlertSuppressor{
		activeAlerts:     map[string]*alert_models.EnrichedAlert{"fp-down": src},
		bizAppAlertIndex: map[string]map[string]struct{}{"kafka|ecommerce": {"fp-down": {}}},
	}
	if suppressed, _ := s.checkCausalSuppression(target); suppressed {
		t.Error("下游 info 不应压上游 critical")
	}
}

// S3：下游 warning 压上游 warning（同级低级别仍可抑制）
func TestCausalSeverity_WarningSuppressesWarning(t *testing.T) {
	src := causalAlert("fp-down", "kafka", "ecommerce", "warning")
	target := causalAlert("fp-up", "order-service", "ecommerce", "warning")
	target.BusinessCalls = &diagnosis.BusinessAppCalls{
		Downstreams: []diagnosis.BusinessAppRef{{AppName: "kafka", Namespace: "ecommerce"}},
	}
	s := &AlertSuppressor{
		activeAlerts:     map[string]*alert_models.EnrichedAlert{"fp-down": src},
		bizAppAlertIndex: map[string]map[string]struct{}{"kafka|ecommerce": {"fp-down": {}}},
	}
	if suppressed, _ := s.checkCausalSuppression(target); !suppressed {
		t.Error("下游 warning 应压上游 warning")
	}
}
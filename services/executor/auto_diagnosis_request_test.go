package executor

import (
	"testing"

	alert_models "gitee.com/tddh/mutong/models/alert"
)

// F6：告警字段必须一一映射进诊断请求，Resource 是资源名而不是 Kind。
func TestBuildDiagnosisRequestFields(t *testing.T) {
	alert := &alert_models.ProcessedAlert{
		EnrichedAlert: alert_models.EnrichedAlert{
			Alert: alert_models.Alert{
				Status:      "firing",
				Labels:      map[string]string{"alertname": "KubePodCrashLooping"},
				Fingerprint: "fp-123",
			},
			ResourceType: "Pod",
			ResourceName: "nats-0",
			Namespace:    "runai-backend",
		},
		Routing: alert_models.RoutingResult{Severity: "critical"},
	}

	req := buildDiagnosisRequest(alert)

	if req.Fingerprint != "fp-123" {
		t.Errorf("Fingerprint = %q", req.Fingerprint)
	}
	if req.ResourceKind != "Pod" {
		t.Errorf("ResourceKind = %q, want Pod", req.ResourceKind)
	}
	if req.ResourceName != "nats-0" {
		t.Errorf("ResourceName = %q, want nats-0", req.ResourceName)
	}
	if req.Resource != "nats-0" {
		t.Errorf("Resource = %q, want resource name nats-0", req.Resource)
	}
	if req.Namespace != "runai-backend" {
		t.Errorf("Namespace = %q", req.Namespace)
	}
	if req.AlertName != "KubePodCrashLooping" {
		t.Errorf("AlertName = %q", req.AlertName)
	}
	if req.Severity != "critical" {
		t.Errorf("Severity = %q", req.Severity)
	}
}

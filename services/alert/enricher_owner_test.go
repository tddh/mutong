package alert

import (
	"context"
	"strings"
	"testing"

	nebula "github.com/vesoft-inc/nebula-go/v3"

	alert_models "gitee.com/tddh/mutong/models/alert"
)

// S2：owner 查询必须两跳上溯（Pod→RS→Deployment），单跳会让 Deployment 父告警压不住 Pod。
// 图桩断言查询形态；真实图行为在 e2e 验证（Task 4）。
func TestEnrichFromPod_OwnerQueryTwoHop(t *testing.T) {
	var captured string
	db := &queryCapturingGraphDB{capture: &captured}
	e := &AlertEnricher{logger: &mockLogger{}, graphDB: db}
	enriched := &alert_models.EnrichedAlert{}
	labels := alert_models.AlertLabels{ResourceKind: "Pod", Pod: "p", Namespace: "default"}
	_ = e.enrichFromPod(context.Background(), enriched, labels)
	if !strings.Contains(captured, "OwnedBy*1..2") {
		t.Errorf("owner 查询应两跳上溯 OwnedBy*1..2，got: %s", captured)
	}
	if !strings.Contains(captured, "is_deleted:false") {
		t.Error("owner 查询应过滤已删顶点")
	}
}

type queryCapturingGraphDB struct {
	capture *string
}

func (q *queryCapturingGraphDB) Execute(query string) (*nebula.ResultSet, error) {
	return nil, nil
}

func (q *queryCapturingGraphDB) ExecuteAndCheck(query string) (*nebula.ResultSet, error) {
	*q.capture = query
	return nil, nil
}
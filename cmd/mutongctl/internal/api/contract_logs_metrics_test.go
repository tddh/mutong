package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/controllers"
	"gitee.com/tddh/mutong/interfaces"
	"gitee.com/tddh/mutong/services/auth"
)

// contractLogQuerier records the parameters the real LogController passes down.
type contractLogQuerier struct {
	podNS, podName, podContainer string
	podSince, podTail            int
	searchQuery, searchNS        string
	searchSince, searchMax       int
	levelNS                      string
	levelSince                   int
	entries                      []interfaces.LogEntry
}

func (s *contractLogQuerier) GetPodLogs(_ context.Context, namespace, podName, container string, sinceMinutes, tail int) ([]interfaces.LogEntry, error) {
	s.podNS, s.podName, s.podContainer = namespace, podName, container
	s.podSince, s.podTail = sinceMinutes, tail
	return s.entries, nil
}

func (s *contractLogQuerier) SearchLogs(_ context.Context, query, namespace string, sinceMinutes, maxResults int) ([]interfaces.LogEntry, error) {
	s.searchQuery, s.searchNS = query, namespace
	s.searchSince, s.searchMax = sinceMinutes, maxResults
	return s.entries, nil
}

func (s *contractLogQuerier) GetErrorLogs(_ context.Context, namespace string, sinceMinutes int) ([]interfaces.LogEntry, error) {
	s.levelNS, s.levelSince = namespace, sinceMinutes
	return s.entries, nil
}

func (s *contractLogQuerier) GetWarnLogs(_ context.Context, namespace string, sinceMinutes int) ([]interfaces.LogEntry, error) {
	s.levelNS, s.levelSince = namespace, sinceMinutes
	return s.entries, nil
}

func (s *contractLogQuerier) GetInfoLogs(_ context.Context, namespace string, sinceMinutes int) ([]interfaces.LogEntry, error) {
	s.levelNS, s.levelSince = namespace, sinceMinutes
	return s.entries, nil
}

// contractMetricsQuerier records parameters for the real MonitoringController.
type contractMetricsQuerier struct {
	nodeName       string
	podNS, podName string
	expr           string
	catalog        []interfaces.MetricCatalogEntry
	points         []interfaces.MetricDataPoint
}

func (s *contractMetricsQuerier) GetNodeMetrics(_ context.Context, nodeName string) ([]interfaces.MetricDataPoint, error) {
	s.nodeName = nodeName
	return s.points, nil
}

func (s *contractMetricsQuerier) GetPodMetrics(_ context.Context, namespace, podName string) ([]interfaces.MetricDataPoint, error) {
	s.podNS, s.podName = namespace, podName
	return s.points, nil
}

func (s *contractMetricsQuerier) GetDeploymentMetrics(_ context.Context, _, _ string) ([]interfaces.MetricDataPoint, error) {
	return s.points, nil
}

func (s *contractMetricsQuerier) GetStatefulSetMetrics(_ context.Context, _, _ string) ([]interfaces.MetricDataPoint, error) {
	return s.points, nil
}

func (s *contractMetricsQuerier) GetDaemonSetMetrics(_ context.Context, _, _ string) ([]interfaces.MetricDataPoint, error) {
	return s.points, nil
}

func (s *contractMetricsQuerier) GetServiceMetrics(_ context.Context, _, _ string) ([]interfaces.MetricDataPoint, error) {
	return s.points, nil
}

func (s *contractMetricsQuerier) GetPVCMetrics(_ context.Context, _, _ string) ([]interfaces.MetricDataPoint, error) {
	return s.points, nil
}

func (s *contractMetricsQuerier) QueryResourceMetrics(_ context.Context, kind, namespace, name string) ([]interfaces.MetricDataPoint, error) {
	// 控制器已统一走通用查询；按 kind 分发到与原 per-kind 方法相同的记录字段，契约断言不变。
	switch kind {
	case "Node":
		s.nodeName = name
	case "Pod":
		s.podNS, s.podName = namespace, name
	}
	return s.points, nil
}

func (s *contractMetricsQuerier) QueryMetricTimeseries(_ context.Context, expr string, _, _, _ int64) ([]interfaces.TimeSeriesDataPoint, error) {
	s.expr = expr
	return nil, nil
}

func (s *contractMetricsQuerier) GetMetricCatalog(_ context.Context, _, _ bool) ([]interfaces.MetricCatalogEntry, error) {
	return s.catalog, nil
}

func (s *contractMetricsQuerier) CheckHealth(_ context.Context) error { return nil }

func newContractServer(t *testing.T, logs *contractLogQuerier, metrics *contractMetricsQuerier) *httptest.Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("role", "admin")
		c.Set("user_id", uint(1))
		c.Set("user_uuid", "test")
	})
	controllers.NewLogController(zap.NewNop(), logs).RegisterRoutes(engine)
	controllers.NewMonitoringController(zap.NewNop(), metrics, "", "", "").RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

// enforceRBAC 打开 RBAC 强制模式（timeseries admin 门禁依赖），测试结束还原。
func enforceRBAC(t *testing.T) {
	t.Helper()
	prev := auth.GetRBACMode()
	auth.SetRBACMode(auth.RBACEnforce)
	t.Cleanup(func() { auth.SetRBACMode(prev) })
}

// 契约：search 的参数名是 query（不是 q），since=1h 必须换算为 60 分钟。
func TestContractLogsSearchQueryAndSince(t *testing.T) {
	logs := &contractLogQuerier{entries: []interfaces.LogEntry{
		{Timestamp: "2026-01-01T00:00:00Z", Level: "error", Message: "boom", Pod: "api", Namespace: "prod", Container: "api"},
	}}
	srv := newContractServer(t, logs, &contractMetricsQuerier{})

	entries, err := NewLogsAPI(client.NewClient(srv.URL, "token", "test")).SearchLogs("boom", "prod", "1h", 100)
	if err != nil {
		t.Fatalf("SearchLogs against real controller: %v", err)
	}
	if logs.searchQuery != "boom" {
		t.Errorf("server received query=%q, want boom (param must be query, not q)", logs.searchQuery)
	}
	if logs.searchSince != 60 {
		t.Errorf("server received since=%d minutes, want 60 (1h)", logs.searchSince)
	}
	if logs.searchNS != "prod" || logs.searchMax != 100 {
		t.Errorf("server received ns=%q max=%d, want prod/100", logs.searchNS, logs.searchMax)
	}
	if len(entries) != 1 || entries[0].Message != "boom" || entries[0].Namespace != "prod" {
		t.Errorf("entries not decoded from real controller payload: %+v", entries)
	}
}

// 契约：pod logs 需要 namespace+name；container/since/tail 透传，since 换算分钟。
func TestContractLogsPodParams(t *testing.T) {
	logs := &contractLogQuerier{}
	srv := newContractServer(t, logs, &contractMetricsQuerier{})

	if _, err := NewLogsAPI(client.NewClient(srv.URL, "token", "test")).GetPodLogs("nginx", "default", "sidecar", "2h", 200); err != nil {
		t.Fatalf("GetPodLogs against real controller: %v", err)
	}
	if logs.podNS != "default" || logs.podName != "nginx" || logs.podContainer != "sidecar" {
		t.Errorf("server received ns=%q name=%q container=%q", logs.podNS, logs.podName, logs.podContainer)
	}
	if logs.podSince != 120 || logs.podTail != 200 {
		t.Errorf("server received since=%d tail=%d, want 120/200", logs.podSince, logs.podTail)
	}
}

// 契约：pod logs 缺 namespace 时服务端返回 400，CLI 报错而不是静默成功。
func TestContractLogsPodMissingNamespace(t *testing.T) {
	srv := newContractServer(t, &contractLogQuerier{}, &contractMetricsQuerier{})

	_, err := NewLogsAPI(client.NewClient(srv.URL, "token", "test")).GetPodLogs("nginx", "", "", "", 0)
	if err == nil {
		t.Fatal("expected error for pod logs without namespace")
	}
	if !strings.Contains(err.Error(), "status=400") {
		t.Errorf("expected 400 in error, got: %v", err)
	}
}

// 契约：errors/warn/info 的 since 同样换算整数分钟。
func TestContractLogsLevelSince(t *testing.T) {
	logs := &contractLogQuerier{}
	srv := newContractServer(t, logs, &contractMetricsQuerier{})
	a := NewLogsAPI(client.NewClient(srv.URL, "token", "test"))

	for _, tc := range []struct {
		name string
		call func() ([]LogEntry, error)
	}{
		{"errors", func() ([]LogEntry, error) { return a.GetErrorLogs("staging", "30m") }},
		{"warn", func() ([]LogEntry, error) { return a.GetWarnLogs("staging", "1h") }},
		{"info", func() ([]LogEntry, error) { return a.GetInfoLogs("staging", "1d") }},
	} {
		if _, err := tc.call(); err != nil {
			t.Fatalf("%s against real controller: %v", tc.name, err)
		}
	}
	if logs.levelNS != "staging" || logs.levelSince != 1440 {
		t.Errorf("last level call received ns=%q since=%d, want staging/1440", logs.levelNS, logs.levelSince)
	}
}

// 契约：Node 是集群级资源，无 namespace 也应 200；kind 小写需规范化为 Node。
func TestContractMetricsNodeWithoutNamespace(t *testing.T) {
	metrics := &contractMetricsQuerier{points: []interfaces.MetricDataPoint{
		{MetricName: "node_cpu_usage_cores", Value: 1.5, Labels: map[string]string{"node": "node-1"}},
	}}
	srv := newContractServer(t, &contractLogQuerier{}, metrics)

	results, err := NewMetricsAPI(client.NewClient(srv.URL, "token", "test")).GetResourceMetrics("node", "node-1", "")
	if err != nil {
		t.Fatalf("Node metrics without namespace should succeed: %v", err)
	}
	if metrics.nodeName != "node-1" {
		t.Errorf("server received node name %q, want node-1 (kind must normalize to Node)", metrics.nodeName)
	}
	if len(results) != 1 || results[0].MetricName != "node_cpu_usage_cores" {
		t.Errorf("unexpected results: %+v", results)
	}
}

// 契约：namespaced kind（Pod）缺 namespace 时服务端返回 400。
func TestContractMetricsPodMissingNamespace(t *testing.T) {
	srv := newContractServer(t, &contractLogQuerier{}, &contractMetricsQuerier{})

	_, err := NewMetricsAPI(client.NewClient(srv.URL, "token", "test")).GetResourceMetrics("pod", "p1", "")
	if err == nil {
		t.Fatal("expected error for Pod metrics without namespace")
	}
	if !strings.Contains(err.Error(), "status=400") {
		t.Errorf("expected 400 in error, got: %v", err)
	}
}

// 契约：PromQL 中的 +/&/空格经 URL 转义后服务端必须原样收到。
func TestContractMetricsTimeseriesExprEscaping(t *testing.T) {
	enforceRBAC(t)
	metrics := &contractMetricsQuerier{}
	srv := newContractServer(t, &contractLogQuerier{}, metrics)

	expr := `sum(rate(http_requests_total{code="500"}[5m])) + node_load1 & up == 1`
	if _, err := NewMetricsAPI(client.NewClient(srv.URL, "token", "test")).GetTimeseries(expr, "", "", ""); err != nil {
		t.Fatalf("GetTimeseries against real controller: %v", err)
	}
	if metrics.expr != expr {
		t.Errorf("server received expr %q, want %q", metrics.expr, expr)
	}
}

// 契约：catalog 返回裸 []MetricCatalogEntry；health 返回 {status}。
func TestContractMetricsCatalogAndHealth(t *testing.T) {
	metrics := &contractMetricsQuerier{catalog: []interfaces.MetricCatalogEntry{
		{Name: "pod_memory_usage_bytes", ResourceType: "Pod", Unit: "bytes", Thresholds: interfaces.MetricThresholds{Warning: 1 << 30, Critical: 2 << 30}},
	}}
	srv := newContractServer(t, &contractLogQuerier{}, metrics)
	a := NewMetricsAPI(client.NewClient(srv.URL, "token", "test"))

	entries, err := a.GetCatalog()
	if err != nil {
		t.Fatalf("GetCatalog against real controller: %v", err)
	}
	want, _ := json.Marshal(metrics.catalog)
	got, _ := json.Marshal(entries)
	if string(got) != string(want) {
		t.Errorf("catalog roundtrip mismatch:\n got %s\nwant %s", got, want)
	}

	health, err := a.GetHealth()
	if err != nil {
		t.Fatalf("GetHealth against real controller: %v", err)
	}
	if health.Status != "healthy" {
		t.Errorf("health status = %q, want healthy", health.Status)
	}
}

// 契约：timeseries 是 admin-only；非 admin 角色收到 403，CLI 提示 admin/--admin-key。
func TestContractMetricsTimeseriesAdminOnly(t *testing.T) {
	enforceRBAC(t)
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) { c.Set("role", "viewer") })
	controllers.NewMonitoringController(zap.NewNop(), &contractMetricsQuerier{}, "", "", "").RegisterRoutes(engine)
	srv := httptest.NewServer(engine)
	defer srv.Close()

	_, err := NewMetricsAPI(client.NewClient(srv.URL, "token", "test")).GetTimeseries("up", "", "", "")
	if err == nil {
		t.Fatal("expected 403 for non-admin timeseries")
	}
	if !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "admin") {
		t.Errorf("expected 403/admin hint in error, got: %v", err)
	}
}

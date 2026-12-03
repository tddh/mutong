package mcp

import (
	"context"
	"strings"
	"testing"

	nebula "github.com/vesoft-inc/nebula-go/v3"
	"go.uber.org/zap"

	diagnosis_svc "gitee.com/tddh/mutong/services/diagnosis"
)

type ownershipTestLogger struct{}

func (ownershipTestLogger) Debug(string, ...zap.Field) {}
func (ownershipTestLogger) Info(string, ...zap.Field)  {}
func (ownershipTestLogger) Warn(string, ...zap.Field)  {}
func (ownershipTestLogger) Error(string, ...zap.Field) {}

// uidOnlyGraphDB：ResolveUID 命中（返回一行 uid），其余查询返回空。
// 模拟「Pod 已删除：存活链查空、API 回退失败（k8sClient=nil）、图仍有节点」场景。
type uidOnlyGraphDB struct{ queries []string }

func (m *uidOnlyGraphDB) Execute(query string) (*nebula.ResultSet, error) {
	m.queries = append(m.queries, query)
	return nil, nil
}

func (m *uidOnlyGraphDB) ExecuteAndCheck(query string) (*nebula.ResultSet, error) {
	return m.Execute(query)
}

// 已删除 Pod 走 get_ownership_chain：必须输出「已删除」终态，绝不输出「裸 Pod」误导结论。
// （空 ResultSet 无法在 mock 中构造 uid 行，此处用 ResolveUID 空结果路径验证不判裸 Pod；
// 历史链命中路径由 graph_read_test 的 QueryDeletedOwnershipChain 测试与真实 Nebula 实测覆盖。）
func TestGetOwnershipChain_DeletedPodNoBareVerdict(t *testing.T) {
	g := &uidOnlyGraphDB{}
	engine := diagnosis_svc.NewEngine(ownershipTestLogger{}, g, nil)
	s := &Server{logger: ownershipTestLogger{}, diagnosisEngine: engine}
	out, err := s.handleGetOwnershipChain(context.TODO(), map[string]string{
		"resource_type": "Pod", "resource_name": "old-pod-abc", "namespace": "default",
	})
	if err != nil {
		t.Fatalf("deleted pod must be a terminal result, not error: %v", err)
	}
	if strings.Contains(out, "裸 Pod") || strings.Contains(out, "裸Pod") {
		t.Errorf("must not emit bare-pod verdict for unresolvable pod: %s", out)
	}
}

package services

import (
	"testing"

	nebula "github.com/vesoft-inc/nebula-go/v3/nebula"
)

// row 构造与 GetAllResources YIELD 列序一致：name/kind/api_version/group/uid/name_space
func testRow(name, kind, ns string) *nebula.Row {
	sv := func(s string) *nebula.Value { return &nebula.Value{SVal: []byte(s)} }
	return &nebula.Row{Values: []*nebula.Value{sv(name), sv(kind), sv("v1"), sv(""), sv(name + "-uid"), sv(ns)}}
}

func TestResourceRowMatchesSearchBeforePaging(t *testing.T) {
	row := testRow("redis-master-0", "Pod", "prod")

	// 不选 kind 时 search 必须命中（回归：旧实现后端忽略 search，第一页无目标即搜不到）
	if !resourceRowMatches(row, "", "redis") {
		t.Fatal("search without kind filter must match")
	}
	if !resourceRowMatches(row, "all", "REDIS") {
		t.Fatal("search must be case-insensitive")
	}
	// kind 与 namespace 也参与模糊匹配
	if !resourceRowMatches(row, "", "pod") || !resourceRowMatches(row, "", "prod") {
		t.Fatal("search must match kind and namespace")
	}
	// 不匹配的词必须排除
	if resourceRowMatches(row, "", "nginx") {
		t.Fatal("non-matching search must be excluded")
	}
	// kind 精确过滤与 search 组合
	if !resourceRowMatches(row, "Pod", "redis") {
		t.Fatal("kind + search combination must match")
	}
	if resourceRowMatches(row, "Service", "redis") {
		t.Fatal("kind mismatch must be excluded even if search matches")
	}
	// 无过滤全通过；空 search 不过滤
	if !resourceRowMatches(row, "", "") || !resourceRowMatches(row, "all", "") {
		t.Fatal("empty filters must pass all rows")
	}
	// 列数不足的脏行不得 panic 且不得通过
	if resourceRowMatches(&nebula.Row{Values: []*nebula.Value{{SVal: []byte("x")}}}, "", "") {
		t.Fatal("short row must be rejected")
	}
}
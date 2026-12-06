package mcp

import (
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// 提案时必须采集 generation 与 resourceVersion，三种 kind 都不能漏。
func TestWorkloadVersionFrom(t *testing.T) {
	c := fake.NewSimpleClientset(
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "default", Generation: 3, ResourceVersion: "30"}},
		&appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Name: "db", Namespace: "default", Generation: 4, ResourceVersion: "40"}},
		&appsv1.DaemonSet{ObjectMeta: metav1.ObjectMeta{Name: "agent", Namespace: "default", Generation: 5, ResourceVersion: "50"}},
	)
	tests := []struct {
		kind, name     string
		wantRV         string
		wantGeneration int64
	}{
		{kind: "Deployment", name: "web", wantRV: "30", wantGeneration: 3},
		{kind: "StatefulSet", name: "db", wantRV: "40", wantGeneration: 4},
		{kind: "DaemonSet", name: "agent", wantRV: "50", wantGeneration: 5},
		{kind: "Deployment", name: "missing", wantRV: "", wantGeneration: 0},
	}
	for _, tt := range tests {
		rv, gen := workloadVersionFrom(c, tt.kind, tt.name, "default")
		if rv != tt.wantRV || gen != tt.wantGeneration {
			t.Errorf("%s/%s: got rv=%q gen=%d, want rv=%q gen=%d", tt.kind, tt.name, rv, gen, tt.wantRV, tt.wantGeneration)
		}
	}
}

func TestWorkloadVersionFromNilClient(t *testing.T) {
	rv, gen := workloadVersionFrom(nil, "Deployment", "web", "default")
	if rv != "" || gen != 0 {
		t.Fatalf("nil client must return empty version, got rv=%q gen=%d", rv, gen)
	}
}

package list

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// 分页 flags 必须透传到服务端查询参数，且 totalCount>返回数时 stderr 提示截断。
func TestListPodsPaginationAndTruncation(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		// 真实 graph/nodes 包装形状（services/getResource.go:296-300）
		_ = json.NewEncoder(w).Encode(map[string]any{
			"nodes": []map[string]any{
				{"id": "uid-1", "label": "pod-1", "kind": "Pod", "namespace": "default"},
			},
			"edges":      []map[string]any{},
			"totalCount": 600,
		})
	}))
	defer srv.Close()

	ios, stdout, stderr := iostreams.Test()
	opts := &ListPodsOptions{
		IO:        ios,
		Client:    client.NewClient(srv.URL, "token", "test"),
		Namespace: "default",
		Page:      2,
		PageSize:  100,
		Format:    "json",
	}
	if err := listPodsRun(opts); err != nil {
		t.Fatalf("listPodsRun: %v", err)
	}
	if !strings.Contains(gotQuery, "page=2") || !strings.Contains(gotQuery, "pageSize=100") {
		t.Errorf("pagination params not sent: %q", gotQuery)
	}
	if !strings.Contains(stderr.String(), "showing 1 of 600") {
		t.Errorf("truncation note missing: %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "pod-1") {
		t.Errorf("nodes missing from output: %q", stdout.String())
	}
}

// 未截断时不得打印提示。
func TestListNodesNoTruncationNote(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"nodes":      []map[string]any{{"id": "n1", "label": "node-1", "kind": "Node"}},
			"edges":      []map[string]any{},
			"totalCount": 1,
		})
	}))
	defer srv.Close()

	ios, _, stderr := iostreams.Test()
	opts := &ListNodesOptions{IO: ios, Client: client.NewClient(srv.URL, "token", "test"), Format: "json"}
	if err := listNodesRun(opts); err != nil {
		t.Fatalf("listNodesRun: %v", err)
	}
	if strings.Contains(stderr.String(), "truncated") {
		t.Errorf("unexpected truncation note: %q", stderr.String())
	}
}

// 图查询类 list 命令必须注册 --page/--page-size；live 类命令走 --limit（服务端无分页语义）。
func TestListCommandsHavePageFlags(t *testing.T) {
	live := map[string]bool{}
	for _, k := range api.LiveKinds {
		live[k.Command] = true
	}
	f := &Factory{}
	cmds := NewCmdList(f)
	for _, sub := range cmds.Commands() {
		if live[sub.Name()] {
			if sub.Flags().Lookup("limit") == nil {
				t.Errorf("list %s missing --limit flag", sub.Name())
			}
			continue
		}
		if sub.Flags().Lookup("page") == nil || sub.Flags().Lookup("page-size") == nil {
			t.Errorf("list %s missing pagination flags", sub.Name())
		}
	}
}

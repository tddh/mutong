package exec

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/models/executor"
)

// 门禁契约：破坏性命令未带 --confirm 时 RunE 必须报错（exit_code=2 提示），
// 且零 HTTP 请求到达服务端。
func TestExecConfirmGateNoRequest(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	f := &Factory{IO: ios, Client: client.NewClient(srv.URL, "token", "test")}
	confirm := false

	cases := []struct {
		name string
		args []string
	}{
		{"execute", []string{"execute", "--action", "restart_pod", "--target", "prod/api"}},
		{"approve", []string{"approve", "audit-1"}},
		{"toggle", []string{"toggle", "--auto-mode", "on"}},
		{"diagnose-and-execute", []string{"diagnose-and-execute", "--fingerprint", "fp-1"}},
	}
	for _, tc := range cases {
		cmd := NewCmdExec(f, &confirm)
		cmd.SetArgs(tc.args)
		cmd.SetOut(ios.Out)
		cmd.SetErr(ios.ErrOut)
		err := cmd.Execute()
		if err == nil {
			t.Fatalf("%s: expected error without --confirm", tc.name)
		}
		if !strings.Contains(err.Error(), "--confirm") || !strings.Contains(err.Error(), "exit_code=2") {
			t.Errorf("%s: error should mention --confirm and exit_code=2, got: %v", tc.name, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("expected zero HTTP requests without --confirm, got %d", hits.Load())
	}
}

// toggle 的 --auto-mode 只接受 on/off；非法值报错且零请求。
func TestExecToggleInvalidAutoMode(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
	}))
	defer srv.Close()

	ios, _, _ := iostreams.Test()
	f := &Factory{IO: ios, Client: client.NewClient(srv.URL, "token", "test")}
	confirm := true
	cmd := NewCmdExec(f, &confirm)
	cmd.SetArgs([]string{"toggle", "--auto-mode", "yes"})
	cmd.SetOut(ios.Out)
	cmd.SetErr(ios.ErrOut)
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "on or off") {
		t.Fatalf("expected on/off validation error, got: %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected zero HTTP requests for invalid --auto-mode, got %d", hits.Load())
	}
}

// execute 帮助的动作列表必须来自 models/executor.ActionType 常量，且包含全部已支持动作。
func TestExecExecuteActionHelpFromConstants(t *testing.T) {
	want := []executor.ActionType{
		executor.ActionRestartPod, executor.ActionScaleDeployment, executor.ActionScaleWorkload,
		executor.ActionDeletePod, executor.ActionCreateHPA, executor.ActionUpdateHPA,
		executor.ActionUpdateConfigMap, executor.ActionUpdateSecret, executor.ActionUpdateResourceLimits,
		executor.ActionUpdateDeploymentImage, executor.ActionUpdateAnnotations, executor.ActionUpdateLabels,
		executor.ActionRolloutRestart, executor.ActionRolloutUndo,
	}
	if len(actionTypes) != len(want) {
		t.Fatalf("actionTypes = %d, want %d", len(actionTypes), len(want))
	}
	for i, a := range want {
		if actionTypes[i] != a {
			t.Errorf("actionTypes[%d] = %q, want %q", i, actionTypes[i], a)
		}
	}
	ios, _, _ := iostreams.Test()
	f := &Factory{IO: ios, Client: client.NewClient("http://localhost", "", "")}
	confirm := false
	cmd := NewCmdExecute(f, &confirm, nil)
	usage := cmd.Flags().Lookup("action").Usage
	for _, a := range actionTypes {
		if !strings.Contains(usage, string(a)) {
			t.Errorf("action help missing %q: %s", a, usage)
		}
	}
}

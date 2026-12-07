package api

import (
	"strings"
	"testing"
)

// SinceParam 必须把 1h/2d 换算为服务端要求的整数分钟（服务端 QueryIntDefault 只认整数）。
func TestSinceParamConversion(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"", ""},
		{"15", "15"},
		{"15m", "15"},
		{"1h", "60"},
		{"2d", "2880"},
		{"0", ""},
	} {
		got, err := SinceParam(tc.in)
		if err != nil {
			t.Errorf("SinceParam(%q): %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("SinceParam(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"1h30m", "abc", "-5", "1w"} {
		if _, err := SinceParam(bad); err == nil {
			t.Errorf("SinceParam(%q) should fail", bad)
		}
	}
}

// BuildPath 必须转义特殊字符（PromQL 的 +/&/空格曾手拼出错）。
func TestBuildPathEscapesValues(t *testing.T) {
	got := BuildPath("/api/v1/monitoring/timeseries", map[string]string{
		"expr": `sum(rate(x[5m])) by (pod) + 1&2`,
		"step": "60",
		"skip": "",
	})
	if want := "expr=sum%28rate%28x%5B5m%5D%29%29+by+%28pod%29+%2B+1%262"; !strings.Contains(got, want) {
		t.Errorf("expr not escaped: %q", got)
	}
	if strings.Contains(got, "skip=") {
		t.Errorf("empty param must be omitted: %q", got)
	}
	if BuildPath("/x", nil) != "/x" {
		t.Error("nil params should return base")
	}
}

// NormalizeKind 必须匹配服务端 switch 的精确大小写。
func TestNormalizeKind(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"pod", "Pod"},
		{"NODE", "Node"},
		{"statefulset", "StatefulSet"},
		{"DaemonSet", "DaemonSet"},
		{"custom", "custom"},
	} {
		if got := NormalizeKind(tc.in); got != tc.want {
			t.Errorf("NormalizeKind(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

package format

import (
	"bytes"
	"strings"
	"testing"
)

type tableRow struct {
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Hidden string `json:"-"`
	Plain  string
}

// PrintTable 必须输出真实对齐表格（表头来自 json tag），不再是提示语+JSON。
func TestPrintTableRendersStructSlice(t *testing.T) {
	var buf bytes.Buffer
	data := []tableRow{
		{Name: "pod-a", Count: 3, Hidden: "secret", Plain: "p1"},
		{Name: "pod-b", Count: 12, Hidden: "secret", Plain: "p2"},
	}
	if err := PrintTable(&buf, data, false); err != nil {
		t.Fatalf("PrintTable: %v", err)
	}
	out := buf.String()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected header + 2 rows, got %d lines: %q", len(lines), out)
	}
	if !strings.Contains(lines[0], "NAME") || !strings.Contains(lines[0], "COUNT") || !strings.Contains(lines[0], "PLAIN") {
		t.Errorf("header missing json-tag columns: %q", lines[0])
	}
	if strings.Contains(out, "HIDDEN") || strings.Contains(out, "secret") {
		t.Errorf("json:\"-\" field must be hidden: %q", out)
	}
	if !strings.Contains(lines[1], "pod-a") || !strings.Contains(lines[2], "12") {
		t.Errorf("row values missing: %q", out)
	}
	if strings.Contains(out, "{") {
		t.Errorf("table must not fall back to JSON for struct slice: %q", out)
	}
}

// 单结构体指针应渲染为一行表格。
func TestPrintTableSingleStructPointer(t *testing.T) {
	var buf bytes.Buffer
	if err := PrintTable(&buf, &tableRow{Name: "n1", Count: 1}, false); err != nil {
		t.Fatalf("PrintTable: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "NAME") || !strings.Contains(out, "n1") {
		t.Errorf("single struct not rendered as table: %q", out)
	}
}

// 空结果与 nil 不报错。
func TestPrintTableEmptyAndNil(t *testing.T) {
	var buf bytes.Buffer
	if err := PrintTable(&buf, []tableRow{}, false); err != nil {
		t.Fatalf("empty slice: %v", err)
	}
	if !strings.Contains(buf.String(), "empty") {
		t.Errorf("empty slice should note empty result: %q", buf.String())
	}
	buf.Reset()
	var nilPtr *tableRow
	if err := PrintTable(&buf, nilPtr, false); err != nil {
		t.Fatalf("nil pointer: %v", err)
	}
}

// 非结构体数据（map）回落 JSON 并注明。
func TestPrintTableMapFallsBackToJSON(t *testing.T) {
	var buf bytes.Buffer
	if err := PrintTable(&buf, map[string]int{"a": 1}, false); err != nil {
		t.Fatalf("map: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "non-struct") || !strings.Contains(out, "\"a\"") {
		t.Errorf("map should fall back to JSON with note: %q", out)
	}
}

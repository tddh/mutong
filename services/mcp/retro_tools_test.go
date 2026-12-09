package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	retro_model "gitee.com/tddh/mutong/models/retrospective"
	retro_svc "gitee.com/tddh/mutong/services/retrospective"
)

func updateTestServer(updater RetroUpdater, fetcher RetroFetcher) *Server {
	s := &Server{logger: ownershipTestLogger{}, tools: map[string]ToolHandler{}}
	s.WithRetrospectiveUpdater(updater, fetcher)
	return s
}

// N6：无身份/viewer 一律拒绝；operator+ 放行且 UpdatedBy 记登录用户。
func TestUpdateRetrospectiveIdentityGate(t *testing.T) {
	var gotReq retro_svc.UpdatePostmortemRequest
	var gotFP string
	s := updateTestServer(func(ctx context.Context, fp string, req retro_svc.UpdatePostmortemRequest) (string, error) {
		gotFP, gotReq = fp, req
		return `{"ok":true}`, nil
	}, nil)

	args := map[string]string{"fingerprint": "fp1", "root_cause": "routes 3 节点但只有 1 副本，无 quorum", "reason": "对话中读取 cm 确证"}

	if _, err := s.handleUpdateRetrospective(context.Background(), args); err == nil {
		t.Fatal("无身份必须拒绝")
	}
	viewerCtx := WithToolIdentity(context.Background(), ToolIdentity{UserUUID: "u1", Role: "viewer"})
	if _, err := s.handleUpdateRetrospective(viewerCtx, args); err == nil {
		t.Fatal("viewer 必须拒绝")
	}
	if gotFP != "" {
		t.Fatal("拒绝路径不得触达 updater")
	}

	opCtx := WithToolIdentity(context.Background(), ToolIdentity{UserUUID: "u2", Role: "operator"})
	out, err := s.handleUpdateRetrospective(opCtx, args)
	if err != nil {
		t.Fatalf("operator 应放行: %v", err)
	}
	if out != `{"ok":true}` || gotFP != "fp1" {
		t.Fatalf("updater 调用异常: out=%s fp=%s", out, gotFP)
	}
	if gotReq.UpdatedBy != "u2" {
		t.Errorf("UpdatedBy = %q, want 登录用户 u2", gotReq.UpdatedBy)
	}
	if gotReq.RootCause == nil || *gotReq.RootCause != args["root_cause"] {
		t.Errorf("RootCause 未透传: %+v", gotReq.RootCause)
	}
	if gotReq.Reason != args["reason"] {
		t.Errorf("Reason = %q", gotReq.Reason)
	}
}

// N6：至少一个修正字段 + reason 必填；lessons_learned 按 | 拆分。
func TestUpdateRetrospectiveValidation(t *testing.T) {
	s := updateTestServer(func(ctx context.Context, fp string, req retro_svc.UpdatePostmortemRequest) (string, error) {
		if len(req.LessonsLearned) != 2 {
			t.Errorf("lessons_learned = %v, want 2 条", req.LessonsLearned)
		}
		return "{}", nil
	}, nil)
	ctx := WithToolIdentity(context.Background(), ToolIdentity{UserUUID: "u1", Role: "admin"})

	if _, err := s.handleUpdateRetrospective(ctx, map[string]string{"fingerprint": "fp1", "reason": "r"}); err == nil {
		t.Fatal("无修正字段必须拒绝")
	}
	if _, err := s.handleUpdateRetrospective(ctx, map[string]string{"fingerprint": "fp1", "root_cause": "x"}); err == nil {
		t.Fatal("缺 reason 必须拒绝")
	}
	if _, err := s.handleUpdateRetrospective(ctx, map[string]string{"fingerprint": "fp1", "lessons_learned": "a|b", "reason": "r"}); err != nil {
		t.Fatalf("lessons_learned 修正应放行: %v", err)
	}
}

// N6：同 fingerprint 已有报告默认返回旧 report_id；regenerate=true 才重新生成。
func TestGenerateRetrospectiveDedup(t *testing.T) {
	report := retro_model.PostmortemReport{ID: "old-report", RootCause: retro_model.EditableField{Final: "旧结论"}}
	payload, _ := json.Marshal(report)
	existing := &retro_model.PostmortemModel{Fingerprint: "fp1", ReportJSON: string(payload)}

	generated := 0
	s := &Server{logger: ownershipTestLogger{}, tools: map[string]ToolHandler{}}
	s.retroGen = func(ctx context.Context, fp string) (string, error) {
		generated++
		return `{"report_id":"new-report"}`, nil
	}
	s.retroFetcher = func(ctx context.Context, fp string) (*retro_model.PostmortemModel, error) {
		return existing, nil
	}

	out, err := s.handleGenerateRetrospective(context.Background(), map[string]string{"fingerprint": "fp1"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "old-report") || !strings.Contains(out, `"existing":true`) {
		t.Fatalf("应返回旧报告: %s", out)
	}
	if generated != 0 {
		t.Fatalf("已有报告时不得重新生成, generated=%d", generated)
	}

	out, err = s.handleGenerateRetrospective(context.Background(), map[string]string{"fingerprint": "fp1", "regenerate": "true"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "new-report") || generated != 1 {
		t.Fatalf("regenerate=true 应重新生成: out=%s generated=%d", out, generated)
	}
}

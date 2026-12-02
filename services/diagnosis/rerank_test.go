package diagnosis

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRerankClient_TopNAndOrder(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/services/rerank/text-rerank/text-rerank" {
			t.Errorf("expected dashscope native rerank path, got %s", r.URL.Path)
		}
		var req struct {
			Model string `json:"model"`
			Input struct {
				Query     string   `json:"query"`
				Documents []string `json:"documents"`
			} `json:"input"`
			Parameters struct {
				TopN int `json:"top_n"`
			} `json:"parameters"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Parameters.TopN != 2 {
			t.Errorf("top_n should be 2, got %d", req.Parameters.TopN)
		}
		if req.Input.Query != "镜像拉取失败" || len(req.Input.Documents) != 3 {
			t.Errorf("input.query/documents not populated: %+v", req.Input)
		}
		// 乱序返回：index 2 最相关
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"output": map[string]interface{}{
				"results": []map[string]interface{}{
					{"index": 2, "relevance_score": 0.95},
					{"index": 0, "relevance_score": 0.4},
				},
			},
		})
	}))
	defer server.Close()

	c := NewRerankClient("test-rerank", "key", server.URL, 5*time.Second)
	out, err := c.Rerank(context.Background(), "镜像拉取失败", []string{"a", "b", "c"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].Index != 2 || out[0].RelevanceScore != 0.95 {
		t.Fatalf("unexpected rerank output: %+v", out)
	}
}

func TestRerankClient_NativeOutputShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"output": map[string]interface{}{
				"results": []map[string]interface{}{{"index": 0, "relevance_score": 0.8}},
			},
		})
	}))
	defer server.Close()

	c := NewRerankClient("m", "k", server.URL, time.Second)
	out, err := c.Rerank(context.Background(), "q", []string{"doc"}, 0)
	if err != nil || len(out) != 1 {
		t.Fatalf("native output shape should parse: %v %+v", err, out)
	}
}

func TestRerankClient_EmptyDocs(t *testing.T) {
	c := NewRerankClient("m", "k", "http://unused", time.Second)
	out, err := c.Rerank(context.Background(), "q", nil, 5)
	if err != nil || out != nil {
		t.Fatalf("empty docs should return nil,nil: %v %+v", err, out)
	}
}

func TestRerankClient_IndexOutOfRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"results": []map[string]interface{}{{"index": 9, "relevance_score": 0.9}},
		})
	}))
	defer server.Close()

	c := NewRerankClient("m", "k", server.URL, time.Second)
	if _, err := c.Rerank(context.Background(), "q", []string{"only"}, 1); err == nil {
		t.Fatal("out-of-range index must error (防止 applyRerank 越界 panic)")
	}
}

func TestRerankClient_APIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"bad key"}`))
	}))
	defer server.Close()

	c := NewRerankClient("m", "k", server.URL, time.Second)
	if _, err := c.Rerank(context.Background(), "q", []string{"d"}, 1); err == nil {
		t.Fatal("API error must propagate (调用方据此退化融合排序)")
	}
}

// DashScope 业务错误（HTTP 200 + code 字段）必须报错，触发调用方退化
func TestRerankClient_BusinessErrorCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": "InvalidParameter", "message": "model not found",
		})
	}))
	defer server.Close()

	c := NewRerankClient("m", "k", server.URL, time.Second)
	if _, err := c.Rerank(context.Background(), "q", []string{"d"}, 1); err == nil {
		t.Fatal("business error code must propagate")
	}
}

// index 以浮点形态返回（2.0）时也必须正确解析——真实端点可能如此序列化
func TestRerankClient_FloatIndexShape(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"output":{"results":[{"index":1.0,"relevance_score":0.9}]}}`))
	}))
	defer server.Close()

	c := NewRerankClient("m", "k", server.URL, time.Second)
	out, err := c.Rerank(context.Background(), "q", []string{"a", "b"}, 1)
	if err != nil || len(out) != 1 || out[0].Index != 1 {
		t.Fatalf("float index should parse: %v %+v", err, out)
	}
}
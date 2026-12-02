package diagnosis

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"gitee.com/tddh/mutong/services/httpclient"
)

// RerankClient 检索精排客户端（DashScope 原生 text-rerank API）。
// 端点：{baseURL}/api/v1/services/rerank/text-rerank/text-rerank，
// 请求体 model + input{query,documents} + parameters{top_n,return_documents}。
// 对召回候选按与 query 的相关性重打分；失败时调用方退化为原排序，不阻断检索。
type RerankClient struct {
	model   string
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewRerankClient(model, apiKey, baseURL string, timeout time.Duration) *RerankClient {
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &RerankClient{
		model:   model,
		apiKey:  apiKey,
		baseURL: strings.TrimRight(baseURL, "/"),
		client:  httpclient.New(timeout),
	}
}

// RerankResult 单条候选的精排结果（Index 指向入参 documents 的下标）。
// Index 用 float64 承接：部分端点把整数序列化为 2.0，int 字段会 decode 失败。
type RerankResult struct {
	Index          float64 `json:"index"`
	RelevanceScore float64 `json:"relevance_score"`
}

// Rerank 对 documents 按与 query 的相关性精排，返回至多 topN 条（按分数降序）。
func (c *RerankClient) Rerank(ctx context.Context, query string, documents []string, topN int) ([]RerankResult, error) {
	if len(documents) == 0 {
		return nil, nil
	}
	if topN <= 0 || topN > len(documents) {
		topN = len(documents)
	}
	reqBody := struct {
		Model string `json:"model"`
		Input struct {
			Query     string   `json:"query"`
			Documents []string `json:"documents"`
		} `json:"input"`
		Parameters struct {
			TopN            int  `json:"top_n"`
			ReturnDocuments bool `json:"return_documents"`
		} `json:"parameters"`
	}{Model: c.model}
	reqBody.Input.Query = query
	reqBody.Input.Documents = documents
	reqBody.Parameters.TopN = topN

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("marshal rerank request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/v1/services/rerank/text-rerank/text-rerank", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create rerank request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("rerank request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("rerank API error %d: %s", resp.StatusCode, string(body))
	}

	// DashScope 原生响应：output.results；兼容顶层 results 形态以防端点差异
	var parsed struct {
		Results []RerankResult `json:"results"`
		Output  struct {
			Results []RerankResult `json:"results"`
		} `json:"output"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode rerank response: %w", err)
	}
	if parsed.Code != "" {
		return nil, fmt.Errorf("rerank API error %s: %s", parsed.Code, parsed.Message)
	}
	results := parsed.Output.Results
	if len(results) == 0 {
		results = parsed.Results
	}
	for _, r := range results {
		if r.Index < 0 || r.Index >= float64(len(documents)) || r.Index != float64(int(r.Index)) {
			return nil, fmt.Errorf("rerank result index %v out of range [0,%d)", r.Index, len(documents))
		}
	}
	return results, nil
}
package diagnosis

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"gitee.com/tddh/mutong/models/diagnosis"
)

func TestFuseAndRank_MergeAndDedup(t *testing.T) {
	h := &HybridRetriever{}

	vector := []diagnosis.FaultReportVector{
		{AlertFingerprint: "fp-A", Summary: "OOM on order-service"},
		{AlertFingerprint: "fp-B", Summary: "CPU throttle on payment"},
	}
	graph := []diagnosis.GraphCaseResult{
		{Fingerprint: "fp-A", MatchReason: "SameOwner", TopologicalScore: 0.8},
		{Fingerprint: "fp-C", MatchReason: "SameNode", TopologicalScore: 0.5},
	}

	results := h.fuseAndRank(vector, nil, graph, 0.6, 10)

	if len(results) != 3 {
		t.Fatalf("expected 3 deduped results, got %d", len(results))
	}
	if results[0].Fingerprint != "fp-A" {
		t.Errorf("expected fp-A first (双命中), got %s", results[0].Fingerprint)
	}
	if len(results[0].MatchReasons) == 0 || results[0].MatchReasons[0] != "SameOwner" {
		t.Errorf("fp-A should have MatchReasons containing SameOwner, got %v", results[0].MatchReasons)
	}
}

func TestFuseAndRank_EmptyInputs(t *testing.T) {
	h := &HybridRetriever{}

	results := h.fuseAndRank(nil, nil, nil, 0.6, 10)
	if len(results) != 0 {
		t.Errorf("expected 0 results for empty inputs, got %d", len(results))
	}
}

func TestFuseAndRank_Limit(t *testing.T) {
	h := &HybridRetriever{}

	vector := []diagnosis.FaultReportVector{
		{AlertFingerprint: "fp-001", Summary: "A"},
		{AlertFingerprint: "fp-002", Summary: "B"},
		{AlertFingerprint: "fp-003", Summary: "C"},
	}

	results := h.fuseAndRank(vector, nil, nil, 0.6, 2)
	if len(results) != 2 {
		t.Errorf("expected 2 results (limit), got %d", len(results))
	}
}

func TestFuseAndRank_TopoOnly(t *testing.T) {
	h := &HybridRetriever{}

	graph := []diagnosis.GraphCaseResult{
		{Fingerprint: "fp-X", MatchReason: "SameNode", TopologicalScore: 0.5},
	}

	results := h.fuseAndRank(nil, nil, graph, 0.6, 5)
	if len(results) != 1 {
		t.Fatalf("expected 1 topo-only result, got %d", len(results))
	}
	if results[0].Fingerprint != "fp-X" {
		t.Errorf("expected fp-X, got %s", results[0].Fingerprint)
	}
	if results[0].SemanticScore != 0 {
		t.Errorf("expected semantic score 0 for topo-only, got %.2f", results[0].SemanticScore)
	}
}

// applyRerank：精排分主导排序；未配置/失败/空 query 时保持融合排序（不阻断检索）。
func TestApplyRerank_ReordersAndFallback(t *testing.T) {
	results := []diagnosis.HybridSearchResult{
		{Fingerprint: "fp-A", Summary: "OOM", CombinedScore: 0.9},
		{Fingerprint: "fp-B", Summary: "镜像拉取失败", CombinedScore: 0.5},
	}

	// 未配置 reranker：原样返回
	h := &HybridRetriever{logger: &mockDiagLogger{}}
	if got := h.applyRerank(context.Background(), "镜像", results); got[0].Fingerprint != "fp-A" {
		t.Fatal("无 reranker 应保持原序")
	}

	// 精排把 fp-B 排到第一
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"results": []map[string]interface{}{
				{"index": 1, "relevance_score": 0.95},
				{"index": 0, "relevance_score": 0.3},
			},
		})
	}))
	defer server.Close()
	h.WithSemanticRetrieval(nil, NewRerankClient("m", "k", server.URL, time.Second), 2)
	got := h.applyRerank(context.Background(), "镜像拉取", results)
	if got[0].Fingerprint != "fp-B" || got[0].CombinedScore != 0.95 {
		t.Fatalf("精排应主导排序: %+v", got)
	}

	// 空 query：跳过精排
	if got := h.applyRerank(context.Background(), "", results); got[0].Fingerprint != "fp-A" {
		t.Fatal("空 query 应保持融合排序")
	}

	// rerank 服务故障：退化原序，不报错
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	h.WithSemanticRetrieval(nil, NewRerankClient("m", "k", bad.URL, time.Second), 2)
	if got := h.applyRerank(context.Background(), "q", results); got[0].Fingerprint != "fp-A" {
		t.Fatal("rerank 失败应退化融合排序")
	}
}

// fp 路与语义路同 fp 双命中：按本路名次取较高分，不重复、不按拼接下标压分
func TestFuseAndRank_DualPathDedupKeepsHigherScore(t *testing.T) {
	h := &HybridRetriever{}
	fp := []diagnosis.FaultReportVector{{AlertFingerprint: "fp-A", Summary: "s"}}
	semantic := []diagnosis.FaultReportVector{
		{AlertFingerprint: "fp-B", Summary: "t"}, // 语义路第 1 名：1.0
		{AlertFingerprint: "fp-A", Summary: "s"}, // 语义路第 2 名：0.95（低于 fp 路 1.0）
	}
	results := h.fuseAndRank(fp, semantic, nil, 0.6, 10)
	if len(results) != 2 {
		t.Fatalf("expected 2 deduped results, got %d", len(results))
	}
	byFP := map[string]float64{}
	for _, r := range results {
		byFP[r.Fingerprint] = r.SemanticScore
	}
	if byFP["fp-A"] != 1.0 {
		t.Errorf("fp-A 应取双路较高分 1.0，got %.2f", byFP["fp-A"])
	}
	if byFP["fp-B"] != 1.0 {
		t.Errorf("fp-B 语义路第 1 名应为 1.0（不因拼接下标被压分），got %.2f", byFP["fp-B"])
	}
}

// Search 入口多路并发：fp 路与语义路各写各的局部变量，-race 下不得竞争。
// sqlite 内存库无 vector 类型（两路 SQL 均失败被 Warn 吞掉），但两个 goroutine
// 同时进入写路径即覆盖竞争点；图路同样进入写 graphResults。
func TestSearch_ConcurrentPathsNoRace(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Skipf("sqlite unavailable: %v", err)
	}
	h := &HybridRetriever{
		logger:          &mockDiagLogger{},
		vectorRetriever: NewVectorRetriever(db),
		topoQuerier:     &TopologyQuerier{logger: &mockDiagLogger{}, graphDB: &mockDiagGraphDB{}},
		embedder:        &stubEmbedder{emb: []float32{0.1, 0.2}},
	}
	_, err = h.Search(context.Background(), diagnosis.HybridSearchRequest{
		AlertFingerprint: "fp-x",
		QueryText:        "q",
		ResourceUID:      "uid-1",
		ResourceKind:     "Pod",
		Namespace:        "default",
		Limit:            3,
		SemanticWeight:   0.6,
	})
	if err != nil {
		t.Fatalf("Search should not fail when paths degrade: %v", err)
	}
}

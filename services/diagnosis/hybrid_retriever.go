package diagnosis

import (
	"context"
	"fmt"
	"sort"
	"sync"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"gitee.com/tddh/mutong/interfaces"
	"gitee.com/tddh/mutong/models/diagnosis"
	"gitee.com/tddh/mutong/pkg/ngql"
)

// caseSearcher 相似案例检索能力（VectorRetriever 满足；测试可注入 fake 让多路真正并发写入）
type caseSearcher interface {
	SearchSimilarCases(ctx context.Context, embedding []float32, limit int, threshold float64) ([]diagnosis.FaultReportVector, error)
	SearchSimilarByFingerprint(ctx context.Context, fingerprint string, limit int) ([]diagnosis.FaultReportVector, error)
}

type HybridRetriever struct {
	logger          interfaces.Logger
	vectorRetriever caseSearcher
	topoQuerier     *TopologyQuerier
	db              *gorm.DB
	embedder        interfaces.LLMProvider
	reranker        *RerankClient
	rerankTopN      int
}

func NewHybridRetriever(
	logger interfaces.Logger,
	vectorRetriever caseSearcher,
	topoQuerier *TopologyQuerier,
	db *gorm.DB,
) *HybridRetriever {
	return &HybridRetriever{
		logger:          logger,
		vectorRetriever: vectorRetriever,
		topoQuerier:     topoQuerier,
		db:              db,
	}
}

// WithSemanticRetrieval 接入语义召回（query 文本转向量）与精排。
// embedder/reranker 均可为 nil：无 embedder 时仅 fp/图召回，无 reranker 时保持融合排序。
func (h *HybridRetriever) WithSemanticRetrieval(embedder interfaces.LLMProvider, reranker *RerankClient, topN int) *HybridRetriever {
	h.embedder = embedder
	h.reranker = reranker
	h.rerankTopN = topN
	return h
}

func (h *HybridRetriever) Search(
	ctx context.Context,
	req diagnosis.HybridSearchRequest,
) ([]diagnosis.HybridSearchResult, error) {
	if req.Limit <= 0 {
		req.Limit = 10
	}
	if req.SemanticWeight <= 0 {
		req.SemanticWeight = 0.6
	}

	// 各召回各写各的局部变量，wg.Wait 后合并——避免多 goroutine 写同一切片的数据竞争
	var (
		fpResults     []diagnosis.FaultReportVector
		semanticHits  []diagnosis.FaultReportVector
		graphResults  []diagnosis.GraphCaseResult
		wg            sync.WaitGroup
	)

	if req.AlertFingerprint != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results, err := h.vectorRetriever.SearchSimilarByFingerprint(ctx, req.AlertFingerprint, req.Limit*2)
			if err != nil {
				h.logger.Warn("HybridRetriever: vector search failed",
					zap.String("fingerprint", req.AlertFingerprint), zap.Error(err))
				return
			}
			fpResults = results
		}()
	}

	// 语义召回：query 文本转向量检索。新告警没有复盘源向量时 fp 路为空，
	// 此路保证历史案例仍可按语义命中（此前缺失，是「复盘向量从未被引用」的根因之一）。
	if req.QueryText != "" && h.embedder != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			emb, err := h.embedder.GenerateEmbedding(ctx, req.QueryText)
			if err != nil {
				h.logger.Warn("HybridRetriever: query embedding failed", zap.Error(err))
				return
			}
			results, err := h.vectorRetriever.SearchSimilarCases(ctx, emb, req.Limit*2, 0.7)
			if err != nil {
				h.logger.Warn("HybridRetriever: semantic search failed", zap.Error(err))
				return
			}
			semanticHits = results
		}()
	}

	if req.ResourceUID != "" && req.ResourceKind == "Pod" && req.Namespace != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			graphResults = append(graphResults, h.searchBySameOwner(req.ResourceUID, req.Namespace)...)
			graphResults = append(graphResults, h.searchBySameNode(req.ResourceUID)...)
		}()
	}

	wg.Wait()

	results := h.fuseAndRank(fpResults, semanticHits, graphResults, req.SemanticWeight, req.Limit)
	return h.applyRerank(ctx, req.QueryText, results), nil
}

func (h *HybridRetriever) searchBySameOwner(uid, namespace string) []diagnosis.GraphCaseResult {
	sanitizer := ngql.NewSanitizer()
	ownerQ := fmt.Sprintf(
		`MATCH (pod:K8sResource)-[:OwnedBy]->(owner:K8sResource)
		 WHERE id(pod) == %s
		 RETURN owner.K8sResource.name AS owner_name, owner.K8sResource.kind AS owner_kind
		 LIMIT 1`,
		sanitizer.QuoteString(uid),
	)
	rs, err := h.topoQuerier.graphDB.ExecuteAndCheck(ownerQ)
	if err != nil || rs == nil || rs.GetRowSize() == 0 {
		return nil
	}
	row, _ := rs.GetRowValuesByIndex(0)
	ownerNameVal, _ := row.GetValueByColName("owner_name")
	ownerKindVal, _ := row.GetValueByColName("owner_kind")
	ownerName, _ := ownerNameVal.AsString()
	ownerKind, _ := ownerKindVal.AsString()
	if ownerName == "" {
		return nil
	}

	siblingQ := fmt.Sprintf(
		`MATCH (owner:K8sResource{kind:%s, name:%s})<-[:OwnedBy]-(pod:K8sResource{kind:"Pod", name_space:%s})
		 WHERE id(pod) != %s
		 RETURN pod.K8sResource.name AS pod_name
		 LIMIT 10`,
		sanitizer.QuoteString(ownerKind), sanitizer.QuoteString(ownerName),
		sanitizer.QuoteString(namespace), sanitizer.QuoteString(uid),
	)
	srs, err := h.topoQuerier.graphDB.ExecuteAndCheck(siblingQ)
	if err != nil || srs == nil {
		return nil
	}

	var podNames []string
	for i := 0; i < srs.GetRowSize(); i++ {
		r, _ := srs.GetRowValuesByIndex(i)
		nv, _ := r.GetValueByColName("pod_name")
		name, _ := nv.AsString()
		if name != "" {
			podNames = append(podNames, name)
		}
	}
	if len(podNames) == 0 {
		return nil
	}

	return h.lookupFaultVectorsByResourceNames(podNames, "Pod", "SameOwner", 0.8)
}

func (h *HybridRetriever) searchBySameNode(uid string) []diagnosis.GraphCaseResult {
	sanitizer := ngql.NewSanitizer()
	nodeQ := fmt.Sprintf(
		`MATCH (pod:K8sResource)-[:RunsOn]->(node:K8sResource)
		 WHERE id(pod) == %s
		 RETURN id(node) AS node_uid
		 LIMIT 1`,
		sanitizer.QuoteString(uid),
	)
	rs, err := h.topoQuerier.graphDB.ExecuteAndCheck(nodeQ)
	if err != nil || rs == nil || rs.GetRowSize() == 0 {
		return nil
	}
	row, _ := rs.GetRowValuesByIndex(0)
	nodeUIDVal, _ := row.GetValueByColName("node_uid")
	nodeUID, _ := nodeUIDVal.AsString()
	if nodeUID == "" {
		return nil
	}

	siblingQ := fmt.Sprintf(
		`MATCH (pod:K8sResource{kind:"Pod"})-[:RunsOn]->(node:K8sResource)
		 WHERE id(node) == %s AND id(pod) != %s
		 RETURN pod.K8sResource.name AS pod_name
		 LIMIT 10`,
		sanitizer.QuoteString(nodeUID), sanitizer.QuoteString(uid),
	)
	srs, _ := h.topoQuerier.graphDB.ExecuteAndCheck(siblingQ)

	var podNames []string
	if srs != nil {
		for i := 0; i < srs.GetRowSize(); i++ {
			r, _ := srs.GetRowValuesByIndex(i)
			nv, _ := r.GetValueByColName("pod_name")
			name, _ := nv.AsString()
			if name != "" {
				podNames = append(podNames, name)
			}
		}
	}
	if len(podNames) == 0 {
		return nil
	}

	return h.lookupFaultVectorsByResourceNames(podNames, "Pod", "SameNode", 0.5)
}

func (h *HybridRetriever) lookupFaultVectorsByResourceNames(
	names []string,
	resourceKind string,
	matchReason string,
	topoScore float64,
) []diagnosis.GraphCaseResult {
	var records []diagnosis.FaultReportVector
	if err := h.db.
		Where("resource_kind = ? AND resource_name IN ?", resourceKind, names).
		Order("created_at DESC").
		Limit(5).
		Find(&records).Error; err != nil {
		h.logger.Warn("HybridRetriever: lookup fault_report_vectors failed",
			zap.String("match_reason", matchReason), zap.Error(err))
		return nil
	}

	var results []diagnosis.GraphCaseResult
	for _, r := range records {
		results = append(results, diagnosis.GraphCaseResult{
			Fingerprint:      r.AlertFingerprint,
			Summary:          r.Summary,
			MatchReason:      matchReason,
			RelationPath:     resourceKind,
			TopologicalScore: topoScore,
		})
	}
	return results
}

// fuseAndRank 融合三路召回：fp 命中与语义命中各自按本路名次赋语义分
//（同 fp 双命中取较高分，而非拼接后按全局下标压分），再叠加拓扑分。
func (h *HybridRetriever) fuseAndRank(
	fpResults, semanticHits []diagnosis.FaultReportVector,
	graphResults []diagnosis.GraphCaseResult,
	semanticWeight float64,
	limit int,
) []diagnosis.HybridSearchResult {
	topoWeight := 1.0 - semanticWeight
	merged := make(map[string]*diagnosis.HybridSearchResult)

	addVector := func(results []diagnosis.FaultReportVector) {
		for i, vr := range results {
			semScore := 1.0 - float64(i)*0.05
			if semScore < 0.3 {
				semScore = 0.3
			}
			if existing, ok := merged[vr.AlertFingerprint]; ok {
				if semScore > existing.SemanticScore {
					existing.SemanticScore = semScore
					existing.CombinedScore = semScore * semanticWeight
				}
				continue
			}
			merged[vr.AlertFingerprint] = &diagnosis.HybridSearchResult{
				Fingerprint:   vr.AlertFingerprint,
				Summary:       vr.Summary,
				SemanticScore: semScore,
				CombinedScore: semScore * semanticWeight,
			}
		}
	}
	addVector(fpResults)
	addVector(semanticHits)

	for _, gr := range graphResults {
		if existing, ok := merged[gr.Fingerprint]; ok {
			existing.TopologicalScore += gr.TopologicalScore
			if existing.TopologicalScore > 1.0 {
				existing.TopologicalScore = 1.0
			}
			existing.MatchReasons = append(existing.MatchReasons, gr.MatchReason)
			existing.CombinedScore = existing.SemanticScore*semanticWeight + existing.TopologicalScore*topoWeight
		} else {
			merged[gr.Fingerprint] = &diagnosis.HybridSearchResult{
				Fingerprint:      gr.Fingerprint,
				Summary:          gr.Summary,
				TopologicalScore: gr.TopologicalScore,
				CombinedScore:    gr.TopologicalScore * topoWeight,
				MatchReasons:     []string{gr.MatchReason},
			}
		}
	}

	results := make([]diagnosis.HybridSearchResult, 0, len(merged))
	for _, r := range merged {
		results = append(results, *r)
	}
	sort.Slice(results, func(i, j int) bool {
		return results[i].CombinedScore > results[j].CombinedScore
	})
	if len(results) > limit {
		results = results[:limit]
	}
	return results
}

// applyRerank 对融合排序后的候选做精排重打分；未配置/失败/空 query 时原样返回。
// 精排分替换 CombinedScore 主导排序，拓扑与语义融合分保留供展示。
func (h *HybridRetriever) applyRerank(ctx context.Context, query string, results []diagnosis.HybridSearchResult) []diagnosis.HybridSearchResult {
	if h.reranker == nil || query == "" || len(results) < 2 {
		return results
	}
	docs := make([]string, len(results))
	for i, r := range results {
		docs[i] = r.Summary
	}
	topN := h.rerankTopN
	if topN <= 0 {
		topN = len(results)
	}
	ranked, err := h.reranker.Rerank(ctx, query, docs, topN)
	if err != nil {
		h.logger.Warn("HybridRetriever: rerank failed, keeping fused order", zap.Error(err))
		return results
	}
	out := make([]diagnosis.HybridSearchResult, 0, len(ranked))
	for _, rr := range ranked {
		r := results[int(rr.Index)]
		r.CombinedScore = rr.RelevanceScore
		out = append(out, r)
	}
	return out
}

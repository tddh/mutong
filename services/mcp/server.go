package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"go.uber.org/zap"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"

	"gitee.com/tddh/mutong/interfaces"
	alert_interfaces "gitee.com/tddh/mutong/interfaces/alert"
	"gitee.com/tddh/mutong/models/diagnosis"
	retro_model "gitee.com/tddh/mutong/models/retrospective"
	"gitee.com/tddh/mutong/pkg/k8sgvr"
	"gitee.com/tddh/mutong/services"
	"gitee.com/tddh/mutong/services/alert"
	diagnosis_svc "gitee.com/tddh/mutong/services/diagnosis"
	retro_svc "gitee.com/tddh/mutong/services/retrospective"
)

var (
	topologyCacheHits   = prometheus.NewCounter(prometheus.CounterOpts{Name: "mcp_topology_cache_hits_total", Help: "Total MCP topology cache hits"})
	topologyCacheMisses = prometheus.NewCounter(prometheus.CounterOpts{Name: "mcp_topology_cache_misses_total", Help: "Total MCP topology cache misses"})
)

func init() {
	prometheus.MustRegister(topologyCacheHits)
	prometheus.MustRegister(topologyCacheMisses)
}

type Server struct {
	logger          interfaces.Logger
	diagnosisEngine *diagnosis_svc.Engine
	metricsQuerier  interfaces.MetricsQuerier
	k8sClient       *kubernetes.Clientset
	logQuerier      interfaces.LogQuerier
	cache           interfaces.Cache
	tools           map[string]ToolHandler
	vectorRetriever *diagnosis_svc.VectorRetriever
	dynamicClient   dynamic.Interface
	inspectionSvc   interfaces.InspectionProcessor
	informerGetter  func() dynamicinformer.DynamicSharedInformerFactory
	retroGen        RetroGenerator
	retroUpdater    RetroUpdater
	retroFetcher    RetroFetcher
	executor        interfaces.Executor
	diagReader      DiagnosisResultReader
	embedder        Embedder // 可选：自然语言检索把 query 转向量；nil 时仅支持 fingerprint 检索
}

// Embedder 把文本转向量（interfaces.LLMProvider 满足此接口）。
type Embedder interface {
	GenerateEmbedding(ctx context.Context, text string) ([]float32, error)
}

// WithEmbedder 注入向量化器，启用 search_similar_cases 的自然语言检索（可选）。
func (s *Server) WithEmbedder(e Embedder) *Server {
	s.embedder = e
	return s
}

type ToolHandler func(ctx context.Context, args map[string]string) (string, error)

type RetroGenerator func(ctx context.Context, fingerprint string) (string, error)

// RetroUpdater 修正已有复盘报告（对话内 update_retrospective 工具用）。
type RetroUpdater func(ctx context.Context, fingerprint string, req retro_svc.UpdatePostmortemRequest) (string, error)

// RetroFetcher 读取已有复盘报告（generate 防重用）；不存在时返回 nil, nil。
type RetroFetcher func(ctx context.Context, fingerprint string) (*retro_model.PostmortemModel, error)

// WithRetrospectiveUpdater 注入报告修正与读取能力，启用 update_retrospective 工具。
func (s *Server) WithRetrospectiveUpdater(updater RetroUpdater, fetcher RetroFetcher) *Server {
	s.retroUpdater = updater
	s.retroFetcher = fetcher
	if s.retroUpdater != nil {
		s.tools["update_retrospective"] = s.handleUpdateRetrospective
		s.registerToolMetrics()
	}
	return s
}

func (s *Server) WithRetrospectiveGenerator(gen RetroGenerator) *Server {
	s.retroGen = gen
	s.safeRegisterGenRetrospective()
	return s
}

func NewServer(logger interfaces.Logger, engine *diagnosis_svc.Engine, metricsQuerier interfaces.MetricsQuerier, k8sClient *kubernetes.Clientset, logQuerier interfaces.LogQuerier, cache interfaces.Cache, vectorRetriever *diagnosis_svc.VectorRetriever, inspectionSvc interfaces.InspectionProcessor, informerGetter func() dynamicinformer.DynamicSharedInformerFactory) *Server {
	s := &Server{
		logger:          logger,
		diagnosisEngine: engine,
		metricsQuerier:  metricsQuerier,
		k8sClient:       k8sClient,
		logQuerier:      logQuerier,
		cache:           cache,
		tools:           make(map[string]ToolHandler),
		vectorRetriever: vectorRetriever,
		inspectionSvc:   inspectionSvc,
		informerGetter:  informerGetter,
	}
	s.registerTools()
	s.registerToolMetrics()
	return s
}

// registerToolMetrics 按当前实际注册的工具名预创建指标零值序列。
// tool 标签只允许这些已注册名字，未命中一律归为常量 unknown。
func (s *Server) registerToolMetrics() {
	names := make([]string, 0, len(s.tools))
	for name := range s.tools {
		names = append(names, name)
	}
	diagnosis_svc.RegisterToolMetrics(names...)
}

func (s *Server) registerTools() {
	s.tools["query_topology"] = s.handleQueryTopology
	s.tools["get_ownership_chain"] = s.handleGetOwnershipChain
	s.tools["list_workload_revisions"] = s.handleListWorkloadRevisions
	s.tools["get_active_alerts"] = s.handleGetActiveAlerts
	s.tools["get_alert_detail"] = s.handleGetAlertDetail
	s.tools["run_diagnosis"] = s.handleRunDiagnosis
	s.tools["inspect_resource"] = s.handleInspectResource
	s.tools["get_inspection_report"] = s.handleGetInspectionReport
	s.tools["list_resources_from_graph"] = s.handleListResources
	s.tools["list_k8s_resources"] = s.handleListK8sResources
	s.tools["list_resources_from_cache"] = s.handleListResourcesFromCache
	s.tools["get_resource_metrics"] = s.handleGetResourceMetrics
	s.tools["query_metric_timeseries"] = s.handleQueryMetricTimeseries
	s.tools["get_system_health"] = s.handleGetSystemHealth
	s.tools["get_metric_catalog"] = s.handleGetMetricCatalog
	s.tools["get_pod_logs"] = s.handleGetPodLogs
	s.tools["get_pod_logs_es"] = s.handleGetPodLogsES
	s.tools["search_logs"] = s.handleSearchLogs
	s.tools["get_error_logs"] = s.handleGetErrorLogs
	s.tools["search_similar_cases"] = s.handleSearchSimilarCases
	s.tools["list_alerts"] = s.handleListAlerts
}

func (s *Server) safeRegisterGenRetrospective() {
	if s.retroGen != nil {
		s.tools["generate_retrospective"] = s.handleGenerateRetrospective
		s.registerToolMetrics()
	}
}

func (s *Server) ExecuteTool(ctx context.Context, name string, args map[string]string) (string, error) {
	startTime := time.Now()
	handler, ok := s.tools[name]
	if !ok {
		// name 可来自 LLM/HTTP 调用方：未命中注册表时只用常量 unknown 记一次，原始名不得进标签。
		diagnosis_svc.RecordToolCall(diagnosis_svc.ToolLabelUnknown, false, time.Since(startTime))
		return "", fmt.Errorf("unknown tool: %s", name)
	}
	s.logger.Info("MCP tool executing", zap.String("tool", name), zap.Any("args", args))
	result, err := handler(ctx, args)
	duration := time.Since(startTime)
	diagnosis_svc.RecordToolCall(name, err == nil, duration)
	if err != nil {
		s.logger.Error(
			"MCP tool execution failed",
			zap.String("tool", name),
			zap.Duration("duration", duration),
			zap.Error(err),
		)
		return "", err
	}
	resultLen := len(result)
	summary := result
	if resultLen > 200 {
		summary = result[:200] + "..."
	}
	s.logger.Info(
		"MCP tool executed successfully",
		zap.String("tool", name),
		zap.Int("result_len", resultLen),
		zap.Duration("duration", duration),
		zap.String("summary", summary),
	)
	return result, nil
}

func (s *Server) ListTools() []diagnosis.ToolDefinition {
	defs := []diagnosis.ToolDefinition{
		{
			Name:        "query_topology",
			Description: "从 Nebula Graph 查询某资源的拓扑关联（最多 2 跳，含上下游依赖、服务关联、以及 ownerReferences 归属链）。可用于发现 workload 被哪个控制器/CRD 托管——例如 Deployment 被某 operator 的自定义资源（K8sGPT、Certificate 等）拥有时，会返回该 CR 节点，帮助定位\"配置由 CR 渲染、直接改 workload 会被 reconcile 还原\"这类根因。",
			Parameters: []diagnosis.ParamDef{
				{Name: "resource_type", Required: true, Description: "资源类型（Kind）：Pod, Node, Service, Deployment，或任意 CRD Kind"},
				{Name: "resource_name", Required: true, Description: "资源名称"},
				{Name: "namespace", Required: false, Description: "Kubernetes 命名空间"},
			},
		},
		{
			Name:        "get_ownership_chain",
			Description: "从图数据库查询资源的归属链（Pod→ReplicaSet→Deployment / Pod→StatefulSet / Pod→DaemonSet / Pod→CRD），并给出可修复性判定与建议工具。镜像拉取失败等需要定位父资源的场景首选此工具：返回最终 owner 是否支持在线改模板（仅 Deployment/StatefulSet/DaemonSet），Job/CronJob/CRD/静态Pod/裸Pod 会说明该改什么。图查不到时自动回退 K8s API。",
			Parameters: []diagnosis.ParamDef{
				{Name: "resource_type", Required: true, Description: "资源类型（Kind），通常为 Pod"},
				{Name: "resource_name", Required: true, Description: "资源名称"},
				{Name: "namespace", Required: false, Description: "命名空间"},
			},
		},
		{
			Name:        "list_workload_revisions",
			Description: "从图数据库查询工作负载的历史版本（Deployment→ReplicaSet；StatefulSet/DaemonSet→ControllerRevision），返回各 revision 的镜像与是否当前生效。修复镜像拉取失败时用它找上一版好镜像，再交给 update_workload_image 提议改回。",
			Parameters: []diagnosis.ParamDef{
				{Name: "kind", Required: true, Description: "工作负载类型：Deployment/StatefulSet/DaemonSet"},
				{Name: "name", Required: true, Description: "工作负载名称"},
				{Name: "namespace", Required: true, Description: "命名空间"},
			},
		},
		{
			Name:        "get_active_alerts",
			Description: "获取活跃告警列表，支持按命名空间、严重级别、资源类型筛选和分页。返回告警名称、资源、级别、摘要。",
			Parameters: []diagnosis.ParamDef{
				{Name: "namespace", Required: false, Description: "按命名空间筛选"},
				{Name: "severity", Required: false, Description: "按严重级别筛选：critical, error, warning, info"},
				{Name: "resource_type", Required: false, Description: "按资源类型筛选"},
				{Name: "limit", Required: false, Description: "每页条数（默认20，最大100）"},
				{Name: "offset", Required: false, Description: "偏移量（默认0）"},
			},
		},
		{
			Name:        "get_alert_detail",
			Description: "获取指定告警的详细信息，通过告警指纹查询",
			Parameters: []diagnosis.ParamDef{
				{Name: "fingerprint", Required: true, Description: "告警指纹"},
			},
		},
		{
			Name:        "run_diagnosis",
			Description: "执行 AI 辅助诊断，返回根因分析、影响评估和修复建议",
			Parameters: []diagnosis.ParamDef{
				{Name: "fingerprint", Required: false, Description: "告警指纹"},
				{Name: "namespace", Required: false, Description: "命名空间"},
				{Name: "resource", Required: false, Description: "资源类型"},
			},
		},
		{
			Name:        "inspect_resource",
			Description: "检查指定 Kubernetes 资源的实时状态（运行状态、容器状态、条件、副本数等），并附带 Prometheus 指标。直接从 K8s API 查询，不依赖缓存。用于排查单个资源的具体问题。Pod 在 API 中不存在时自动回退图历史：返回已删除 Pod 的删除前快照、历史归属链与历史事件（终态结论，无需换参数重试）。内置 5 种之外的 Kind（ConfigMap/PVC/Ingress/Job/CronJob/ServiceAccount/Namespace/PV 及任意 CRD）走实时详情分支：返回完整定义（Secret 强制脱敏只给 keys）。",
			Parameters: []diagnosis.ParamDef{
				{Name: "resource_type", Required: true, Description: "资源类型：Pod/Deployment/Node/StatefulSet/DaemonSet，或 ConfigMap/Secret/PersistentVolumeClaim/Ingress/Job/CronJob 等任意 Kind"},
				{Name: "resource_name", Required: true, Description: "资源名称"},
				{Name: "namespace", Required: false, Description: "Kubernetes 命名空间（集群级 Kind 可省）"},
				{Name: "api_group", Required: false, Description: "CRD 的 API group（可选，缩小 discovery 范围）"},
				{Name: "api_version", Required: false, Description: "CRD 的 API version（可选）"},
			},
		},
		{
			Name:        "get_inspection_report",
			Description: "获取最新的自动化巡检报告",
			Parameters:  []diagnosis.ParamDef{},
		},
		{
			Name:        "list_resources_from_graph",
			Description: "列出 Kubernetes 集群中的资源清单（从 NebulaGraph 图数据库查询，含拓扑关系）。用于快速浏览某类资源有哪些。",
			Parameters: []diagnosis.ParamDef{
				{Name: "resource_type", Required: true, Description: "资源类型：Pod, Node, Service, Deployment 等"},
				{Name: "namespace", Required: false, Description: "Kubernetes 命名空间"},
				{Name: "limit", Required: false, Description: "返回条数上限（默认 20，最大 200）"},
			},
		},
		{
			Name:        "list_k8s_resources",
			Description: "直接从 Kubernetes API 查询资源清单（实时数据，不含拓扑关系），按资源类型和命名空间筛选。用于确认资源是否真实存在。内置资源走 typed client 实时查询；CRD（如 K8sGPT、Certificate）走 watch 同步的 informer，group/version 由 discovery 自动解析。",
			Parameters: []diagnosis.ParamDef{
				{Name: "resource_type", Required: true, Description: "资源类型（Kind）：Pod, Deployment, Service, Node, StatefulSet, DaemonSet, ReplicaSet，或任意 CRD Kind（如 K8sGPT）"},
				{Name: "namespace", Required: false, Description: "Kubernetes 命名空间（Node 不需要，留空查所有命名空间）"},
				{Name: "limit", Required: false, Description: "返回条数上限（默认100，最大500）"},
				{Name: "api_group", Required: false, Description: "CRD 的 API Group（如 core.k8sgpt.ai）；不传则按 Kind 自动发现"},
				{Name: "api_version", Required: false, Description: "CRD 的版本（如 v1alpha1）；不传则用 discovery 首选版本"},
			},
		},
		{
			Name:        "list_resources_from_cache",
			Description: "从本地 Informer 缓存查询资源清单（秒级新鲜度，不超时，支持全量查询）。比 list_k8s_resources 更快更可靠，推荐优先使用。支持 Pod/Deployment/Service/Node/StatefulSet/DaemonSet/ConfigMap/Secret/PVC/PV/Ingress/Job/CronJob 等内置资源，也支持任意 CRD（如 K8sGPT、Certificate）——CRD 的 group/version/复数名由 discovery 自动解析，可选传 api_group/api_version 缩小范围。",
			Parameters: []diagnosis.ParamDef{
				{Name: "resource_type", Required: true, Description: "资源类型（Kind）：Pod, Deployment, Service, Node, ConfigMap, Secret, Ingress, Job, CronJob，或任意 CRD Kind（如 K8sGPT, Certificate）"},
				{Name: "namespace", Required: false, Description: "Kubernetes 命名空间（留空查所有命名空间）"},
				{Name: "limit", Required: false, Description: "返回条数上限（默认 200，最大 1000）"},
				{Name: "api_group", Required: false, Description: "CRD 的 API Group（如 core.k8sgpt.ai、cert-manager.io）；不传则按 Kind 全组自动发现"},
				{Name: "api_version", Required: false, Description: "CRD 的版本（如 v1alpha1）；不传则用 discovery 的首选版本"},
			},
		},
		{
			Name:        "get_resource_metrics",
			Description: "获取指定 K8s 资源的当前指标（CPU、内存、网络、重启次数）",
			Parameters: []diagnosis.ParamDef{
				{Name: "resource_type", Required: true, Description: "资源类型：Pod, Node, Deployment"},
				{Name: "resource_name", Required: true, Description: "资源名称"},
				{Name: "namespace", Required: false, Description: "Kubernetes 命名空间"},
			},
		},
		{
			Name:        "query_metric_timeseries",
			Description: "查询指标时序数据，用于趋势分析",
			Parameters: []diagnosis.ParamDef{
				{Name: "expr", Required: true, Description: "PromQL 表达式"},
				{Name: "start", Required: false, Description: "开始时间（Unix 时间戳）"},
				{Name: "end", Required: false, Description: "结束时间（Unix 时间戳）"},
				{Name: "step", Required: false, Description: "步长（秒）"},
			},
		},
		{
			Name:        "get_system_health",
			Description: "获取系统整体健康状态，包括指标后端可用性",
			Parameters:  []diagnosis.ParamDef{},
		},
		{
			Name:        "get_metric_catalog",
			Description: "获取可用指标目录（含描述和单位），查询指标前先使用此工具了解可用指标",
			Parameters:  []diagnosis.ParamDef{},
		},
		{
			Name:        "get_pod_logs",
			Description: "从 Kubernetes API 获取 Pod 日志（可能超时，大日志建议用 get_pod_logs_es）",
			Parameters: []diagnosis.ParamDef{
				{Name: "namespace", Required: true, Description: "Kubernetes 命名空间"},
				{Name: "pod_name", Required: true, Description: "Pod 名称"},
				{Name: "container", Required: false, Description: "容器名称（可选，默认第一个容器）"},
				{Name: "tail_lines", Required: false, Description: "日志行数（默认200）"},
			},
		},
		{
			Name:        "get_pod_logs_es",
			Description: "从 Elasticsearch 获取 Pod 日志，适合查询历史日志",
			Parameters: []diagnosis.ParamDef{
				{Name: "namespace", Required: true, Description: "Kubernetes 命名空间"},
				{Name: "pod_name", Required: true, Description: "Pod 名称"},
				{Name: "container", Required: false, Description: "容器名称"},
				{Name: "since_minutes", Required: false, Description: "回溯分钟数（默认30）"},
				{Name: "tail", Required: false, Description: "最大日志条数（默认50）"},
			},
		},
		{
			Name:        "search_logs",
			Description: "按关键词搜索命名空间下所有 Pod 的日志",
			Parameters: []diagnosis.ParamDef{
				{Name: "query", Required: true, Description: "搜索关键词"},
				{Name: "namespace", Required: false, Description: "命名空间筛选"},
				{Name: "since_minutes", Required: false, Description: "回溯分钟数（默认30）"},
				{Name: "max_results", Required: false, Description: "最大结果数（默认20）"},
			},
		},
		{
			Name:        "get_error_logs",
			Description: "获取命名空间下的错误级别日志，用于快速定位问题",
			Parameters: []diagnosis.ParamDef{
				{Name: "namespace", Required: true, Description: "Kubernetes 命名空间"},
				{Name: "since_minutes", Required: false, Description: "回溯分钟数（默认30）"},
			},
		},
		s.searchSimilarCasesDef(),
		{
			Name:        "list_alerts",
			Description: "列出当前活跃告警（简化版），仅返回告警列表不含分页。如需分页和完整信息请用 get_active_alerts。",
			Parameters: []diagnosis.ParamDef{
				{Name: "namespace", Required: false, Description: "按命名空间筛选"},
				{Name: "severity", Required: false, Description: "按严重级别筛选：critical, error, warning, info"},
				{Name: "resource_type", Required: false, Description: "按资源类型筛选"},
				{Name: "limit", Required: false, Description: "返回条数（默认10，最大20）"},
			},
		},
		{
			Name:        "generate_retrospective",
			Description: "根据告警指纹（fingerprint）生成故障复盘分析报告。包含根因分析、因果链、影响评估、经验教训和改进项。通常用于告警恢复后进行复盘。同一 fingerprint 已有报告时默认返回旧报告（不重复生成）；确需重生成传 regenerate=true。报告内容有误请用 update_retrospective 修正，不要反复 generate。",
			Parameters: []diagnosis.ParamDef{
				{Name: "fingerprint", Required: true, Description: "告警指纹（fingerprint），可从 get_active_alerts 或 get_alert_detail 获取"},
				{Name: "include_business_impact", Required: false, Description: "是否包含业务影响分析（默认 true）"},
				{Name: "regenerate", Required: false, Description: "已有报告时是否强制重新生成（true/false，默认 false 返回旧报告）"},
			},
		},
		{
			Name:        "update_retrospective",
			Description: "修正已有复盘报告的结论字段（根因/处置/经验教训），保留 AI 原始输出并记录修正人与原因。对话中确认报告有误时用本工具，不要反复 generate_retrospective。需要 operator 及以上角色。",
			Parameters: []diagnosis.ParamDef{
				{Name: "fingerprint", Required: true, Description: "告警指纹（fingerprint）"},
				{Name: "root_cause", Required: false, Description: "修正后的根因结论（最终版）"},
				{Name: "resolution", Required: false, Description: "修正后的处置过程（最终版）"},
				{Name: "lessons_learned", Required: false, Description: "修正后的经验教训，多条用 | 分隔"},
				{Name: "reason", Required: true, Description: "修正原因（引用对话中确证的证据，如配置内容/执行记录）"},
			},
		},
		{
			Name:        "search_knowledge_base",
			Description: "搜索互联网获取实时技术信息。返回 AI 摘要、相关文章片段和来源链接。适用于排查陌生故障、查找最佳实践、获取社区解决方案，以及本地诊断工具无法提供足够上下文时使用。请勿用于查询集群内部状态（集群资源查询请用 list_resources_from_cache、get_pod_logs 等工具）。",
			Parameters: []diagnosis.ParamDef{
				{Name: "query", Required: true, Description: "搜索查询（自然语言，如 'Pod CrashLoopBackOff 排查方法'，尽量具体）"},
				{Name: "topic", Required: false, Description: "搜索类别：general（通用/技术文档）、news（最新动态）、security（安全公告），默认 general"},
			},
		},
		{
			Name:        "search_github_issues",
			Description: "搜索 GitHub Issues，查找开源项目中的已知 Bug、修复方案和社区讨论。返回 Issue 标题、编号、状态、标签和链接。适用于确认某个错误是否为已知的开源组件 Bug，或查找社区提供的 workaround。可指定仓库缩小范围。请勿用于查询集群内部数据（告警查询用 get_active_alerts，日志查询用 search_logs）。",
			Parameters: []diagnosis.ParamDef{
				{Name: "query", Required: true, Description: "搜索关键词（使用错误信息中的技术术语，如 'CrashLoopBackOff OOMKilled'）"},
				{Name: "repo", Required: false, Description: "限定仓库（格式 owner/repo，如 kubernetes/kubernetes），留空则全 GitHub 搜索"},
				{Name: "state", Required: false, Description: "Issue 状态：open（活跃）/closed（已关闭）/all（全部），默认 open"},
			},
		},
	}
	if s.executor != nil {
		defs = append(defs, execToolDefs()...)
	}
	return defs
}

func (s *Server) handleQueryTopology(ctx context.Context, args map[string]string) (string, error) {
	resourceType := args["resource_type"]
	resourceName := args["resource_name"]
	namespace := args["namespace"]

	// 接入 nGQL sanitizer 防止注入
	sanitizer := services.NewNGQLSanitizer()
	resourceType = sanitizer.EscapeString(resourceType)
	resourceName = sanitizer.EscapeString(resourceName)
	namespace = sanitizer.EscapeString(namespace)

	if resourceType == "" || resourceName == "" {
		return "", fmt.Errorf("resource_type and resource_name are required")
	}

	if !isValidResourceType(resourceType) {
		return "", fmt.Errorf("invalid resource type: %s", resourceType)
	}

	if !isValidResourceName(resourceName) {
		return "", fmt.Errorf("invalid resource name: %s", resourceName)
	}

	cacheKey := fmt.Sprintf("topo:%s:%s:%s", resourceType, resourceName, namespace)

	if s.cache != nil {
		if cached, err := s.cache.Get(cacheKey); err == nil {
			alert.TopologyCacheHits.Inc()
			return string(cached), nil
		}
		alert.TopologyCacheMisses.Inc()
	}

	// schema 是统一的 K8sResource 顶点（kind 是属性），不是 per-kind tag。
	// Step 1: 按 kind+name(+namespace) 定位种子节点 VID。
	props := fmt.Sprintf(`kind:%s, name:%s, is_deleted:false`, sanitizer.QuoteString(resourceType), sanitizer.QuoteString(resourceName))
	if namespace != "" {
		if !isValidNamespace(namespace) {
			return "", fmt.Errorf("invalid namespace: %s", namespace)
		}
		props += fmt.Sprintf(`, name_space:%s`, sanitizer.QuoteString(namespace))
	}
	seedQuery := fmt.Sprintf(`MATCH (v:K8sResource{%s}) RETURN id(v) AS vid LIMIT 1`, props)
	seedRes, err := s.diagnosisEngine.GetGraphDB().ExecuteAndCheck(seedQuery)
	if err != nil {
		return "", fmt.Errorf("topology seed lookup failed: %w", err)
	}
	if seedRes == nil || seedRes.GetRowSize() == 0 {
		return fmt.Sprintf("未找到 %s/%s 的拓扑关系（图中无此节点）", resourceType, resourceName), nil
	}
	seedRow, err := seedRes.GetRowValuesByIndex(0)
	if err != nil {
		return "", fmt.Errorf("topology seed parse failed: %w", err)
	}
	seedVal, err := seedRow.GetValueByColName("vid")
	if err != nil {
		return "", fmt.Errorf("topology seed vid failed: %w", err)
	}
	seedVID, _ := seedVal.AsString()
	if seedVID == "" {
		return fmt.Sprintf("未找到 %s/%s 的拓扑关系", resourceType, resourceName), nil
	}

	// Step 2: 从种子 VID 多跳遍历（正向 + 反向），收集邻居与**带方向的边三元组**。
	// GO 的 id($$) 是边的终点：正向 src→dst，REVERSELY dst→src；OwnedBy 用 owner_uid 归一。
	seen := map[string]bool{seedVID: true}
	currentLevel := []string{seedVID}
	var relatedUIDs []string
	type edgeTriple struct{ from, etype, to, ownerUID string }
	var edges []edgeTriple
	edgeSeen := map[string]bool{}
	const maxHops = 2
	for h := 0; h < maxHops; h++ {
		if len(currentLevel) == 0 {
			break
		}
		var nextLevel []string
		for _, srcUID := range currentLevel {
			for _, reverse := range []bool{false, true} {
				suffix := ""
				if reverse {
					suffix = " REVERSELY"
				}
				goQuery := fmt.Sprintf("GO FROM %s OVER *%s YIELD id($$) AS target, type(edge) AS etype, properties(edge).owner_uid AS ownerUID | LIMIT 50",
					sanitizer.QuoteString(srcUID), suffix)
				rs, gerr := s.diagnosisEngine.GetGraphDB().ExecuteAndCheck(goQuery)
				if gerr != nil || rs == nil {
					continue
				}
				for _, row := range rs.GetRows() {
					if len(row.Values) < 2 {
						continue
					}
					dst := string(row.Values[0].GetSVal())
					et := string(row.Values[1].GetSVal())
					ownerUID := ""
					if len(row.Values) > 2 && row.Values[2].IsSetSVal() {
						ownerUID = string(row.Values[2].GetSVal())
					}
					if dst == "" {
						continue
					}
					from, to := srcUID, dst
					if reverse {
						from, to = dst, srcUID
					}
					// OwnedBy 方向归一：owner_uid 指向 owner，From 必须是 child
					if et == "OwnedBy" && ownerUID != "" && ownerUID != to {
						from, to = to, from
					}
					ek := from + "->" + et + "->" + to
					if !edgeSeen[ek] {
						edgeSeen[ek] = true
						edges = append(edges, edgeTriple{from: from, etype: et, to: to, ownerUID: ownerUID})
					}
					if seen[dst] {
						continue
					}
					seen[dst] = true
					relatedUIDs = append(relatedUIDs, dst)
					nextLevel = append(nextLevel, dst)
				}
			}
		}
		currentLevel = nextLevel
	}

	if len(relatedUIDs) == 0 {
		return fmt.Sprintf("%s/%s 在图中没有关联资源", resourceType, resourceName), nil
	}

	// Step 3: 批量取节点属性（含种子），渲染为带方向的边三元组。
	allUIDs := append([]string{seedVID}, relatedUIDs...)
	quoted := make([]string, 0, len(allUIDs))
	for _, u := range allUIDs {
		quoted = append(quoted, sanitizer.QuoteString(u))
	}
	propQuery := fmt.Sprintf(
		`MATCH (v:K8sResource) WHERE id(v) IN [%s] AND v.K8sResource.is_deleted == false RETURN id(v) AS vid, v.K8sResource.kind AS kind, v.K8sResource.name AS name, v.K8sResource.name_space AS ns LIMIT 80`,
		strings.Join(quoted, ","),
	)
	propRes, perr := s.diagnosisEngine.GetGraphDB().ExecuteAndCheck(propQuery)
	if perr != nil {
		return "", fmt.Errorf("topology neighbor props failed: %w", perr)
	}
	label := map[string]string{}
	if propRes != nil {
		for i := 0; i < propRes.GetRowSize() && i < 80; i++ {
			row, rerr := propRes.GetRowValuesByIndex(i)
			if rerr != nil {
				continue
			}
			vidV, _ := row.GetValueByColName("vid")
			vid, _ := vidV.AsString()
			kindV, _ := row.GetValueByColName("kind")
			kind, _ := kindV.AsString()
			nameV, _ := row.GetValueByColName("name")
			name, _ := nameV.AsString()
			nsV, _ := row.GetValueByColName("ns")
			ns, _ := nsV.AsString()
			loc := name
			if ns != "" {
				loc = ns + "/" + name
			}
			label[vid] = kind + " " + loc
		}
	}
	lbl := func(uid string) string {
		if l, ok := label[uid]; ok {
			return l
		}
		return uid
	}
	var lines []string
	for _, e := range edges {
		line := fmt.Sprintf("%s -[%s]-> %s", lbl(e.from), e.etype, lbl(e.to))
		if e.etype == "OwnedBy" && e.ownerUID != "" {
			line += "（owner=" + lbl(e.ownerUID) + "）"
		}
		lines = append(lines, line)
	}
	resultStr := fmt.Sprintf("%s/%s 拓扑关联（%d 条边，方向已归一）:\n%s",
		resourceType, resourceName, len(lines), strings.Join(lines, "\n"))

	if s.cache != nil {
		go func() {
			defer func() { _ = recover() }()
			_ = s.cache.Set(cacheKey, []byte(resultStr))
		}()
	}

	return resultStr, nil
}

// isValidResourceType 校验资源类型（Kind）是否合法。
// 不再用固定白名单——那样会把所有 CRD（如 K8sGPT、Result、CiliumNode）挡在外面，
// 导致诊断无法上溯到 operator/CRD 根因。K8s 的 Kind 名只含字母数字，
// 因此这里只放行"字母开头 + 仅字母数字"的串：既容纳任意内置/CRD kind，
// 又天然阻断 nGQL 注入（引号、空格、花括号、星号等特殊字符一律不通过）。
func isValidResourceType(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
		isDigit := c >= '0' && c <= '9'
		if i == 0 {
			if !isAlpha {
				return false
			}
			continue
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return true
}

func isValidResourceName(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func isValidNamespace(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for _, c := range s {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
			continue
		}
		return false
	}
	return true
}

func (s *Server) handleGetActiveAlerts(ctx context.Context, args map[string]string) (string, error) {
	filters := map[string]string{}
	if ns, ok := args["namespace"]; ok {
		filters["namespace"] = ns
	}
	if sev, ok := args["severity"]; ok {
		filters["severity"] = sev
	}
	if rt, ok := args["resource_type"]; ok {
		filters["resourceType"] = rt
	}

	limit := 20
	if v, ok := args["limit"]; ok {
		var l int64
		_, _ = fmt.Sscanf(v, "%d", &l)
		if l > 0 {
			limit = int(l)
			if limit > 100 {
				limit = 100
			}
		}
	}

	offset := 0
	if v, ok := args["offset"]; ok {
		var o int64
		_, _ = fmt.Sscanf(v, "%d", &o)
		if o > 0 {
			offset = int(o)
		}
	}

	alerts, err := s.diagnosisEngine.GetAlertStorage().GetActiveAlerts(ctx, filters)
	if err != nil {
		return "", fmt.Errorf("failed to get alerts: %w", err)
	}

	if len(alerts) == 0 {
		return "当前没有活跃告警", nil
	}

	total := len(alerts)
	if offset >= total {
		return fmt.Sprintf("当前共有 %d 条活跃告警，已超出分页范围", total), nil
	}

	end := offset + limit
	if end > total {
		end = total
	}
	alerts = alerts[offset:end]

	var lines []string
	for _, a := range alerts {
		lines = append(lines, fmt.Sprintf("[%s] %s/%s/%s - %s | fingerprint: %s",
			a.Routing.Severity, a.Namespace, a.ResourceType, a.ResourceName,
			a.Annotations["summary"], a.Fingerprint))
	}
	return fmt.Sprintf("活跃告警 (共%d条，当前显示%d-%d):\n%s\n\n💡 使用 get_alert_detail 查看详情时需要传 fingerprint 参数", total, offset+1, len(alerts)+offset, strings.Join(lines, "\n")), nil
}

func (s *Server) handleGetAlertDetail(ctx context.Context, args map[string]string) (string, error) {
	fingerprint := args["fingerprint"]
	if fingerprint == "" {
		return "", fmt.Errorf("fingerprint is required")
	}

	alert, err := s.diagnosisEngine.GetAlertStorage().GetAlertByFingerprint(ctx, fingerprint)
	if err != nil {
		return "", fmt.Errorf("alert not found: %w", err)
	}

	return fmt.Sprintf("[%s] %s\n资源: %s/%s/%s\n节点: %s\n摘要: %s\n业务: %s (团队:%s, 关键度:%s)",
		alert.Routing.Severity, alert.Labels["alertname"],
		alert.ResourceType, alert.ResourceName, alert.Namespace,
		alert.NodeName,
		alert.Annotations["summary"],
		alert.EnrichTags["businessApp"], alert.EnrichTags["team"], alert.EnrichTags["criticality"]), nil
}

func (s *Server) handleRunDiagnosis(ctx context.Context, args map[string]string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	req := diagnosis.DiagnosisRequest{
		Fingerprint: args["fingerprint"],
		Namespace:   args["namespace"],
		Resource:    args["resource"],
	}

	result, err := s.diagnosisEngine.Diagnose(ctx, req)
	if err != nil {
		return "", fmt.Errorf("diagnosis failed: %w", err)
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("诊断完成 (置信度: %d%%)。\n\n", int(maxConf(result.RootCauses)*100)))
	if result.Summary != "" {
		sb.WriteString(result.Summary + "\n\n")
	}
	if len(result.Remediations) > 0 {
		sb.WriteString("建议:\n")
		for i, r := range result.Remediations {
			if i >= 3 {
				break
			}
			sb.WriteString(fmt.Sprintf("- %s\n", r.Description))
		}
	}
	return sb.String(), nil
}

// handleInspectResource 检查资源实时状态。Pod 分支三态：API 存活输出实时详情；
// API NotFound 转 inspectDeletedPod 图历史取证；其余错误原样返回。
func (s *Server) handleInspectResource(ctx context.Context, args map[string]string) (string, error) {
	resourceType := args["resource_type"]
	resourceName := args["resource_name"]
	namespace := args["namespace"]

	if resourceType == "" || resourceName == "" {
		return "", fmt.Errorf("resource_type and resource_name are required")
	}
	if s.k8sClient == nil && s.dynamicClient == nil {
		return "", fmt.Errorf("k8s client not configured")
	}

	var result strings.Builder
	result.WriteString(fmt.Sprintf("=== %s/%s", resourceType, resourceName))
	if namespace != "" {
		result.WriteString(fmt.Sprintf(" (namespace: %s)", namespace))
	}
	result.WriteString(" ===\n\n")

	switch resourceType {
	case "Pod":
		pod, err := s.k8sClient.CoreV1().Pods(namespace).Get(ctx, resourceName, metav1.GetOptions{})
		if err != nil {
			if apierrors.IsNotFound(err) {
				// 三态区分：API 无此 Pod ≠ 查询失败。已删除（换镜像/重建）时图仍留存
				// 快照与历史事件，返回终态结论，避免模型换参数反复重试。
				return s.inspectDeletedPod(resourceName, namespace)
			}
			return "", fmt.Errorf("获取 Pod 失败: %w", err)
		}
		result.WriteString(fmt.Sprintf("状态: %s\n", pod.Status.Phase))
		result.WriteString(fmt.Sprintf("节点: %s\n", pod.Spec.NodeName))
		result.WriteString(fmt.Sprintf("重启策略: %s\n", pod.Spec.RestartPolicy))
		result.WriteString("\n容器状态:\n")
		for _, cs := range pod.Status.ContainerStatuses {
			ready := "NotReady"
			if cs.Ready {
				ready = "Ready"
			}
			result.WriteString(fmt.Sprintf("  - %s: %s, 镜像: %s, 重启: %d\n", cs.Name, ready, cs.Image, cs.RestartCount))
			if cs.State.Running != nil {
				result.WriteString(fmt.Sprintf("    运行中, 启动于: %s\n", cs.State.Running.StartedAt.Format(time.RFC3339)))
			}
			if cs.State.Waiting != nil {
				result.WriteString(fmt.Sprintf("    等待中: %s (原因: %s)\n", cs.State.Waiting.Reason, cs.State.Waiting.Message))
			}
			if cs.State.Terminated != nil {
				result.WriteString(fmt.Sprintf("    已终止: %s (退出码: %d)\n", cs.State.Terminated.Reason, cs.State.Terminated.ExitCode))
			}
		}
		if len(pod.Status.Conditions) > 0 {
			result.WriteString("\nPod 状态条件:\n")
			for _, cond := range pod.Status.Conditions {
				status := "True"
				if cond.Status != corev1.ConditionTrue {
					status = "False"
				}
				result.WriteString(fmt.Sprintf("  - %s: %s", cond.Type, status))
				if cond.Reason != "" {
					result.WriteString(fmt.Sprintf(" (%s)", cond.Reason))
				}
				if cond.Message != "" {
					result.WriteString(fmt.Sprintf(" - %s", cond.Message))
				}
				result.WriteString("\n")
			}
		}
		// 归属链与可修复性（图优先，回退 API）——镜像类故障定位父资源的关键
		if s.diagnosisEngine != nil {
			if chain := s.diagnosisEngine.GetTopologyQuerier().QueryOwnershipChain("Pod", resourceName, namespace); chain != nil && len(chain.Links) > 0 {
				result.WriteString("\n归属链（图）:\n")
				result.WriteString(diagnosis_svc.RenderOwnershipChain(chain))
			}
			// 历史 Events：图留存 API 侧 TTL 过期后的历史，取证价值高
			uid := s.diagnosisEngine.GetTopologyQuerier().ResolveUID("Pod", resourceName, namespace)
			if uid != "" {
				if events := s.diagnosisEngine.GetTopologyQuerier().QueryResourceEvents(uid, 15); len(events) > 0 {
					result.WriteString("\n事件（图，含历史）:\n")
					result.WriteString(diagnosis_svc.RenderEvents(events))
				}
			}
		}
		if len(pod.Spec.ImagePullSecrets) > 0 {
			var names []string
			for _, sec := range pod.Spec.ImagePullSecrets {
				names = append(names, sec.Name)
			}
			result.WriteString("\nimagePullSecrets: " + strings.Join(names, ",") + "\n")
		}

	case "Deployment":
		dep, err := s.k8sClient.AppsV1().Deployments(namespace).Get(ctx, resourceName, metav1.GetOptions{})
		if err != nil {
			return "", fmt.Errorf("获取 Deployment 失败: %w", err)
		}
		result.WriteString(fmt.Sprintf("期望副本: %d\n", *dep.Spec.Replicas))
		result.WriteString(fmt.Sprintf("就绪副本: %d\n", dep.Status.ReadyReplicas))
		result.WriteString(fmt.Sprintf("可用副本: %d\n", dep.Status.AvailableReplicas))
		result.WriteString(fmt.Sprintf("更新副本: %d\n", dep.Status.UpdatedReplicas))
		result.WriteString("\nDeployment 条件:\n")
		for _, cond := range dep.Status.Conditions {
			status := "True"
			if cond.Status != corev1.ConditionTrue {
				status = "False"
			}
			result.WriteString(fmt.Sprintf("  - %s: %s (%s)\n", cond.Type, status, cond.Reason))
		}

	case "Node":
		node, err := s.k8sClient.CoreV1().Nodes().Get(ctx, resourceName, metav1.GetOptions{})
		if err != nil {
			return "", fmt.Errorf("获取 Node 失败: %w", err)
		}
		result.WriteString("\nNode 状态:\n")
		for _, cond := range node.Status.Conditions {
			status := "True"
			if cond.Status != corev1.ConditionTrue {
				status = "False"
			}
			result.WriteString(fmt.Sprintf("  - %s: %s", cond.Type, status))
			if cond.Reason != "" {
				result.WriteString(fmt.Sprintf(" (%s)", cond.Reason))
			}
			if cond.Message != "" {
				result.WriteString(fmt.Sprintf(" - %s", cond.Message))
			}
			result.WriteString("\n")
		}
		result.WriteString(fmt.Sprintf("\n容量:\n  CPU: %s\n  内存: %s\n  Pod数: %s\n",
			node.Status.Capacity.Cpu(), node.Status.Capacity.Memory(), node.Status.Capacity.Pods()))

	case "StatefulSet":
		sts, err := s.k8sClient.AppsV1().StatefulSets(namespace).Get(ctx, resourceName, metav1.GetOptions{})
		if err != nil {
			return "", fmt.Errorf("获取 StatefulSet 失败: %w", err)
		}
		result.WriteString(fmt.Sprintf("期望副本: %d\n", *sts.Spec.Replicas))
		result.WriteString(fmt.Sprintf("就绪副本: %d\n", sts.Status.ReadyReplicas))
		result.WriteString(fmt.Sprintf("当前副本: %d\n", sts.Status.CurrentReplicas))

	case "DaemonSet":
		ds, err := s.k8sClient.AppsV1().DaemonSets(namespace).Get(ctx, resourceName, metav1.GetOptions{})
		if err != nil {
			return "", fmt.Errorf("获取 DaemonSet 失败: %w", err)
		}
		result.WriteString(fmt.Sprintf("期望节点数: %d\n", ds.Status.DesiredNumberScheduled))
		result.WriteString(fmt.Sprintf("就绪节点数: %d\n", ds.Status.NumberReady))
		result.WriteString(fmt.Sprintf("可用节点数: %d\n", ds.Status.NumberAvailable))

	default:
		// N1 步骤 4：任意 Kind 实时详情（cm/pvc/ingress/job/CRD…），Secret 强制脱敏。
		detail, derr := s.inspectLiveKind(ctx, resourceType, resourceName, namespace, args["api_group"], args["api_version"])
		if derr != nil {
			return "", derr
		}
		result.WriteString(detail)
		return result.String(), nil
	}

	if s.metricsQuerier != nil && resourceType != "Node" {
		result.WriteString("\n--- 指标数据 ---\n")
		metricsData, err := s.getMetricsForResource(ctx, resourceType, resourceName, namespace)
		if err == nil && metricsData != "" {
			result.WriteString(metricsData)
		} else {
			result.WriteString("(指标查询不可用)\n")
		}
	}

	return result.String(), nil
}

// inspectDeletedPod 处理 API NotFound 的 Pod：图三态判定（已删除有快照 / 图无记录），
// 返回终态结论而非错误，消除模型「查不到就换参数重试」的触发器。
func (s *Server) inspectDeletedPod(name, namespace string) (string, error) {
	var result strings.Builder
	result.WriteString(fmt.Sprintf("=== Pod/%s (namespace: %s) ===\n\n", name, namespace))

	if s.diagnosisEngine == nil {
		result.WriteString("Pod 在 K8s API 中不存在（可能已被删除或重建）。图查询不可用，无法取证。\n")
		result.WriteString("结论：这是终态，请勿换参数或换工具重复查询此 Pod。现存副本请查其所属工作负载。\n")
		s.logger.Info("inspect_resource pod_absent (no graph)", zap.String("pod", name), zap.String("namespace", namespace))
		return result.String(), nil
	}

	q := s.diagnosisEngine.GetTopologyQuerier()
	uid := q.ResolveUID("Pod", name, namespace)
	if uid == "" {
		result.WriteString("Pod 在 K8s API 中不存在，图中也无此 Pod 记录（可能已超出图留存期）。\n")
		result.WriteString("结论：无法取证，这是终态，请勿换参数或换工具重复查询此 Pod。若为控制器管理的 Pod，现存副本请查其所属工作负载。\n")
		s.logger.Info("inspect_resource pod_absent", zap.String("pod", name), zap.String("namespace", namespace))
		return result.String(), nil
	}

	result.WriteString("**Pod 已删除**（K8s API 无此 Pod，图留存历史快照）。常见于换镜像/滚动更新后旧 Pod 被替换。\n\n")
	if obj := q.FetchResourceDefine(uid); obj != nil {
		if detail, _ := diagnosis_svc.PodSnapshotDetail(obj); detail != "" {
			result.WriteString("删除前快照:\n" + detail + "\n")
		}
	}
	if chain := q.QueryDeletedOwnershipChain("Pod", name, namespace); chain != nil {
		result.WriteString("\n历史归属链（图）:\n")
		result.WriteString(diagnosis_svc.RenderOwnershipChain(chain))
	}
	if events := q.QueryResourceEvents(uid, 15); len(events) > 0 {
		result.WriteString("\n事件（图，含历史）:\n")
		result.WriteString(diagnosis_svc.RenderEvents(events))
	}
	result.WriteString("\n下一步（各查一次即可，勿重复）：历史日志用 get_pod_logs_es（按原 pod 名）；现存副本状态查上述 owner 工作负载。\n")
	s.logger.Info("inspect_resource pod_deleted_graph", zap.String("pod", name), zap.String("namespace", namespace), zap.String("uid", uid))
	return result.String(), nil
}

func (s *Server) getMetricsForResource(ctx context.Context, resourceType, resourceName, namespace string) (string, error) {
	switch resourceType {
	case "Pod":
		data, err := s.metricsQuerier.GetPodMetrics(ctx, namespace, resourceName)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(data, "", "  ")
		return string(b), nil
	case "Deployment":
		data, err := s.metricsQuerier.GetDeploymentMetrics(ctx, namespace, resourceName)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(data, "", "  ")
		return string(b), nil
	case "Node":
		data, err := s.metricsQuerier.GetNodeMetrics(ctx, resourceName)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(data, "", "  ")
		return string(b), nil
	case "StatefulSet":
		data, err := s.metricsQuerier.GetStatefulSetMetrics(ctx, namespace, resourceName)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(data, "", "  ")
		return string(b), nil
	case "DaemonSet":
		data, err := s.metricsQuerier.GetDaemonSetMetrics(ctx, namespace, resourceName)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(data, "", "  ")
		return string(b), nil
	case "Service":
		data, err := s.metricsQuerier.GetServiceMetrics(ctx, namespace, resourceName)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(data, "", "  ")
		return string(b), nil
	case "PersistentVolumeClaim", "PVC":
		data, err := s.metricsQuerier.GetPVCMetrics(ctx, namespace, resourceName)
		if err != nil {
			return "", err
		}
		b, _ := json.MarshalIndent(data, "", "  ")
		return string(b), nil
	default:
		return "", fmt.Errorf("unsupported resource type for metrics: %s (支持 Pod/Node/Deployment/StatefulSet/DaemonSet/Service/PersistentVolumeClaim)", resourceType)
	}
}

func (s *Server) handleGetInspectionReport(ctx context.Context, args map[string]string) (string, error) {
	if s.inspectionSvc == nil {
		return "巡检服务未启用", nil
	}

	report, err := s.inspectionSvc.GetLatestReport()
	if err != nil {
		return "", fmt.Errorf("获取巡检报告失败: %w", err)
	}

	if report == nil {
		return "暂无巡检报告，请先执行巡检", nil
	}

	data, _ := json.MarshalIndent(report, "", "  ")
	return string(data), nil
}

func (s *Server) handleListResources(ctx context.Context, args map[string]string) (string, error) {
	resourceType := args["resource_type"]
	if resourceType == "" {
		return "", fmt.Errorf("resource_type is required")
	}

	if !isValidResourceType(resourceType) {
		return "", fmt.Errorf("invalid resource type: %s", resourceType)
	}

	namespace := args["namespace"]
	nsClause := ""
	if namespace != "" {
		if !isValidNamespace(namespace) {
			return "", fmt.Errorf("invalid namespace: %s", namespace)
		}
		nsClause = fmt.Sprintf(` AND v.K8sResource.name_space == "%s"`, namespace)
	}

	limit := 20
	if v := args["limit"]; v != "" {
		_, _ = fmt.Sscanf(v, "%d", &limit)
		if limit < 1 {
			limit = 20
		} else if limit > 200 {
			limit = 200
		}
	}

	result, err := s.diagnosisEngine.GetGraphDB().Execute(
		fmt.Sprintf(`MATCH (v:K8sResource) WHERE v.K8sResource.kind == "%s" AND v.K8sResource.is_deleted == false%s RETURN v.K8sResource.name AS name, v.K8sResource.name_space AS namespace LIMIT %d`, resourceType, nsClause, limit),
	)
	if err != nil {
		return "", fmt.Errorf("failed to list resources: %w", err)
	}

	var resources []string
	if result != nil {
		for i := 0; i < result.GetRowSize() && i < limit; i++ {
			row, err := result.GetRowValuesByIndex(i)
			if err != nil {
				continue
			}
			name, _ := row.GetValueByColName("name")
			ns, _ := row.GetValueByColName("namespace")
			nameStr := ""
			nsStr := ""
			if name != nil {
				nameStr, _ = name.AsString()
			}
			if ns != nil {
				nsStr, _ = ns.AsString()
			}
			if nsStr != "" {
				resources = append(resources, fmt.Sprintf("%s/%s", nsStr, nameStr))
			} else {
				resources = append(resources, nameStr)
			}
		}
	}

	if len(resources) == 0 {
		return fmt.Sprintf("未找到 %s 资源", resourceType), nil
	}
	return fmt.Sprintf("%s 资源列表 (共%d条):\n%s", resourceType, len(resources), strings.Join(resources, "\n")), nil
}

func (s *Server) handleListK8sResources(ctx context.Context, args map[string]string) (string, error) {
	resourceType := args["resource_type"]
	if resourceType == "" {
		return "", fmt.Errorf("resource_type is required")
	}
	if s.k8sClient == nil {
		return "", fmt.Errorf("k8s client not configured")
	}

	namespace := args["namespace"]
	limit := 100
	if v := args["limit"]; v != "" {
		_, _ = fmt.Sscanf(v, "%d", &limit)
		if limit < 1 {
			limit = 100
		} else if limit > 500 {
			limit = 500
		}
	}

	var items []string

	switch resourceType {
	case "Pod":
		pods, err := s.k8sClient.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{Limit: int64(limit)})
		if err != nil {
			return "", fmt.Errorf("list pods failed: %w", err)
		}
		for _, p := range pods.Items {
			if p.Status.Phase == corev1.PodSucceeded || p.Status.Phase == corev1.PodFailed {
				continue
			}
			items = append(items, fmt.Sprintf("%s/%s (%s)", p.Namespace, p.Name, p.Status.Phase))
		}

	case "Deployment":
		deps, err := s.k8sClient.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{Limit: int64(limit)})
		if err != nil {
			return "", fmt.Errorf("list deployments failed: %w", err)
		}
		for _, d := range deps.Items {
			items = append(items, fmt.Sprintf("%s/%s (ready:%d/%d)", d.Namespace, d.Name, d.Status.ReadyReplicas, d.Status.Replicas))
		}

	case "Service":
		svcs, err := s.k8sClient.CoreV1().Services(namespace).List(ctx, metav1.ListOptions{Limit: int64(limit)})
		if err != nil {
			return "", fmt.Errorf("list services failed: %w", err)
		}
		for _, s := range svcs.Items {
			items = append(items, fmt.Sprintf("%s/%s (%s)", s.Namespace, s.Name, s.Spec.Type))
		}

	case "Node":
		nodes, err := s.k8sClient.CoreV1().Nodes().List(ctx, metav1.ListOptions{Limit: int64(limit)})
		if err != nil {
			return "", fmt.Errorf("list nodes failed: %w", err)
		}
		for _, n := range nodes.Items {
			ready := "NotReady"
			for _, c := range n.Status.Conditions {
				if c.Type == corev1.NodeReady && c.Status == corev1.ConditionTrue {
					ready = "Ready"
				}
			}
			items = append(items, fmt.Sprintf("%s (%s)", n.Name, ready))
		}

	case "StatefulSet":
		sts, err := s.k8sClient.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{Limit: int64(limit)})
		if err != nil {
			return "", fmt.Errorf("list statefulsets failed: %w", err)
		}
		for _, s := range sts.Items {
			items = append(items, fmt.Sprintf("%s/%s (ready:%d/%d)", s.Namespace, s.Name, s.Status.ReadyReplicas, s.Status.Replicas))
		}

	case "DaemonSet":
		ds, err := s.k8sClient.AppsV1().DaemonSets(namespace).List(ctx, metav1.ListOptions{Limit: int64(limit)})
		if err != nil {
			return "", fmt.Errorf("list daemonsets failed: %w", err)
		}
		for _, d := range ds.Items {
			items = append(items, fmt.Sprintf("%s/%s (ready:%d)", d.Namespace, d.Name, d.Status.NumberReady))
		}

	case "ReplicaSet":
		rsList, err := s.k8sClient.AppsV1().ReplicaSets(namespace).List(ctx, metav1.ListOptions{Limit: int64(limit)})
		if err != nil {
			return "", fmt.Errorf("list replicasets failed: %w", err)
		}
		for _, r := range rsList.Items {
			revision := r.Annotations["deployment.kubernetes.io/revision"]
			revInfo := ""
			if revision != "" {
				revInfo = fmt.Sprintf(" revision:%s", revision)
			}
			items = append(items, fmt.Sprintf("%s/%s (ready:%d/%d%s)", r.Namespace, r.Name, r.Status.ReadyReplicas, r.Status.Replicas, revInfo))
		}

	default:
		// 非内置 kind：当作 CRD 处理。用 discovery 解析真实 GVR，再从 watch 同步的 informer 取实例
		// （typed client 无法列任意 CRD；informer 由 watch 持续同步，数据等同实时）。
		factory := s.informerGetter()
		if factory == nil {
			return "", fmt.Errorf("unsupported resource type for K8s direct query: %s (内置支持 Pod/Deployment/Service/Node/StatefulSet/DaemonSet/ReplicaSet；CRD 需缓存就绪)", resourceType)
		}
		gvr, rerr := s.resolveCRDGVR(args["api_group"], resourceType, args["api_version"])
		if rerr != nil {
			return "", fmt.Errorf("unsupported resource type: %s（%v）", resourceType, rerr)
		}
		inf := factory.ForResource(gvr).Informer()
		if !inf.HasSynced() {
			syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if !cache.WaitForCacheSync(syncCtx.Done(), inf.HasSynced) {
				return "", fmt.Errorf("%s 缓存尚未同步完成，请稍后再试", resourceType)
			}
		}
		for _, obj := range inf.GetStore().List() {
			u, isU := obj.(*unstructured.Unstructured)
			if !isU {
				continue
			}
			if namespace != "" && u.GetNamespace() != namespace {
				continue
			}
			if u.GetDeletionTimestamp() != nil {
				continue
			}
			loc := u.GetName()
			if ns := u.GetNamespace(); ns != "" {
				loc = ns + "/" + u.GetName()
			}
			items = append(items, fmt.Sprintf("%s (%s)", loc, u.GetAPIVersion()))
			if len(items) >= limit {
				break
			}
		}
	}

	if len(items) == 0 {
		return fmt.Sprintf("K8s API 未找到 %s 资源", resourceType), nil
	}
	return fmt.Sprintf("%s 资源列表 (K8s API 实时,共%d条):\n%s", resourceType, len(items), strings.Join(items, "\n")), nil
}

func (s *Server) handleListResourcesFromCache(ctx context.Context, args map[string]string) (string, error) {
	resourceType := args["resource_type"]
	if resourceType == "" {
		return "", fmt.Errorf("resource_type is required")
	}
	if s.informerGetter == nil {
		return "", fmt.Errorf("本地缓存未就绪，请稍后重试或使用 list_k8s_resources")
	}
	factory := s.informerGetter()
	if factory == nil {
		return "", fmt.Errorf("本地缓存未就绪，请稍后重试或使用 list_k8s_resources")
	}

	namespace := args["namespace"]
	limit := 200
	if v := args["limit"]; v != "" {
		_, _ = fmt.Sscanf(v, "%d", &limit)
		if limit < 1 {
			limit = 200
		} else if limit > 1000 {
			limit = 1000
		}
	}

	gvr, ok := resourceTypeToGVR(resourceType)
	if !ok {
		// CRD 资源：通过 discovery 解析真实的 group/version/复数名。
		// 不能硬编码 Version:"v1"（如 K8sGPT 是 v1alpha1）也不能 ToLower+"s" 猜复数名。
		resolved, err := s.resolveCRDGVR(args["api_group"], resourceType, args["api_version"])
		if err != nil {
			return "", err
		}
		gvr = resolved
	}

	informer := factory.ForResource(gvr).Informer()
	if !informer.HasSynced() {
		// 首次查询该资源类型时 informer 是按需创建的，等待初始同步完成（最多 10 秒）
		syncCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if !cache.WaitForCacheSync(syncCtx.Done(), informer.HasSynced) {
			return "", fmt.Errorf("%s 缓存尚未同步完成，请稍后再试", resourceType)
		}
	}

	store := informer.GetStore()
	allItems := store.List()

	var items []string
	activeCount := 0
	for _, obj := range allItems {
		u := obj.(*unstructured.Unstructured).DeepCopy()
		if namespace != "" && u.GetNamespace() != namespace {
			continue
		}
		// 跳过正在删除中的资源（DeletionTimestamp 不为空）
		if u.GetDeletionTimestamp() != nil {
			continue
		}
		// 对于 Pod，跳过已终止的（Succeeded/Failed/Unknown）
		if resourceType == "Pod" {
			phase, found, _ := unstructured.NestedString(u.Object, "status", "phase")
			if found && (phase == "Succeeded" || phase == "Failed" || phase == "Unknown") {
				continue
			}
		}
		activeCount++
		status := "Running"
		phase, found, _ := unstructured.NestedString(u.Object, "status", "phase")
		if found && phase != "" {
			status = phase
		}
		items = append(items, fmt.Sprintf("%s/%s (%s)", u.GetNamespace(), u.GetName(), status))
		if len(items) >= limit {
			break
		}
	}

	if len(items) == 0 {
		nsHint := ""
		if namespace != "" {
			nsHint = "（命名空间: " + namespace + "）"
		}
		return fmt.Sprintf("缓存中未找到 %s 资源%s", resourceType, nsHint), nil
	}

	totalHint := ""
	if len(items) < activeCount {
		totalHint = fmt.Sprintf("，仅显示前%d条，共%d条", limit, activeCount)
	}
	return fmt.Sprintf("%s 资源列表 (本地缓存,共%d条%s):\n%s", resourceType, activeCount, totalHint, strings.Join(items, "\n")), nil
}

// resolveCRDGVR 通过 discovery 解析 CRD 的真实 GroupVersionResource（正确的 group、version、复数名）。
// apiGroup / explicitVersion 为空时不作过滤（按 Kind 全组搜索）。避免硬编码 v1 和 ToLower+"s" 猜复数名。
func (s *Server) resolveCRDGVR(apiGroup, kind, explicitVersion string) (schema.GroupVersionResource, error) {
	if s.k8sClient == nil {
		return schema.GroupVersionResource{}, fmt.Errorf("k8s client not configured，无法解析 CRD %s 的 GVR", kind)
	}
	// ServerPreferredResources 可能返回部分错误（个别 group 不可达），lists 仍可用，故不因 err 直接返回
	lists, discErr := s.k8sClient.Discovery().ServerPreferredResources()
	for _, l := range lists {
		gv, perr := schema.ParseGroupVersion(l.GroupVersion)
		if perr != nil {
			continue
		}
		if apiGroup != "" && gv.Group != apiGroup {
			continue
		}
		if explicitVersion != "" && gv.Version != explicitVersion {
			continue
		}
		for _, api := range l.APIResources {
			if !strings.EqualFold(api.Kind, kind) {
				continue
			}
			// 只要可 list 的主资源（跳过 status/scale 等子资源）
			if !api.Namespaced && apiGroup == "" && gv.Group == "" {
				continue
			}
			listable := false
			for _, v := range api.Verbs {
				if v == "list" {
					listable = true
					break
				}
			}
			if listable && !strings.Contains(api.Name, "/") {
				return gv.WithResource(api.Name), nil
			}
		}
	}
	if discErr != nil {
		return schema.GroupVersionResource{}, fmt.Errorf("discovery 未找到 CRD kind=%s (group=%s version=%s)，且部分发现失败: %v", kind, apiGroup, explicitVersion, discErr)
	}
	return schema.GroupVersionResource{}, fmt.Errorf("discovery 未找到 CRD kind=%s (group=%s version=%s)；请确认 api_group/api_version", kind, apiGroup, explicitVersion)
}

func resourceTypeToGVR(resourceType string) (schema.GroupVersionResource, bool) {
	return k8sgvr.ForKind(k8sgvr.NormalizeKind(resourceType))
}
func (s *Server) handleGetResourceMetrics(ctx context.Context, args map[string]string) (string, error) {
	if s.metricsQuerier == nil {
		return "", fmt.Errorf("metrics querier not configured")
	}

	resourceType := args["resource_type"]
	resourceName := args["resource_name"]
	namespace := args["namespace"]

	if resourceType == "" || resourceName == "" {
		return "", fmt.Errorf("resource_type and resource_name are required")
	}

	var results interface{}
	var err error

	switch resourceType {
	case "Pod":
		if namespace == "" {
			return "", fmt.Errorf("namespace is required for Pod")
		}
		results, err = s.metricsQuerier.GetPodMetrics(ctx, namespace, resourceName)
	case "Node":
		results, err = s.metricsQuerier.GetNodeMetrics(ctx, resourceName)
	case "Deployment":
		if namespace == "" {
			return "", fmt.Errorf("namespace is required for Deployment")
		}
		results, err = s.metricsQuerier.GetDeploymentMetrics(ctx, namespace, resourceName)
	case "StatefulSet":
		if namespace == "" {
			return "", fmt.Errorf("namespace is required for StatefulSet")
		}
		results, err = s.metricsQuerier.GetStatefulSetMetrics(ctx, namespace, resourceName)
	case "DaemonSet":
		if namespace == "" {
			return "", fmt.Errorf("namespace is required for DaemonSet")
		}
		results, err = s.metricsQuerier.GetDaemonSetMetrics(ctx, namespace, resourceName)
	case "Service":
		if namespace == "" {
			return "", fmt.Errorf("namespace is required for Service")
		}
		results, err = s.metricsQuerier.GetServiceMetrics(ctx, namespace, resourceName)
	case "PersistentVolumeClaim", "PVC":
		if namespace == "" {
			return "", fmt.Errorf("namespace is required for PersistentVolumeClaim")
		}
		results, err = s.metricsQuerier.GetPVCMetrics(ctx, namespace, resourceName)
	default:
		return "", fmt.Errorf("unsupported resource type: %s", resourceType)
	}

	if err != nil {
		return "", fmt.Errorf("failed to get metrics: %w", err)
	}

	data, _ := json.MarshalIndent(results, "", "  ")
	// 限制返回长度，避免 LLM 上下文溢出
	if len(data) > 2000 {
		return string(data[:2000]) + "\n...(已截断)", nil
	}
	return string(data), nil
}

func (s *Server) handleQueryMetricTimeseries(ctx context.Context, args map[string]string) (string, error) {
	if s.metricsQuerier == nil {
		return "", fmt.Errorf("metrics querier not configured")
	}

	expr := args["expr"]
	if expr == "" {
		return "", fmt.Errorf("expr is required")
	}

	start := parseInt64(args["start"], time.Now().Add(-1*time.Hour).Unix())
	end := parseInt64(args["end"], time.Now().Unix())
	step := parseInt64(args["step"], 60)

	results, err := s.metricsQuerier.QueryMetricTimeseries(ctx, expr, start, end, step)
	if err != nil {
		return "", fmt.Errorf("failed to query timeseries: %w", err)
	}

	data, _ := json.MarshalIndent(results, "", "  ")
	if len(data) > 2000 {
		return string(data[:2000]) + "\n...(已截断)", nil
	}
	return string(data), nil
}

func (s *Server) handleGetSystemHealth(ctx context.Context, args map[string]string) (string, error) {
	type healthResult struct {
		Status  string `json:"status"`
		Message string `json:"message,omitempty"`
	}

	if s.metricsQuerier == nil {
		result := healthResult{Status: "unhealthy", Message: "metrics querier not configured"}
		data, _ := json.Marshal(result)
		return string(data), nil
	}

	err := s.metricsQuerier.CheckHealth(ctx)
	if err != nil {
		result := healthResult{Status: "unhealthy", Message: err.Error()}
		data, _ := json.Marshal(result)
		return string(data), nil
	}

	result := healthResult{Status: "healthy"}
	data, _ := json.Marshal(result)
	return string(data), nil
}

func (s *Server) handleGetMetricCatalog(ctx context.Context, args map[string]string) (string, error) {
	if s.metricsQuerier == nil {
		return "", fmt.Errorf("metrics querier not configured")
	}

	catalog, err := s.metricsQuerier.GetMetricCatalog(ctx, false, true)
	if err != nil {
		return "", fmt.Errorf("failed to get metric catalog: %w", err)
	}

	data, _ := json.Marshal(catalog)
	if len(data) > 2000 {
		return string(data[:2000]) + "\n...(已截断，可使用 query_metric_timeseries 查询具体指标)", nil
	}
	return string(data), nil
}

func maxConf(causes []diagnosis.RootCause) float64 {
	var m float64
	for _, c := range causes {
		if c.Confidence > m {
			m = c.Confidence
		}
	}
	return m
}

func parseInt64(s string, defaultValue int64) int64 {
	if s == "" {
		return defaultValue
	}
	var result int64
	_, _ = fmt.Sscanf(s, "%d", &result)
	if result == 0 {
		return defaultValue
	}
	return result
}

func (s *Server) GetGraphDB() interfaces.GraphDB {
	return s.diagnosisEngine.GetGraphDB()
}

func (s *Server) GetAlertStorage() alert_interfaces.AlertProcessor {
	return s.diagnosisEngine.GetAlertStorage()
}

// handleGetPodLogs 拉取 Pod live 日志。Pod 已删除（NotFound）时返回终态成功结果
// 引导 ES 历史日志，而非可重试错误——避免模型对已删除 Pod 反复换参数查询。
func (s *Server) handleGetPodLogs(ctx context.Context, args map[string]string) (string, error) {
	ns := args["namespace"]
	pod := args["pod_name"]
	if ns == "" || pod == "" {
		return "", fmt.Errorf("namespace and pod_name are required")
	}
	container := args["container"]
	tail := int64(200)
	if v := args["tail_lines"]; v != "" {
		var t int64
		_, _ = fmt.Sscanf(v, "%d", &t)
		if t > 0 {
			tail = t
		}
	}
	if s.k8sClient == nil {
		return "", fmt.Errorf("k8s client not configured")
	}

	// 未指定容器时，自动获取 Pod 的第一个容器名
	if container == "" {
		podObj, err := s.k8sClient.CoreV1().Pods(ns).Get(ctx, pod, metav1.GetOptions{})
		if err != nil {
			return "", fmt.Errorf("获取 Pod 信息失败: %w", err)
		}
		if len(podObj.Spec.Containers) == 0 {
			return "", fmt.Errorf("pod %s/%s 没有容器", ns, pod)
		}
		container = podObj.Spec.Containers[0].Name
	}

	req := s.k8sClient.CoreV1().Pods(ns).GetLogs(pod, &corev1.PodLogOptions{
		Container: container,
		TailLines: &tail,
	})
	body, err := req.DoRaw(ctx)
	if err != nil {
		errMsg := err.Error()
		if strings.Contains(errMsg, "not found") || strings.Contains(errMsg, "NotFound") {
			// 终态结论而非可重试错误：Pod 已删除时 live 日志必然不存在，引导 ES 历史日志
			return fmt.Sprintf("Pod %s/%s 在 K8s API 中不存在（可能已删除/重建），live 日志无法获取。这是终态，请勿重试本工具；历史日志请用 get_pod_logs_es（按原 pod 名，查一次即可），Pod 历史状态用 inspect_resource（自动回退图历史）。", ns, pod), nil
		}
		if strings.Contains(errMsg, "forbidden") || strings.Contains(errMsg, "Forbidden") || strings.Contains(errMsg, "unknown reason") {
			hint := ""
			if container == "" {
				hint = "。提示：未指定容器名可能导致此错误，请尝试指定 container 参数（如 container=kafka）"
			}
			return "", fmt.Errorf("K8s 无法获取 Pod 日志（权限不足或 API 拒绝）%s", hint)
		}
		return "", fmt.Errorf("K8s API 获取日志失败: %s", errMsg)
	}
	result := string(body)
	if len(result) > 4000 {
		result = "...(已截断)\n" + result[len(result)-4000:]
	}
	return result, nil
}

func (s *Server) handleGetPodLogsES(ctx context.Context, args map[string]string) (string, error) {
	if s.logQuerier == nil {
		return "", fmt.Errorf("log querier not configured")
	}
	ns := args["namespace"]
	pod := args["pod_name"]
	if ns == "" || pod == "" {
		return "", fmt.Errorf("namespace and pod_name are required")
	}
	sinceMin := parseInt64(args["since_minutes"], 30)
	tail := int(50)
	if v := args["tail"]; v != "" {
		var t int64
		_, _ = fmt.Sscanf(v, "%d", &t)
		if t > 0 {
			tail = int(t)
		}
	}
	entries, err := s.logQuerier.GetPodLogs(ctx, ns, pod, args["container"], int(sinceMin), tail)
	if err != nil {
		errMsg := err.Error()
		if strings.Contains(errMsg, "connection refused") || strings.Contains(errMsg, "dial tcp") {
			return "", fmt.Errorf("elasticsearch 连接失败：无法连接到配置地址。请检查 config.yaml 中 elasticsearch.addresses 配置是否正确且 ES 已启动")
		}
		if strings.Contains(errMsg, "404") || strings.Contains(errMsg, "not found") {
			return "", fmt.Errorf("ES 中未找到 %s/%s 的日志记录 (最近 %d 分钟)", ns, pod, sinceMin)
		}
		return "", fmt.Errorf("elasticsearch 查询日志失败: %w", err)
	}
	data, _ := json.Marshal(entries)
	result := string(data)
	if len(result) > 4000 {
		result = result[:4000] + "\n...(已截断)"
	}
	return result, nil
}

func (s *Server) handleSearchLogs(ctx context.Context, args map[string]string) (string, error) {
	if s.logQuerier == nil {
		return "", fmt.Errorf("log querier not configured")
	}
	query := args["query"]
	if query == "" {
		return "", fmt.Errorf("query is required")
	}
	sinceMin := int(30)
	if v := args["since_minutes"]; v != "" {
		var t int64
		_, _ = fmt.Sscanf(v, "%d", &t)
		if t > 0 {
			sinceMin = int(t)
		}
	}
	maxResults := int(20)
	if v := args["max_results"]; v != "" {
		var t int64
		_, _ = fmt.Sscanf(v, "%d", &t)
		if t > 0 {
			maxResults = int(t)
		}
	}
	entries, err := s.logQuerier.SearchLogs(ctx, query, args["namespace"], sinceMin, maxResults)
	if err != nil {
		errMsg := err.Error()
		if strings.Contains(errMsg, "connection refused") || strings.Contains(errMsg, "dial tcp") {
			return "", fmt.Errorf("elasticsearch 连接失败：无法连接到配置地址。请检查 config.yaml 中 elasticsearch.addresses 配置是否正确且 ES 已启动")
		}
		return "", fmt.Errorf("elasticsearch 关键词搜索失败: %w", err)
	}
	data, _ := json.Marshal(entries)
	result := string(data)
	if len(result) > 4000 {
		result = result[:4000] + "\n...(已截断)"
	}
	return result, nil
}

func (s *Server) handleGetErrorLogs(ctx context.Context, args map[string]string) (string, error) {
	if s.logQuerier == nil {
		return "", fmt.Errorf("log querier not configured")
	}
	ns := args["namespace"]
	if ns == "" {
		return "", fmt.Errorf("namespace is required")
	}
	sinceMin := int(30)
	if v := args["since_minutes"]; v != "" {
		var t int64
		_, _ = fmt.Sscanf(v, "%d", &t)
		if t > 0 {
			sinceMin = int(t)
		}
	}
	entries, err := s.logQuerier.GetErrorLogs(ctx, ns, sinceMin)
	if err != nil {
		return "", fmt.Errorf("failed to get error logs: %w", err)
	}
	data, _ := json.Marshal(entries)
	result := string(data)
	if len(result) > 4000 {
		result = result[:4000] + "\n...(已截断)"
	}
	return result, nil
}

// searchSimilarCasesDef 按 embedder 可用性条件声明工具能力：
// 有 embedder 才 advertise query 参数，避免工具描述承诺实际不兑现的能力（误导 LLM）。
func (s *Server) searchSimilarCasesDef() diagnosis.ToolDefinition {
	params := []diagnosis.ParamDef{
		{Name: "fingerprint", Required: false, Description: "告警指纹（按指纹检索相似案例）"},
		{Name: "limit", Required: false, Description: "最大结果数（默认5）"},
	}
	desc := "使用向量相似度搜索历史故障案例，查找过去的事件和解决方案。支持按告警指纹（fingerprint）检索。"
	if s.embedder != nil {
		params = append(params, diagnosis.ParamDef{Name: "query", Required: false, Description: "自然语言搜索查询（如 'Redis 连接池耗尽'）"})
		desc += " 也支持自然语言查询（query）。"
	}
	return diagnosis.ToolDefinition{Name: "search_similar_cases", Description: desc, Parameters: params}
}

func (s *Server) handleSearchSimilarCases(ctx context.Context, args map[string]string) (string, error) {
	if s.vectorRetriever == nil {
		return "", fmt.Errorf("vector retriever not configured (requires PostgreSQL with pgvector)")
	}

	fingerprint := args["fingerprint"]
	query := args["query"]
	limit := 5
	if v := args["limit"]; v != "" {
		var l int64
		_, _ = fmt.Sscanf(v, "%d", &l)
		if l > 0 && l <= 20 {
			limit = int(l)
		}
	}

	if fingerprint != "" {
		results, err := s.vectorRetriever.SearchSimilarByFingerprint(ctx, fingerprint, limit)
		if err != nil {
			return "", fmt.Errorf("similar case search failed: %w", err)
		}
		if len(results) == 0 {
			return "未找到相似的历史故障案例", nil
		}
		data, _ := json.Marshal(results)
		return string(data), nil
	}

	if query != "" {
		// B：未接 embedder 时诚实报错（不再返回貌似能力说明的占位文案误导 LLM）
		if s.embedder == nil {
			return "", fmt.Errorf("自然语言检索未启用（缺少 embedding 模型），请改用 fingerprint 参数按指纹检索")
		}
		// A：query 转向量后走真实相似度检索
		emb, err := s.embedder.GenerateEmbedding(ctx, query)
		if err != nil {
			return "", fmt.Errorf("query embedding failed: %w", err)
		}
		if len(emb) == 0 {
			return "", fmt.Errorf("embedding 模型返回空向量，无法检索")
		}
		results, err := s.vectorRetriever.SearchSimilarCases(ctx, emb, limit, 0.7)
		if err != nil {
			return "", fmt.Errorf("similar case search failed: %w", err)
		}
		if len(results) == 0 {
			return "未找到相似的历史故障案例", nil
		}
		data, _ := json.Marshal(results)
		return string(data), nil
	}

	return "", fmt.Errorf("fingerprint or query is required")
}

func (s *Server) handleListAlerts(ctx context.Context, args map[string]string) (string, error) {
	filters := map[string]string{}
	if ns, ok := args["namespace"]; ok {
		filters["namespace"] = ns
	}
	if sev, ok := args["severity"]; ok {
		filters["severity"] = sev
	}
	if rt, ok := args["resource_type"]; ok {
		filters["resourceType"] = rt
	}

	limit := 10
	if v, ok := args["limit"]; ok {
		var l int64
		_, _ = fmt.Sscanf(v, "%d", &l)
		if l > 0 && l <= 20 {
			limit = int(l)
		}
	}

	alerts, err := s.diagnosisEngine.GetAlertStorage().GetActiveAlerts(ctx, filters)
	if err != nil {
		return "", fmt.Errorf("获取告警列表失败: %w", err)
	}

	if len(alerts) == 0 {
		return "当前没有活跃告警", nil
	}

	if len(alerts) > limit {
		alerts = alerts[:limit]
	}

	var lines []string
	for _, a := range alerts {
		summary := a.Annotations["summary"]
		if summary == "" {
			summary = "无摘要"
		}
		lines = append(lines, fmt.Sprintf("[%s] %s | 资源: %s/%s/%s | 摘要: %s | fingerprint: %s",
			a.Routing.Severity, a.Labels["alertname"],
			a.Namespace, a.ResourceType, a.ResourceName,
			summary, a.Fingerprint))
	}
	return fmt.Sprintf("活跃告警列表 (共%d条):\n%s", len(alerts), strings.Join(lines, "\n")), nil
}

func (s *Server) GetEinoToolDefsAndHandlers() map[string]diagnosis_svc.ToolDefAndHandler {
	result := make(map[string]diagnosis_svc.ToolDefAndHandler)
	for _, td := range s.ListTools() {
		if handler, ok := s.tools[td.Name]; ok {
			result[td.Name] = diagnosis_svc.ToolDefAndHandler{
				Description: td.Description,
				Params:      td.Parameters,
				Handler:     diagnosis_svc.ToolHandler(handler),
			}
		}
	}
	return result
}

func (s *Server) handleGenerateRetrospective(ctx context.Context, args map[string]string) (string, error) {
	fingerprint := args["fingerprint"]
	if fingerprint == "" {
		return "", fmt.Errorf("fingerprint is required")
	}
	if s.retroGen == nil {
		return "", fmt.Errorf("retrospective generator not configured")
	}
	// 防重：同 fingerprint 已有报告默认返回旧报告，避免反复 generate 产出多版错误结论。
	if s.retroFetcher != nil && !strings.EqualFold(args["regenerate"], "true") {
		if existing, err := s.retroFetcher(ctx, fingerprint); err == nil && existing != nil {
			var report retro_model.PostmortemReport
			if json.Unmarshal([]byte(existing.ReportJSON), &report) == nil {
				out, _ := json.Marshal(map[string]interface{}{
					"report_id":  report.ID,
					"existing":   true,
					"root_cause": report.RootCause.Final,
					"resolution": report.Resolution.Final,
					"message":    "该告警已有复盘报告，返回现有报告；内容有误请用 update_retrospective 修正，确需重生成传 regenerate=true",
				})
				return string(out), nil
			}
		}
	}
	return s.retroGen(ctx, fingerprint)
}

// handleUpdateRetrospective 对话内修正复盘报告：身份门禁 operator+，UpdatedBy 记登录用户。
func (s *Server) handleUpdateRetrospective(ctx context.Context, args map[string]string) (string, error) {
	fingerprint := args["fingerprint"]
	if fingerprint == "" {
		return "", fmt.Errorf("fingerprint is required")
	}
	if s.retroUpdater == nil {
		return "", fmt.Errorf("retrospective updater not configured")
	}
	id, ok := ToolIdentityFrom(ctx)
	if !ok {
		return "", fmt.Errorf("update_retrospective 需要登录用户身份（当前调用无身份）")
	}
	if !id.CanWriteReports() {
		return "", fmt.Errorf("update_retrospective 需要 operator 及以上角色（当前 %s）", id.Role)
	}
	req := retro_svc.UpdatePostmortemRequest{UpdatedBy: id.UserUUID, Reason: args["reason"]}
	if v := args["root_cause"]; v != "" {
		req.RootCause = &v
	}
	if v := args["resolution"]; v != "" {
		req.Resolution = &v
	}
	if v := args["lessons_learned"]; v != "" {
		req.LessonsLearned = strings.Split(v, "|")
	}
	if req.RootCause == nil && req.Resolution == nil && req.LessonsLearned == nil {
		return "", fmt.Errorf("至少提供一个修正字段（root_cause/resolution/lessons_learned）")
	}
	if req.Reason == "" {
		return "", fmt.Errorf("reason is required（说明修正依据）")
	}
	return s.retroUpdater(ctx, fingerprint, req)
}

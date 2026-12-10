# 项目架构 / Project Architecture

> **核实基线**：2026-12-09 工作区代码（`develop`，HEAD `85e92d4`；前次全面核实 2026-11-12 `913d6e7`，见 [evaluation-report-2026-11-12.md](evaluation-report-2026-11-12.md)）。本文所有分层、流程、路由、配置项均对照源码核实，括号内为实现位置。
> **定位**：面向新加入的开发者与运维，说明「代码怎么分层、请求怎么流动、配置从哪里来」。功能清单与使用方式见 [README.md](../README.md)，安全控制清单见 [SECURITY.md](../SECURITY.md)，演进思考见 [evolution.md](evolution.md)。
> **维护约定**：架构调整、数据流变更、路由增删必须同步更新本文（见 `.agents/AGENTS.md`）。

---

## 1. 分层架构与依赖方向

```
                 ┌──────────────────────────────────────────────┐
   浏览器 / CLI   │  view/ (Vue3 ESM + Vite 多页)  cmd/mutongctl  │
                 └───────────────────┬──────────────────────────┘
                                     │ HTTP / WebSocket / SSE
                 ┌───────────────────▼──────────────────────────┐
   接入层         │  controllers/  Gin handler + 中间件           │
                 │  auth / casbin / webhook 验签 / 限流 / 路由    │
                 └───────────────────┬──────────────────────────┘
                                     │ 调用接口，不反向依赖
                 ┌───────────────────▼──────────────────────────┐
   业务层         │  services/  alert · diagnosis · executor ·    │
                 │  inspection · mcp · retrospective · auth ·    │
                 │  terminal · logsearch · prometheus · trace    │
                 └───────────────────┬──────────────────────────┘
                                     │ 依赖抽象
                 ┌───────────────────▼──────────────────────────┐
   契约层         │  interfaces/  Logger · GraphDB · MessageQueue │
                 │  Cache · LLMProvider · Executor · *Querier    │
                 └───────────────────▲──────────────────────────┘
                                     │ 实现（适配器）
                 ┌───────────────────┴──────────────────────────┐
   基础设施       │  config/  装配 + 适配器（adapters.go）         │
                 │  PostgreSQL · NebulaGraph · Kafka · BigCache  │
                 │  Redis · K8s client-go · zap                  │
                 └──────────────────────────────────────────────┘

   横切：models/（数据结构 + GORM 表）  pkg/（ngql sanitizer、safe goroutine）
   装配：cmd/main.go 唯一负责把上述各层接起来
```

**依赖规则（核实自 import 关系）**

| 规则 | 说明 |
|------|------|
| `controllers` → `services` / `interfaces` / `models` | handler 只做参数校验、鉴权上下文提取、调用服务、序列化响应 |
| `services` → `interfaces` / `models` / `pkg` | 服务面向接口编程（`interfaces.Logger`、`interfaces.GraphDB` 等），便于 mock |
| `config` → `services` + `interfaces` | **唯一的反向装配点**：`config/adapters.go` 把 zap/Nebula/Kafka/BigCache 适配成接口；`config.InitAlertService` / `InitInspectionService` / `GetLLMProvider` 直接构造服务实例 |
| `cmd/main.go` → 全部 | 组装根：配置 → 服务 → 控制器 → 路由 → 后台协程 → 优雅退出 |
| `models` 不依赖 `services` | 纯数据结构 + GORM 标签，按模块分包 |
| `pkg` 不依赖业务 | `pkg/ngql`（nGQL 字符串字面量 sanitizer）、`pkg/safe`（带 recover + 堆栈的 goroutine 封装） |

> 注意：`config` 依赖 `services` 是有意为之的装配集中化，不是循环依赖——`services` 只依赖 `interfaces`，不 import `config` 的具体实现（例外：`services/search` 接收 `config.TavilyConfig` / `config.GitHubConfig` 值对象作为参数）。

---

## 2. 目录职责表

| 目录 | 职责 | 关键文件 |
|------|------|----------|
| `cmd/` | 可执行入口 | `main.go`（Web 服务装配）、`mutongctl/`（CLI，21 个命令模块）、`resetadmin/`（管理员重置）、`mergebizapp/`（BusinessApp 顶点合并维护命令） |
| `controllers/` | HTTP 接入层：路由注册、中间件、请求/响应 shaping | `auth_middleware.go`、`casbin_middleware.go`、`webhook_verifier.go`、`rate_limiter.go`、`diagnosis_controller.go`、`oauth2/`（authorize/token/introspect/discovery/device） |
| `services/` | 业务逻辑 | `alert/`（enricher→suppressor→router→notifier）、`diagnosis/`（引擎 + Eino Agent + 混合检索 + sanitizer）、`executor/`（自愈执行 + 验证回滚 + 自动诊断管道）、`inspection/`、`mcp/`、`retrospective/`、`auth/`、`terminal/`、`search/`、`logsearch/`、`prometheus/`、`trace/`、`audit/`、`prompt/`、`httpclient/` |
| `services/*.go`（根） | K8s 资源与拓扑核心 | `k8sresource_service.go`、`k8sresource_collector.go`（Informer→Kafka）、`k8sresource_kafka.go`（消费→Nebula）、`k8sresource_nebula.go`（nGQL 写入/边清理）、`k8sresource_relationships.go`、`business_label_syncer.go`、`trace_topology_syncer.go`、`flow_topology_syncer.go`、`resource_cache.go`、`query_builder.go`、`getResource.go`（Secret 脱敏） |
| `models/` | 数据结构与持久化模型 | `user.go`、`api_token.go`、`service_account.go`、`role.go`、`k8s_models.go`；子包 `alert/ audit/ diagnosis/ executor/ inspection/ oauth2/ retrospective/` |
| `interfaces/` | 依赖反转契约 | `dependencies.go`（Logger/GraphDB/MessageQueue/Cache）、`llm_provider.go`、`executor.go`、`inspection.go`、`log_querier.go`、`metrics_querier.go`、`trace_querier.go`、`request_context.go`、`alert/` |
| `config/` | 配置加载 + 基础设施装配 + 适配器 | `config_base.go`（`Config` 结构体）、`config.go`（加载/初始化/默认值）、`adapters.go`、`sanitizer_config.go`、`hpa_templates.json` |
| `configs/` | 运行时 YAML（`config.*.yaml` + `.example` 模板） | 见 §5；子目录 `profiles/`、`prompts/`、`rules/inspection/`、`casbin_model.conf` |
| `pkg/` | 可复用基础库 | `ngql/sanitizer.go`、`safe/safe.go` |
| `view/` | 前端（Vue 3 ESM + Vite 多页，无 SFC）；B 风格暗色运维台，左侧边栏导航 | `src/components/nav.config.js`（导航单一真源）、`src/styles/`（tokens 原始层 + theme.light/dark 语义层 + components 组件层）、`src/styles/theme.js`（canvas/G6/xterm 唯一取色通道）、`vite.config.js`（17 个 HTML 入口 + 默认暗色引导脚本） |
| `scripts/` | 运维脚本 | `schema.ngql`（Nebula DDL）、`init_postgres.sh`、`init_es_template.sh`、`update_nebula.sh`、`smoke_test.sh` |
| `deploy/` | 部署配套 | Beyla / OTel Collector Helm values、`entrypoint.sh`、`Dockerfile`、`grafana/mutong-dashboard.json`（Mutong 自身监控看板，uid `mutong-self`） |
| `docs/` | 设计与规划文档 | 本文、`ngql.md`、`mutongctl-usage.md`、`TODO.md`、`remediation-plan.md`、`business-topology-plan.md`、`external-search-plan.md`、`graph-first-remediation-plan.md`（读图写 API 修复工具链）、`openviking-shared-memory-plan.md`（OpenViking 记忆单向共享）、`ui-style-b-migration-plan.md`（B 风格迁移与 token 规格）、`evolution.md` |

---

## 3. 启动装配顺序（`cmd/main.go`）

1. `GOMAXPROCS`（`MUTONG_MAX_PROCS` 可覆盖）→ `config.NewConfig(-c configs/)`：加载 YAML → `SetDefaultConfig()`（日志 → 资源画像 → BigCache → 环境变量覆盖 → 基础设施 → 各类默认值）。
2. `startDiagnostics`：`--scope-server-addr` 启用 Pyroscope、`--gops` 启用 gops；两者失败都只记日志，不阻断启动。
3. `initOAuth2`：构造 fosite provider + Redis 客户端（`MUTONG_REDIS_ADDR` 优先，其次 `diagnosis.session.redis`）。
4. `resolveSessionSecret`：`MUTONG_SESSION_SECRET` → `auth.global_secret` → `MUTONG_SESSION_SECRET_FILE`（默认 `data/session_secret`）→ 新生成 32 字节并以 0600 落盘。
5. `initializeServices`：RoleService / UserService / K8sResoureService / AlertService / BusinessLabelSyncer / TraceTopologySyncer / FlowTopologySyncer。
6. `initializeControllers` + `InitCollectWithContext`：启动 Informer 采集协程与 Kafka 消费协程。
7. `InitInspectionService` + `Start()`：Cron 调度巡检。
8. `initializeGin`：`registerHealthz`（**先于中间件链**）→ `setupMiddleware` → 静态资源 → OAuth2/OIDC/auth 路由 → Casbin 初始化 → 各业务控制器 → 诊断引擎/执行器/自动诊断管道/复盘服务。
9. 启动 HTTP Server（`MUTONG_ADDR` / `MUTONG_PORT` 可覆盖 `server.address/port`），注册 SIGINT/SIGTERM 优雅退出：停采集、执行器、诊断引擎、会话管理、自动诊断、终端清理，再 `srv.Shutdown`。

---

## 4. 关键流程

### 4.1 告警接入 → 诊断 → 执行提案 / 自动执行

```
Alertmanager / 外部系统
   │ POST /api/v1/alerts/webhook        POST /api/v1/alerts/external/:source
   ▼
[AuthMiddleware] 来源 IP 白名单（MUTONG_WEBHOOK_TRUSTED_IPS，可选）
[WebhookSignatureMiddleware]
   • webhook：HMAC-SHA256(secret, 时间戳头值 + "\n" + 原始 body)，hex 小写比对
     头：X-Alertmanager-Signature / X-Alertmanager-Timestamp；时间窗 ±300s；
     签名重放拒绝（进程内存）；body 上限 1MB（超限 413）；
     未设 MUTONG_WEBHOOK_SECRET 时默认拒绝，除非 MUTONG_WEBHOOK_ALLOW_UNSIGNED=true
   • external：X-Alert-Token 常量时间比对，或依赖 IP 白名单；两者都未配置则拒绝
   ▼
AlertService.Process → processSingleAlert（并发处理每条告警；单批整体 deadline 8s，
   到点返回已完成部分、未完成 worker 后台继续落库，保证 webhook 回复不超 AM 通知超时）
   enricher.Enrich(失败降级；图库查询走 ExecuteWithTimeout 1.5s 服务端上限)
   → suppressor.CheckSuppression → router.Route
   → storage.Save → aggregator.Add → notifier.Notify（未抑制时）
   → go autoDiagnosisPipeline.OnAlertProcessed

**锁序约定（2026-12-10 死锁修复）**：suppressor 的 activeMu → indexMu 为唯一合法嵌套顺序；
checkCausalSuppression 先在 activeMu 读锁内快照下游指纹再读活跃表，禁止持 indexMu 反向取
activeMu（旧实现交叉等锁致 worker 永久挂起、webhook 不回复、AM 丢弃 resolved）。

**状态对账（alert.reconcile，2026-12-10 新增）**：以 vmalert remoteWrite 落入 VM 的
`ALERTS{alertstate="firing"}` 为权威活跃集，定时（intervalSec，默认 60s）比对本地 firing；
身份键 alertname|namespace|pod|container|cluster 不在权威集且静默超 graceMin（默认 10min）
者标 resolved（兜底发送端漏发/丢弃恢复）。权威集查询失败或为空时不做任何标记。
prometheusUrl 空回退 prometheus.url；enabled=false 关闭。

抑制检查顺序（suppressor.CheckSuppression）：severity 豁免 → criticality 豁免
   → 拓扑路径抑制 → 声明式规则（routing.inhibition.rules：source/target 条件
   + ${source.xxx} 变量 + topologyScope + timeWindow，first match wins）
   → 因果链抑制（BusinessApp 索引）。规则抑制决策落 inhibition_records 审计表。
   拓扑路径按身份跳自身（Node/Owner 父节点都受检，修 Owner 漏压）；Node 父告警只认
   Node 自身（兄弟 Pod 不互压）；same_owner 要求同 ns、calls_app 按应用实例 (name,ns)
   匹配（BusinessAppRef 含 Namespace，enrichBizCalls/QueryBusinessAppCalls 填充）。
   活跃集老化与抑制源新鲜度按 LastReceivedAt（最近收到 firing）判定，长燃根因持续重发
   即持续抑制；默认 timeWindowSeconds=14400 / maxAlertAgeMinutes=360 覆盖 AM 重发间隔。
   抑制**计数与审计按 fingerprint 去重**（`AlertService.markSuppressed`）：同一告警持续被抑制
   只计一次、落一条 inhibition_records（AM 10s 重发不重复累计）；收到非抑制状态（含 resolved）
   清除记录，恢复后再被抑制计新事件。状态页「抑制告警数」即此去重口径。
**指标 series 启动预发布**：Prometheus GaugeVec/CounterVec 惰性创建 series，重启后无新事件期间
`/metrics` 会缺 series（面板 No data 而非 0）。`StartStatsSync` 启动即从存储发布 `alerts_active`
gauge，`loadStatsFromDB` 以 0 增量预创建 received/suppressed/notified counter series。
P1 新增指标（2026-12-04）：`alerts_processed_total`（走完处理的告警数，含降级继续；与 received 差额=panic 丢弃）、
`alerts_process_errors_total{stage}`（stage=enrich/suppress/route/save/notify/panic，计「降级继续」的阶段失败，非中断）、
`webhook_invalid_total{reason}`（reason=untrusted_ip/bad_signature/replay/body_too_large/bad_payload/external_unauthorized，
controllers 拒绝分支经 `alert.RecordWebhookInvalid` 计数）、`diagnosis_total{path="chat"}` 与
`diagnosis_duration_seconds{path="chat"}`（界面 AI 对话完成埋点，两条 provider 分支都覆盖；不记 confidence）、
`topology_sync_errors_total` / `topology_sync_duration_seconds`（ForceSyncResources 每轮口径，不计单条写边失败；informer 未就绪的启动中止只记日志不计 errors），
`executor_pending_plans`（待审批计划 gauge，30s 从审计存储 CountPending 刷新，启动即 0）。
以上 CounterVec 封闭枚举全部启动预创建零值序列。
2026-12-10 新增：`alert_webhook_in_flight`（在途 webhook 批次 gauge，持续 >0 = handler 挂死）、
`alert_webhook_deadline_exceeded_total`（触整体 deadline 返回部分结果的批次计数）；
`alerts_process_errors_total{stage}` 枚举增加 deadline。
P2 LLM 与工具指标（2026-12-04）：`llm_calls_total{origin,result}`（origin=chat/diagnosis/postmortem/other，result=success/error，
Eino `TokenTrackingChatModel` 与 HTTP provider 各调用出口统一埋点，覆盖界面对话、自动诊断与复盘；启动预创建 8 条零值序列）、
`llm_tokens_total{token_type}`（input/output，只累加响应真实 usage，
Eino Generate/Stream 与 HTTP provider 均覆盖；只要服务端已返回 usage 就记录，无论最终成败；无 usage 不估算）、
`llm_call_duration_seconds`（单次模型调用全流耗时，含失败）、`agent_iterations`（一次 Agent 运行内模型
调用轮数，含重试，每次运行 Observe 一次）、`tool_calls_total{tool,result}` 与
`tool_call_duration_seconds{tool}`（覆盖 MCP `ExecuteTool` 与 Eino `MCPToolAdapter` 两个互不重叠入口；
tool 仅取已注册名，未知统一为 `unknown`，外部原值不进 label）。按实际注册工具名预创建零值 series。
P3 执行器指标（2026-12-04）：`executor_executions_total{action,kind,result}` 与
`executor_execution_duration_seconds{action}`。只统计 `K8sExecutor.Execute` 同步派发段，异步 verification
不计入；`RecordAudit` 仅落待审批提案、不计 executions。action 归一为 13 个已知动作 + `unknown`；kind 按
实际作用对象映射到 `{Pod,Deployment,StatefulSet,DaemonSet,ConfigMap,Secret,none,other}`；
result=`success|failed|pending|rejected`。启动预创建 92 条 executions 零值 series 与 14 个 duration child。P2/P3 已于 2026-12-04 部署 tf001（PID 3524151）。
G9 通知失败计数未实施：通知链路未启用，既有 `alerts_process_errors_total{stage="notify"}` 已覆盖主通道失败出口。
**自身监控采集与告警链路（P0，2026-12-04）**：vmagent（tf001，`deploy/logging/vmagent-mutong-scrape.yaml`）
抓取 `10.225.14.82:8888/metrics` 写入 VictoriaMetrics（dg-one）；vmalert 规则文件
`deploy/logging/vmalert-rules.yaml` 共 7 条（K8s 3 条：KubePodNotReady/KubePodCrashLooping/KubeNodeNotReady + Mutong 自监控 4 条：MutongDown / MutongHighMemory
RSS>2GiB 10m / MutongGoroutineLeak >3000 30m / MutongEnrichmentDegraded 降级率>1/min 15m），
经 dg-one 规则 ConfigMap 挂载；**patch ConfigMap 后必须 `POST /-/reload` 才生效**（未配
configCheckInterval），再读 `/api/v1/rules` 核对条数。Grafana 看板 `mutong-self` 线上 v6（35 个面板位 = 29 可视化面板 + 6 row，
含新增 P2「LLM 与工具」6 面板、P3「执行器」2 面板）。
v6 含告警流水线 row（处理完成 vs 失败、Webhook 非法拒绝、待审批 stat、接收-处理累计差额）、
LLM/工具 row、执行器 row 与拓扑同步失败/耗时面板。
统计持久化：`alert_stats`/`diagnosis_stats` 表每 10s UPSERT 内存计数、启动时恢复；诊断计数互斥口径
（llmCalls 仅 LLM 成功分支计，llmCalls+ruleOnlyCalls==totalDiagnoses）。
聚合器按 routing.aggregation（groupBy/groupWait/groupInterval）构造并随服务启动，
FlushReady 按组龄过滤后分组通知；Stop 时随 AlertService.Stop 一并停止。
Stakeholder 路由由 routing.impactRouting 配置驱动（开关/severity 降级映射/
最大跳数/排除本团队/通知去重间隔），渠道支持 Slack 与钉钉。
   ▼
AutoDiagnosisPipeline（executor.enabled 且 AlertService 就绪时装配）
   入队（满则丢弃并告警日志）→ 先按 status 分流：
     resolved → CancelPendingPlans：作废该告警周期（StartsAt 起）的待审批计划（result 标 cancelled:）
               （被抑制的 resolved 也放行进管道，否则旧计划残留仍可被审批执行）
     firing  → ShouldAutoDiagnose：
     status=firing ∧ severity∈{warning,critical} ∧ 未被抑制 ∧ ResourceType∈{Pod,Node,Deployment,StatefulSet,DaemonSet,Service}
   → engine.Diagnose → 证据不足或最高根因置信度 < 0.8 时调用 DeepDiagnoser（needsDeepDiagnosis，工具型深度排查）
   → 结果写 Redis 缓存 + PostgreSQL
   → RemediationBridge.CreatePlanFromDiagnosis(res, autoMode)
        ├ shouldAuto=true  → bridge.ExecuteRemediation → K8sExecutor.Execute
        └ shouldAuto=false → processAlert 落库前判定：
             告警已恢复（resolvedFP 命中）∥ 同周期已有待审批计划（HasPendingPlan(fp, StartsAt)）→ 跳过
             否则 RecordAudit（"pending approval"，等待人工审批）
   落 pending 与 CancelPendingPlans 共用 cycleMu 串行：不产生「恢复后才落库」的孤儿计划
```

**待审批计划去重与生命周期**（`services/executor/auto_diagnosis.go`、`pg_store.go`）：Alertmanager 对持续 firing 的告警按 group_interval 重发，每次重发都会触发自动诊断；若每次都落一条「待审批」审计，长燃告警一天可刷出数十万条（2026-10-04 一次刷出 58.9 万条，占审计表 99.7%）。去重以**告警周期**划界：`HasPendingPlan(fingerprint, StartsAt)` 只认 `timestamp >= StartsAt` 的未审批、未自动执行、未作废记录——同周期已有 pending 不重复落库；审批后或告警恢复后新周期（新 StartsAt）可再生成。告警 resolved 时 `CancelPendingPlans` 把该周期 pending 标记为 `cancelled:`，审批接口对作废记录返回 409，**基于过期上下文的计划不得再执行**。恢复标记保留 30 分钟（覆盖在途诊断最长时长），之后靠 DB 的 StartsAt 边界兜底。该机制 2026-12-03 上线；此前产生的历史 pending 残留（09-01~12-01 共 1413 条，对应告警均已恢复或不存在）于 2026-12-04 经只读核查后批量置 `cancelled:` 前缀作废（未删行，原值备份可回滚），`executor_pending_plans` 归零。

**诊断引擎双路径**（`services/diagnosis/engine.go`）：先跑规则根因分析（`analyzeRootCause`，按 Pod/Node/Deployment/Service 分支）+ `ContextCollector` 并行采集（拓扑、指标、日志、关联告警、知识库/向量检索，信号量默认 4）；加权置信度低于 `diagnosis.confidenceThreshold` 且配置了 LLM 时，走 Eino ReAct Agent（失败回退 HTTP provider，再失败回退纯规则路径）。Agent 由 `NewDiagnosisController.wireDiagnosisAgent` 在控制器构造时注入引擎（`WithEinoAgent`），携带 MCP 工具快照（构造时刻的只读工具集；后续注入的执行类/外部搜索工具不进入自动诊断 Agent），按需查询指标/日志/相似案例；并发槽位上限 2，饱和时回落单次 `Generate`。LLM 返回的 `auto_fixable` 在引擎侧代码强制为 false（`engine.go` LLM 分支），自动执行授权只来自规则/知识库侧标记 + 执行器配置门禁。

**规则直判（快路径）**：ImagePull 类故障（alertname/summary 含 `ImagePull`/`ErrImagePull`，或图快照 `waiting.reason` 命中 `ImagePullBackOff`/`ErrImagePull`/`InvalidImageName`/`CreateContainerConfigError`）由规则直接给 0.9 分 Pod 根因，跳过 LLM。快照精化 `refinePodCauseBySnapshot` 在采集完成后用图内 `resource_define` 的 waiting reason 补证据/补建根因，不受自定义告警名影响。OOM/CPU 限流知识库条目为 advisory（kubelet 已按 restartPolicy 自动重启，不给 restart_pod）。

**图快照读取契约**：`resource_define` 属性为双重 JSON 编码（写入侧 `insertK8sResourceToNebula` 对 JSON 字符串再 `json.Marshal`），读取侧（`FetchResourceDefine`/`QueryWorkloadRevisions`）必须先 `strconv.Unquote` 再反序列化，与 `services/k8sresource_relationships.go` 的 `unmarshalResourceDefine` 一致。归属链摘要在快照边被 LIMIT 截断（链尾停在 ReplicaSet 等中间层）时回退完整图查询 `QueryOwnershipChain`，避免误判为不可修复 CRD。

**复盘向量检索链**（`services/diagnosis/vector_retriever.go` / `hybrid_retriever.go`）：复盘完成后 `saveFaultReportVector` 将 summary 向量化存入 `fault_report_vectors`（pgvector），**同一告警指纹只保留最新一条**——事务内先删同指纹旧行再插入（重生成复盘不再累积过时版本；不用唯一索引 + ON CONFLICT，存量库已有重复指纹，AutoMigrate 建唯一索引会失败）。混合检索三路召回：① 按告警 fingerprint 找源向量做相似度检索；② 图召回（SameOwner/SameNode 兄弟资源的历史复盘）；③ **语义召回**——诊断管道以 alertname+summary 作 QueryText 转向量检索（新告警无复盘源向量也能命中历史案例）。融合排序后可选 **rerank 精排**（`rerank.go`，DashScope 原生 text-rerank API：`{baseURL}/api/v1/services/rerank/text-rerank/text-rerank`，配置 `diagnosis.llm.rerank`；未启用/调用失败自动退化融合排序，不阻断诊断）。

**pgvector × GORM 读写契约**：写入 `[]float32` 会被 GORM 绑定为 record 类型遭 pgvector 拒绝（42804），必须格式化字符串后显式 `?::vector` 转换（回填与复盘写入侧均如此）；读取时 pgvector 以字符串返回，不能 Scan 进 `[]float32`——检索 SQL 排除 embedding 列，源向量按字符串取出再 `parseVector` 解析；模型 `Embedding` 字段标 `json:"-"`，API/MCP 输出不暴露该字段（检索结果中恒 null 曾误导下游 agent 判定向量化链路未生效）。embedding 列维度须与模型输出一致（text-embedding-v4 = 1024，模型定义 `vector(1024)`）。⚠️ 示例模板默认 `embedding.model=text-embedding-3-small`（1536 维）与列定义不兼容，直接复制模板会致向量写入静默失败（评估报告 P1-11）。Eino provider 的 `GenerateEmbedding` 委托装配层注入的独立 HTTP embedder（chat 走 Eino、embedding 走 OpenAI 兼容 `/embeddings`）；启动后 `BackfillEmbeddings` 异步补齐 embedding IS NULL 的存量记录。

**执行门禁**（`services/executor/executor.go`）：

- 14 种动作：`restart_pod`、`delete_pod`、`scale_deployment`、`scale_workload`、`create_hpa`、`update_hpa`、`update_configmap`、`update_secret`、`update_resource_limits`、`update_deployment_image`、`update_annotations`、`update_labels`、`rollout_restart`、`rollout_undo`（`models/executor/executor.go`）。
- `plan.ApprovedBy` 非空 = 已人工审批，直接执行；否则必须 `autoMode=true` 且通过 `canAutoExecute`：**动作白名单只有 `restart_pod`** + 配置侧 `executor.actions.<action>.risk=low` 且 `autoThreshold>0` + 置信度达阈值。LLM 自报的 risk/confidence 不构成授权。
- 执行后 `startVerification` 后台轮询 rollout / 替代 Pod 就绪（`verify.go`）：Pod 级动作按「当前 Pod − 执行前兄弟 UID 集合」识别真替身（`snapshotPod` 快照兄弟 UID），要求持续就绪 ≥30s 且重启次数不增长；就绪后宽限 60s 经 `AlertStatusReader`（main.go 注入）回查触发告警，仍 firing 记「就绪·待告警恢复确认」success=true（resolved 链路延迟内属正常，不判失败），已 resolved 记「执行验证通过」；knownGood 仅 !firing 时写。失败时对可回滚动作恢复「最近已知健康版本」或变更前快照。`restart_pod`/`delete_pod` 均拒绝裸 Pod（无控制器不重建）。
- 护栏：`maxRestartCount`（默认 5）、`coolDownMinutes`（默认 5）、`gracePeriodSec`（默认 30）、`maxReplicas`（默认 100）。
- HTTP 侧二次门禁：`/api/v1/executor/execute|toggle|diagnose-and-execute|audit/:id/approve` 均要求 `X-Admin-Key`（`MUTONG_ADMIN_KEY`，常量时间比较）；未配置该密钥时要求 `admin` 角色（`controllers/executor_controller.go`）。
- MCP 执行类工具分两组（`services/mcp/exec_tools.go`、`workload_tools.go`、`workload_scale_undo.go`）：安全组 `restart_pod_safe`/`rollout_restart`/`rollout_restart_workload`/`scale_deployment`/`scale_workload`；提案组 `update_deployment_image`/`update_workload_image`/`adjust_resource_limits`/`delete_pod`/`rollout_undo`/`rollout_undo_workload`。**两组经 MCP 调用时一律只生成待审批记录，任何情况下不自动执行**（`planAndSubmit` 无条件转 proposalAndRecord）；自动执行仅发生在告警自动诊断 → RemediationBridge 路径。全部强制携带告警指纹。
	- 泛化写工具 `update_workload_image`/`rollout_restart_workload` 接受 `kind` ∈ {Deployment, StatefulSet, DaemonSet}；其余 kind（Job/CronJob/CRD/Node/裸 Pod）在工具契约层拒绝并给出人工处置指引，不产生必然失败的计划。StatefulSet 改镜像只动 `spec.template`，**绝不触碰 `volumeClaimTemplates`**；滚动重启对 StatefulSet 按逆序逐 Pod 重建并等待就绪。
	- `ExecutionPlan` 新增 `Kind`（目标工作负载类型，空值兼容历史按 Deployment）、`ExpectedGeneration`（提案时刻 API 实时 `metadata.generation`，仅 spec 变化递增）与 `ExpectedResourceVersion`（兼容旧提案）。执行前优先比较 generation；旧提案无 generation 才回退 resourceVersion，已陈旧的存量提案仍需重新生成。不用 resourceVersion 判断 spec 变更——控制器写 status 也会递增 rv，会误杀合法审批。`scale_deployment` 仅 Deployment（kind 守卫，防误改同名 Deployment）；`scale_workload` 支持 Deployment/StatefulSet（DaemonSet 无 replicas 拒绝）；`rollout_undo` 支持 Deployment（ReplicaSet）与 StatefulSet（ControllerRevision 恢复 spec.template，volumeClaimTemplates 差异拒绝）；DaemonSet 回滚拒绝，指引改镜像。
	- 执行后验证按 kind 分派（`verify.go`/`workload.go`）：Deployment 看 rollout、StatefulSet 看 observedGeneration+readyReplicas、DaemonSet 看 desired==numberReady；验证失败自动回滚优先"最近已知健康版本"（knownGood key 含 kind）。
- 审计落库：`NewK8sExecutor` 构造时只要 DB 可用就自动接线操作审计表（`executor.auditLog.operationTable`，默认 `operation_audit_logs`）；执行记录本身仅在 `executor.auditLog.type=postgres` 时落 `auditLog.table`，否则存内存。（终端审计存储已在 `main.go` 经 `SetAuditStore` 注入，DB 可用时落 `operation_audit_logs`。）

### 4.2 认证与授权链路

**中间件顺序**（`setupMiddleware`，顺序即安全语义）：

| # | 中间件 | 作用 |
|---|--------|------|
| 1-3 | `gin.Logger` / `gin.Recovery` / `TraceIDMiddleware` | 日志、panic 恢复、`X-Trace-ID` 注入 |
| 4 | `SetTrustedProxies` | 默认只信 `127.0.0.1/32,::1/128`，`MUTONG_TRUSTED_PROXIES` 可扩展 |
| 5 | `cors.New` | `MUTONG_ALLOWED_ORIGINS` 显式列举，默认空（拒绝跨域），`*` 被忽略 |
| 6 | `AuthMiddleware` | 告警入口来源 IP 白名单 |
| 7 | `WebhookSignatureMiddleware` | 告警签名/时间窗/重放/body 上限（见 §4.1） |
| 8 | `RateLimitMiddleware` | 按 IP 令牌桶，`server.rateLimitPerSec`（默认 100） |
| 9 | `BearerTokenMiddleware` | 解析身份，写入 `user_id`/`user_uuid`/`role`/`token_type` |
| 10 |  legacy 重定向 | `/k8s/*`、`/users`、`/roles` → `/api/v1...`（308，**保留 query string**） |
| 11 | `RequireAuthMiddleware` | **默认拒绝**：非 `isPublicPath` 且无 `user_id` → 401 |
| 12 | `CasbinMiddleware` | RBAC；无 `user_uuid` 一律 403（即使 shadow 模式） |

`GET /healthz` 在中间件链之前注册，因此完全无鉴权、只返回 `200 ok`（容器 HEALTHCHECK 用）。公开路径白名单：`/`、`/login`、`/oidc/login`、`/device`、`/healthz`、`/api/auth/login`、`/api/auth/login-status`，前缀 `/api/auth/captcha`、`/api/auth/oidc/`、`/api/v1/alerts/webhook`、`/api/v1/alerts/external/`、`/oauth2/`、`/view/`；`/metrics` 仅当 `MUTONG_METRICS_PUBLIC=true` 时公开。

**四条身份来源**（`BearerTokenMiddleware`）：

1. **PAT / SAT**：`Authorization: Bearer mtp_…`（个人）或 `mts_…`（服务账号）。SHA-256 哈希查 `api_tokens`，校验未撤销/未过期，并复核所属用户或 ServiceAccount 仍 `active`；更新 `last_used_at`；scopes 全为 `read`/`read:*` 时拒绝写方法（403）。
2. **OIDC access token**：`ZitadelOIDCClient.ValidateAccessToken` → 按 `zitadel_user_id`（subject）查本地 active 用户。
3. **本地 OAuth2 access token**：fosite `IntrospectToken` → 按 `uuid` 或 `zitadel_user_id` 查 active 用户。
4. **会话 Cookie**：`mutong_session`，HMAC-SHA256 验签 + 过期校验 + `SessionGuard`（30s TTL 缓存用户快照，禁用/改角色/改密码即失效）。**不存在「cookie 值即 UUID」的回退分支**。

**本地登录**（`POST /api/auth/login`）：Redis 登录限流（IP + 用户名失败计数与锁定；限流器不可用时 **fail-closed 返回 503**）→ 查用户 → `status=active` → Argon2id 校验 → `SessionManager.Issue`（TTL 24h，含密码指纹）→ `SyncUserRole` 重绑 Casbin 角色 → 写 Cookie（`SameSite=Lax`、`HttpOnly`，`Secure` 依 TLS / `X-Forwarded-Proto` / `MUTONG_COOKIE_SECURE`）。初始管理员由 `MUTONG_INIT_ADMIN_PASSWORD` 触发，**仅在账号不存在时创建**。

**PAT 管理**：`POST /api/auth/tokens`（默认 type=pat、默认 90 天有效期）、`GET /api/auth/tokens`、`DELETE /api/auth/tokens/:id`。token 由 `crypto/rand` 生成 32 字节，明文只返回一次，库存 SHA-256 哈希 + 12 字符前缀（`services/auth/token.go`）。

**OIDC（Zitadel）**：`auth.mode` = `local`（默认）/ `hybrid` / `zitadel`。`GET /api/auth/oidc/login` 生成 PKCE state+verifier，写入 path 为 `/api/auth/oidc`、TTL 300s 的一次性 Cookie 后 302 到 IdP；`GET /api/auth/oidc/callback` 先清 Cookie，再常量时间比对 state，用 code+verifier 换 token，按 subject 查/建本地用户，签发会话 Cookie 后跳 `/view/index.html`。

**OAuth2 授权码 / 设备流**（fosite，`services/auth/oauth2_provider.go`）：

- 授权码 + PKCE（强制 S256，禁用 plain）、refresh token、client credentials；access token 1h、refresh token 168h、授权码 10min；issuer 取 `MUTONG_ISSUER_URL`（默认 `http://localhost:8888`）；签名密钥取 `MUTONG_AUTH_SECRET`（base64）或配置。
- **authorize 端点鉴权与 scope 授予**（`controllers/oauth2/authorize.go`）：GET/POST 均要求已验证身份——GET 无身份 302 跳登录（保留原始 URL），匿名 POST 401，杜绝空 subject 授权码；请求 scope 经客户端预注册白名单校验后由 handler 显式 `GrantScope`（fosite 不自动授予；交互式 consent 为后续功能）。
- **轮换与撤销按请求家族**（`services/auth/oauth2_storage.go`）：`oauth2_authorization_codes` 以 `request_id`（fosite 授权请求 ID）+ `token_kind`（authorize_code/access_token/refresh_token）定位会话；`RotateRefreshToken` 与 fosite 参考实现一致撤销整个家族（新 token 随后写入），`/oauth2/revoke` 经 `RevokeRefreshToken`/`RevokeAccessToken(requestID)` 真实生效；`Get*TokenSession` 对 nil session 回退 `DefaultSession`（fosite 撤销探测传 nil）。
- **设备流（RFC 8628）当前行为**：
  1. `POST /oauth2/device/auth`（别名 `POST /oauth/v2/device_authorization`）带 `client_id`+`scope` → 校验客户端存在 → 持久化 `DeviceCode`（pending，TTL 10min），返回 `device_code`、8 位 `user_code`、`verification_uri`、`verification_uri_complete`、`expires_in=600`、`interval=5`。verification URI **取自 `MUTONG_ISSUER_URL`，不取请求 Origin 头**。
  2. 用户在 `GET/POST /device` 页面输入 user_code 批准/拒绝；未登录先跳登录页。GET 带 code 时展示待批准请求的**客户端名与 scope**（仅 pending，防盲批）。批准把授权绑定到**已验证的批准用户**（`user_id` 来自中间件，不来自请求体），状态机 `pending → authorized/denied`，条件更新保证只能决定一次。`mutongctl auth login` 即走此设备流（请求设备码 → 浏览器批准 → 轮询换 PAT）。
  3. 客户端轮询 `POST /oauth2/token`，`grant_type=urn:ietf:params:oauth:grant-type:device_code`。`Exchange` 校验有效期与 `client_id` 绑定，`authorized → completed` 原子单次消费。
  4. **token 端点签发真实持久化 PAT**：`authsvc.CreateToken(db, authz.UserID, nil, "device authorization", "pat", scopes, 1)`，响应 `access_token`（`mtp_` 前缀）、`token_type=Bearer`、`expires_in=86400`（1 天）、`scope`。**不返回 `refresh_token`**；该 PAT 与其他 token 走完全相同的校验/撤销路径。
  5. 错误码遵循 RFC 8628：`authorization_pending`、`expired_device_code`、`access_denied`、`invalid_client`、`invalid_grant`（已消费）。

**授权**：Casbin RBAC（`admin`/`operator`/`viewer`，策略按用户 UUID 绑定，模型 `configs/casbin_model.conf`）。`actionForRequest` 把终端 WebSocket、`/api/v1/executor/*`、`/api/v1/diagnosis/mcp/tool/*` 一律视为 `execute`（即使是 GET），其余 GET→`read`、写方法→`write`。`auth.rbac_mode`（或 `MUTONG_RBAC_MODE`）支持 `enforce`（默认）/`shadow`（只记日志）/`off`。

### 4.3 K8s 资源采集 → NebulaGraph 拓扑

```
client-go SharedInformerFactory（dynamic informer，全命名空间，resync 默认 30min）
   → addEventHandlers / handleResourceEvent（Add/Update/Delete）
   → seedToKafka：写 kafka.topic（随包 YAML 为 mutong30），生产端失败仅记日志（无重试，靠 30min resync 兜底；maxRetries/backoff 为消费端 worker 重试）
   → 消费端 processKafkaMessage 尾部按 workloadKinds 经 bizPublishChan（缓冲 500，满则丢弃）异步转发 kafka.businessWorkloadTopic
[另一协程] ConsumeKafkaMessagesWithContext
   → processKafkaMessage：反序列化 unstructured → insertK8sResourceToNebula（UPSERT 顶点）
   → Relationship(uid)：按 owner/selector/service 等推导边并 insertEdge
   → 删除事件标记 deleted，由 StartPeriodicCleanup 按 nebulaCleanup  retentionDays 批量清理
```

- 资源画像（`configs/profiles/*.yml`）决定每类资源的指标 PromQL（`topology`/`evidence` 段已删除）；`resourceProfiles` 内联定义优先于文件。
- 读路径：`/api/v1/k8s/resources/graph/*` 走 Nebula 查询（sanitizer 在 `services/diagnosis/graph_read.go`、`topology.go` 直调；`query_builder.go` 为未接线死代码）；`list_resources_from_cache` 走本地 Informer 缓存（`resource_cache.go`）；live 读取走 `k8sresource_live.go`（Secret 默认只给 keys，reveal 三重门控+限流+审计）。
- Secret 的 `data`/`stringData` 在资源详情出口返回前删除（`services/getResource.go`）。⚠️ 已知缺陷：`GetResourceDefine` 出口对双重编码存储值 fail-open 致脱敏失效（评估报告 P1-1）；`Get` 查询不返回 resource_define。
- 多集群：`kubernetes.clusters[]` 声明式 kubeconfig；**无集群选择能力**——采集取第一个成功连接的集群（`cluster.Context`），终端/执行器/诊断各自 `for...break` 取 map 随机一项（map 无序）；按 cluster 参数过滤仍在 ROADMAP 中。

### 4.4 业务拓扑同步（`businessTopology.enabled`）

| 同步器 | 数据源 | 产出 |
|--------|--------|------|
| `BusinessLabelSyncer` | `kafka.businessWorkloadTopic`（K8s workload 变更） | 按标签/命名空间映射（`namespace_mapper.go`）+ 名称归一化规则生成 `BusinessApp` 顶点与 `belongs_to_app` 边；批量 UPSERT，只有顶层控制器（Deployment/StatefulSet/DaemonSet/CronJob）写 owner |
| `TraceTopologySyncer` | `kafka.traceTopic`（OTel Collector 导出的 OTLP traces） | 解析 span 的 caller/peer，补全 `BusinessApp` 并写调用边；与 BLS 共享 `relationCache` 去重 |
| `FlowTopologySyncer` | `kafka.flowTopic`（Beyla L4 network flow metrics） | 复用 TraceTopologySyncer 的解析结果补 L4 调用关系 |

查询侧：`/api/v1/business-topology/{apps,calls,graph,app}`（`business_topology_service.go`）。

### 4.5 巡检

`inspection.enabled` + `cronSpec`（随包 YAML 为 `0 */6 * * *`；代码无内置默认值，留空则不调度）→ `InspectionService.Start()` 定时执行 `InspectionEngine.ExecuteAll`（`SkipIfStillRunning`，单次 30min 超时），报告写 PostgreSQL（`InspectionReporter`）。规则来源优先级（同名先到先得）：**YAML 文件 > Go 内置 6 类 > DB 自定义规则**。YAML 规则由 `YAMLEngine` 执行，检查类型 3 种：`min_rows`、`field_contains`、`command`；内置 6 类为单点故障、CMDB 数据孤岛、资源配额、监控盲区、证书过期、镜像审计（`configs/rules/inspection/*.yml` 与 `services/inspection/rules/`）。API 支持手动执行、报告历史/详情/对比/趋势，以及规则 CRUD + toggle。

**command 插件安全门禁**：经 API 创建/更新 command 类型规则（以 `CheckConfig` JSON 内的 type 为权威，`CheckType` 列一并守卫）须通过 `requireAdminKey`（`X-Admin-Key` 或 admin 角色，与执行器危险操作同一门禁函数）；`checkCommand` 只允许直接 exec `inspection.pluginDir` 白名单目录（默认 `/etc/mutong/plugins`，启动时经 `SetPluginDir` 注入）内的可执行文件——命令串按空白切分为字面参数，不经 shell，符号链接解析后仍须落在目录内（`services/inspection/yaml_engine.go` `resolvePlugin`）。

### 4.6 AI 诊断对话（SSE）

`POST /api/v1/diagnosis/chat/ask` → Eino provider 时走 `askChatWithEino`：`mcpSrv.GetEinoToolDefsAndHandlers()` **全量注册工具**（不按场景过滤）→ `NewDiagnosisAgent` ReAct 循环 → SSE 增量输出（5s 心跳保活，外层 180s 超时，`server.sseWriteTimeoutSec` 默认 300s）；首个问题即创建会话（侧栏立即可见），会话与消息落 Redis + PostgreSQL。旧 HTTP provider 路径仍用 `SelectTools` 做场景过滤。MCP 工具共 **36 个 = 25 诊断 + 11 执行类**（`services/mcp/server.go` 的 `ListTools` + `exec_tools.go`/`workload_scale_undo.go` 的执行工具定义，后者仅在注入执行器后出现；`search_knowledge_base`/`search_github_issues` 仅在 `external_search.enabled` 且对应客户端就绪时注册；最小无条件集 21）。诊断读工具含 `get_ownership_chain`（Pod 归属链 + 可修复性判定，图优先、回退 API）与 `list_workload_revisions`（图内 RS/ControllerRevision 历史版本与镜像）；诊断组另含条件注册的写工具 `update_retrospective`（复盘人工修正留痕，需 operator 及以上角色，2026-12-09 新增）。

已删除 Pod 三态取证：告警指向的 Pod 被换镜像/滚动更新删除后，`inspect_resource` 与 `get_ownership_chain` 不再报 NotFound 或误判「裸 Pod」——API 存活走原路径；API NotFound 且图有节点（`ResolveUID` 不筛 is_deleted）走历史链 `QueryDeletedOwnershipChain`（child 放开删除过滤、owner 限存活）附删除前快照（`FetchResourceDefine`）与历史事件（`QueryResourceEvents`）；图无记录返回「无法取证」终态。三态均为成功返回并自带下一步指引，配合 sysMsg 防重复搜索规则（NotFound 是终态、取证各查一次）消除模型换参数反复查询；`get_pod_logs` NotFound 同样终态化并引导 ES。前端渲染配套：流式保留纯换行 chunk、无空格标题（`##结论`）入口规整（跳过代码块）。

---

## 5. 配置体系

### 5.1 加载代码 vs 运行时 YAML

- **`config/`（Go 代码）**：`config_base.go` 定义 `Config` 及全部子结构体与 yaml/json 标签；`config.go` 负责加载与初始化。
  - `NewConfig(path)`：`LoadConfig` → `validate()`。`LoadConfig` 判断 path 是目录还是文件：目录模式 glob `config.*.yaml`，**按文件名字母序**逐个 `yaml.Unmarshal` 合并到同一个 `Config`（要求各文件顶层键不重叠）；文件模式走 viper 读单文件（向后兼容）。
  - 随后 `SetDefaultConfig()`：`initLogger` → `loadResourceProfiles` → `SetupBigCache` → **环境变量覆盖敏感值** → `initInfrastructure`（K8s 客户端 → PostgreSQL + AutoMigrate → Nebula 会话池 → 4 个 Kafka 客户端）→ `setServerDefaults` / `setKafkaInternalDefaults` / `setExecutorInternalDefaults` / `applyDefaults`。
  - `LoadConfig(path)`（包级函数）是**轻量加载器**，只读单文件 + `applyDefaults`，不初始化任何基础设施，供测试与工具使用。
- **`configs/`（运行时 YAML）**：`-c configs/` 指定目录；`*.example` 是入库模板，真实 `config.*.yaml` 不入库（`.dockerignore` 亦排除）。

| 文件 | 顶层键 |
|------|--------|
| `config.core.yaml` | `kubernetes` `postgres` `nebula` `nebulaCleanup` `kafka` `excludeLabels` `cache` `log` `server` |
| `config.alert.yaml` | `alert` `alertSources` |
| `config.auth.yaml` | `auth` |
| `config.business.yaml` | `businessTopology` `roles` |
| `config.diagnosis.yaml` | `diagnosis` `prometheus` `external_search` `sanitizer` |
| `config.infra.yaml` | `elasticsearch` `opentelemetry` `executor` |
| `config.inspection.yaml` | `inspection` |
| `config.retrospective.yaml` | `retrospective` |
| `config.profiles.yaml` | 仅注释说明（画像已拆到 `profiles/`，可用 `resourceProfileFiles` 显式指定） |

> 历史 `inspection` 重复键问题已消除：`inspection` 现仅存在于 `config.inspection.yaml`。新增配置请只放在一个文件里（目录合并无重叠检测，同名顶层键按字母序后加载者覆盖）。

### 5.2 profiles / prompts / rules

| 目录 | 加载者 | 语义 |
|------|--------|------|
| `configs/profiles/*.yml` | `config.loadResourceProfiles()` | 每文件一个 `kind`，含 `metrics`（PromQL 模板，`{{namespace}}`/`{{name}}` 占位）；`topology`/`evidence` 死配置已删除（2026-12-09）。`resourceProfileFiles` 显式列表优先，内联 `resourceProfiles` 不被文件覆盖。⚠️ 模板经 `convertMetricMapping` 转为位置参数后与 `QueryMetric` 填充逻辑契约断裂（评估报告 P1-4） |
| `configs/prompts/*.md` | `prompt.NewManager(authsvc.ResolveConfigPath("configs/prompts"))` | 按资源类型渲染诊断 prompt（`diagnosis_{default,pod,node,deployment,service,ingress,pvc}.md`）+ `postmortem.md`；注入 `EinoLLMProvider` |
| `configs/rules/inspection/*.yml` | `config.scanRuleFiles()` | 声明式巡检规则；`inspection.ruleFiles` 为空时自动扫描该目录，支持 glob |
| `configs/casbin_model.conf` | `authsvc.InitCasbin` | RBAC 模型 |

`ResolveConfigPath` 依次尝试：相对路径 → `MUTONG_CONFIG_DIR` 下同名路径 → 可执行文件目录下同名路径，便于容器内布局。

### 5.3 环境变量覆盖（`SetDefaultConfig` / `main.go`）

`MUTONG_DB_USER` / `MUTONG_DB_PASSWORD` / `MUTONG_NEBULA_USER` / `MUTONG_NEBULA_PASS` / `MUTONG_REDIS_PASSWORD` / `MUTONG_REDIS_DB` / `MUTONG_TAVILY_KEY` / `MUTONG_GITHUB_TOKEN` 覆盖 YAML 对应值；`MUTONG_ADDR` / `MUTONG_PORT` 覆盖监听地址；`MUTONG_MAX_PROCS` 覆盖 GOMAXPROCS。其余安全相关变量（`MUTONG_SESSION_SECRET`、`MUTONG_AUTH_SECRET`、`MUTONG_WEBHOOK_SECRET`、`MUTONG_ADMIN_KEY`、`MUTONG_TRUSTED_PROXIES`、`MUTONG_ALLOWED_ORIGINS`、`MUTONG_ISSUER_URL`、`MUTONG_METRICS_PUBLIC` 等）语义与默认值见 [README「安全配置」](../README.md#安全配置)。

### 5.4 关键默认值（代码内建，非 YAML）

| 项 | 默认 | 位置 |
|----|------|------|
| `server.address/port` | `0.0.0.0` / `8888` | `setServerDefaults` |
| `server.read/write/idle/shutdownTimeoutSec` | 30 / 600 / 120 / 10 | 同上 |
| `server.sseWriteTimeoutSec` | 300 | 同上 |
| `server.rateLimitPerSec` | 100 | 同上 |
| `server.grafanaURL` | 空（不注册 `/grafana` 反代） | `ServerConfig`；配置后监控页同源反代 Grafana（页内内嵌，注入凭据免二次登录） |
| `server.grafanaUser/grafanaPassword` | 空（代拉接口 503） | `ServerConfig`；服务端代拉看板列表与反代注入的 Basic Auth 凭据（用户裁定用 admin） |
| `auth.mode` | `local` | `applyDefaults` |
| `executor.defaultNamespace` / `maxRestartCount` / `coolDownMinutes` | `default` / 5 / 5 | `setExecutorInternalDefaults` |
| `executor.gracePeriodSec` / `deleteGracePeriodSec` / `maxReplicas` | 30 / 5 / 100 | 同上 |
| `executor.defaultHPA` | min 1 / max 5 / targetCPU 50 | 同上 |
| `executor.auditLog.operationTable` | `operation_audit_logs` | 同上 |
| `nebulaCleanup` | retentionDays 7 / interval 24h / batch 1000 | `main.go` 兜底 |
| 诊断会话 Redis TTL / 结果缓存 TTL | 30min / 15min | `main.go` |
| 终端会话并发上限 / 清理 | 100 / 每 5min 清理超 30min 会话 | `terminal_controller.go`、`main.go` |
| 巡检 command 插件白名单目录 | `/etc/mutong/plugins`（`inspection.pluginDir` 可覆盖） | `services/inspection/yaml_engine.go` |

> 加载路径约束：`loadConfigDir`（`-c configs` 目录模式）用 yaml.v3 合并 `config.*.yaml`，结构体字段必须带 `yaml` tag 才能读到；2026-12-09 前 `ServerConfig` 只有 `mapstructure` tag，导致 server 段所有键（含 `rateLimitPerSec`、`enableSwagger`）被静默忽略、恒用上表默认值，现已补 tag 修复并有回归测试 `TestLoadConfigDirServerKeys`。单文件模式 `loadConfigFile` 走 viper/mapstructure，不受此约束。

---

## 6. 主要 API 路由组

以下按各控制器 `RegisterRoutes` 核实（`cmd/main.go` 决定是否挂载）。除公开路径外均需鉴权 + RBAC。

| 路由组 | 方法与路径 | 挂载条件 | 实现 |
|--------|-----------|----------|------|
| 健康/指标 | `GET /healthz`；`GET /metrics` | 总是；`/metrics` 默认需鉴权 | `main.go`、`alert_controller.go` |
| 认证 | `POST /api/auth/login`、`GET /me`、`POST /logout`、`POST/GET /tokens`、`DELETE /tokens/:id`、`GET /login-status` | 总是 | `auth_controller.go` |
| OIDC | `GET /api/auth/oidc/login`、`GET /callback` | `auth.mode` 为 hybrid/zitadel（客户端初始化失败时仍注册，返回 503） | `oidc_controller.go` |
| OAuth2 | `GET/POST /oauth2/authorize`、`POST /oauth2/token`、`POST /oauth/v2/token`、`POST /oauth2/introspect`、`POST /oauth2/revoke`、`GET /.well-known/openid-configuration` | 总是注册；`cfg.DB` 为空时 provider 为 nil，端点不可用 | `oauth2/discovery.go` |
| 设备流 | `POST /oauth2/device/auth`、`POST /oauth/v2/device_authorization`、`GET/POST /device` | 总是注册；依赖 DB 中的 `oauth2_clients` 与 `device_codes` | `oauth2/device.go` |
| 用户/角色 | `GET /api/v1/users`、`GET /api/v1/roles` | 总是（**只读**，无 CRUD；⚠️ users 硬编码返回 ID=1 用户而非当前用户，roles 经硬编码 RoleService，见评估报告 P2） | `user_controller.go`、`role_controller.go` |
| K8s 资源图谱 | `GET /api/v1/k8s/resources/graph/{nodes,edges,metadata,search,suggest,resource-define}`、`GET /api/v1/k8s/resources/:name` | 总是 | `k8sresource_controller.go` |
| K8s 实时读取 | `GET /api/v1/k8s/resources/live/list`、`GET /api/v1/k8s/resources/live/get`（任意 Kind；Secret 默认脱敏，`reveal=true` 需 admin+`kubernetes.allowSecretReveal`，10 次/分/用户限流，审计落 `secret_access_audit`） | 总是 | `k8sresource_controller.go`、`services/k8sresource_live.go` |
| 告警 | `POST /api/v1/alerts/webhook`、`POST /external/:source`、`GET /api/v1/alerts`、`GET /health`、`GET /sources`、`GET /:fingerprint` | AlertService 初始化成功 | `alert_controller.go` |
| 诊断 | `POST /api/v1/diagnosis/run`、`POST /rerun`、`GET /result/:id`、`GET /tools`、`POST /mcp/tool/:name` | AlertService 就绪 | `diagnosis_controller.go` |
| 诊断对话 | `POST /api/v1/diagnosis/chat/context`、`POST /chat/ask`、`GET /chat/sessions`、`GET/DELETE /chat/sessions/:id`、`GET /chat/session/by-alert`、`DELETE /chat/:sessionId` | 同上 | 同上 |
| 执行器 | `GET /api/v1/executor/status`、`GET /audit`、`POST /execute`、`POST /toggle`、`POST /diagnose-and-execute`、`POST /audit/:id/approve` | `executor.enabled` 且有 K8s 客户端 | `executor_controller.go` |
| 巡检 | `POST /api/v1/inspection/execute`、`GET /report`、`GET /reports`、`GET /reports/:id`、`GET /reports/:id/compare/:other_id`、`GET /trend`；`GET/POST /rules`、`PUT/DELETE /rules/:id`、`POST /rules/:id/toggle` | InspectionService 就绪 | `inspection_controller.go` |
| 复盘 | `GET /api/v1/retrospective/list`、`GET /timeline/:fingerprint`、`GET /causal-chain/:fingerprint`、`POST/PUT /postmortem/:fingerprint`、`GET /postmortem/:fingerprint/text`、`GET /history/:fingerprint`、`GET /revisions/:fingerprint`（修正留痕）、`GET /knowledge/search`、`GET /resource/:resourceUID/postmortems` | AlertService 就绪 | `retrospective_controller.go` |
| 日志 | `GET /api/v1/logs/{pod,search,errors,warn,info}` | Elasticsearch 配置可用 | `log_controller.go` |
| 指标 | `GET /api/v1/metrics/{pod,node,deployment,statefulset,daemonset,service}` | 总是（未配置 Prometheus 时返回 503） | `metrics_controller.go` |
| 监控 | `GET /api/v1/monitoring/metrics/:resourceType`、`GET /timeseries`（额外要求 admin 角色）、`GET /health`、`GET /catalog`、`GET /grafana/dashboards`（服务端代拉 Grafana 看板列表，凭据 `server.grafanaUser/grafanaPassword`） | 同上 | `monitoring_controller.go`、`monitoring_grafana.go` |
| 链路追踪 | `GET /api/v1/trace/{query,spans,services}` | `opentelemetry.enabled` 且 `collectorURL` 非空 | `trace_controller.go` |
| 终端 | `GET /api/v1/terminal/{namespaces,pods,containers,ws}` | 总是（无 K8s 客户端时 503） | `terminal_controller.go` |
| 集群 | `GET /api/v1/clusters`、`GET /:name/health`、`GET /:name/stats` | 总是 | `cluster_controller.go` |
| 统计 | `GET /api/v1/stats/overview`、`GET /resource-total`、`POST /sync`、`POST /backfill-relationships` | 总是 | `stats_controller.go` |
| 状态 | `GET /api/v1/diagnosis/status`、`GET /alerts/suppression/status`、`GET /system/status` | AlertService + 诊断引擎就绪 | `status_controller.go` |
| 业务拓扑 | `GET /api/v1/business-topology/{apps,calls,graph,app}` | 总是 | `business_topology_controller.go` |
| 前端 | `GET /`→`/view/index.html`；`GET /view/*filepath`（`resolveViewDir` 按二进制同级 `view/dist` 定位、候选须含 `index.html`、`MUTONG_VIEW_DIR` 可覆盖，未登录跳 `login.html`）；`GET /login`、`GET/POST /oidc/login` 兼容重定向；`GET /swagger/*any` | Swagger 仅 `server.enableSwagger=true` | `main.go` |
| Grafana 反代 | `Any /grafana`、`Any /grafana/*path`（同源转发 `server.grafanaURL`；未登录 401，与全局鉴权链同口径；裸路径 301 补尾斜杠） | `server.grafanaURL` 非空且合法 | `grafana_proxy.go` |

---

## 7. 存储与外部依赖

| 依赖 | 用途 | 缺失时行为 |
|------|------|-----------|
| PostgreSQL（GORM） | 用户/角色/PAT/ServiceAccount/OAuth2 客户端与授权码/DeviceCode；诊断会话与结果、告警统计、复盘、巡检报告与规则、执行审计 | 设计为降级内存；⚠️ 当前代码 DB 为 nil 时 `initializeGin` 的 `SeedClients(nil)` panic，降级启动路径不可达（评估报告 P1-8） |
| NebulaGraph | K8s 资源顶点与关系边、BusinessApp 与调用边 | **启动硬依赖**：`nebula.host` 缺失时 validate 仅记 Error，但 `SetupNubelaGraph` 连 ":9669" 失败 → `NewConfig` 返回错误 → 进程退出（错误信息不直接指向 host 缺失） |
| Kafka（franz-go） | 4 个 topic：资源变更（`kafka.topic`）、trace（`traceTopic`）、business workload（`businessWorkloadTopic`）、flow（`flowTopic`） | 主客户端即使 broker 为空也会创建（空串种子被解析为 ":9092"，客户端创建成功但收发持续失败；`len(brokers)==0` 检查为死代码）；trace/business/flow 三个专用客户端在 topic 或 group 未配置时跳过创建，对应同步器不启用 |
| Redis | 诊断会话缓存、登录限流、OAuth2 相关客户端 | 会话仅内存；登录限流 fail-closed（Redis 已配置但不可达时登录返回 503，非静默放行） |
| BigCache | 资源缓存、BusinessApp 去重 relationCache | 由 `cache.enable` 控制 |
| Prometheus / Elasticsearch / OTel Collector | 指标 / 日志 / 链路查询 | 对应 API 返回 503 或不挂载 |
| LLM（OpenAI 兼容 / Eino） | 深度诊断、对话、复盘生成 | 诊断走纯规则路径 |
| Tavily / GitHub API | 外部知识检索 | `external_search.enabled=false` 时工具不注册 |

AutoMigrate 表清单见 `config.migrateDiagnosisTables` / `migrateAuthTables`；Nebula DDL 见 `scripts/schema.ngql` 与 [ngql.md](ngql.md)。

---

## 8. 已知实现缺口（文档如实记录，勿据此假设已生效）

| 缺口 | 现状 | 影响 |
|------|------|------|
| 外部搜索审计未落库 | `mcp.AuditLogFunc` 钩子已实现，`main.go` 传日志闭包；无 `external_search_audit` 表 | 调用元数据仅写服务端日志，不落库 |
| 搜索词提取器为截断实现 | `ExtractSearchFingerprint` 只按 `maxQueryLength` 截断，未实现 `external-search-plan.md` §5.2 的正则指纹提取 | 搜索词质量依赖 LLM 自身构造 |
| 多集群按参数过滤 | 无集群选择能力：采集取第一个成功连接集群，终端/执行器/诊断取 map 随机一项 | 多集群下操作目标可能非预期，见 ROADMAP v0.3.0 |
| Secret resource-define 脱敏 fail-open | `GetResourceDefine` 未 Unquote 双重编码存储值，redact 失败原样返回 | Secret 明文可经该出口泄漏（评估报告 P1-1） |
| profile 指标模板契约断裂 | `convertMetricMapping` 产 `%[1]s` 位置参数，`QueryMetric` 按 `%s` 计数填充 | 默认部署下资源指标查询静默返回空（评估报告 P1-4） |
| PG-less 降级启动 | DB 为 nil 时 `SeedClients(nil)` panic | 「PG 缺失降级内存」承诺不可达（评估报告 P1-8） |
| 2026-12-09 全面评估其余发现 | 17 项 P1 与多项 P2/P3 清单及证据见 [evaluation-report-2026-12-09.md](evaluation-report-2026-12-09.md) §12 | 本表仅列高频缺口，全集以评估报告为准 |

---

## 9. 相关文档

- [README.md](../README.md) / [README.en.md](../README.en.md) — 功能清单、部署、API 明细、安全配置
- [SECURITY.md](../SECURITY.md) — 安全控制清单与部署方责任
- [docs/ngql.md](ngql.md) — NebulaGraph Schema 与查询
- [docs/mutongctl-usage.md](mutongctl-usage.md) — CLI 使用
- [docs/business-topology-plan.md](business-topology-plan.md) / [docs/external-search-plan.md](external-search-plan.md) — 专项设计与落地状态
- [docs/remediation-plan.md](remediation-plan.md) / [docs/TODO.md](TODO.md) / [ROADMAP.md](../ROADMAP.md) — 修复规划与待办
- [docs/graph-first-remediation-plan.md](graph-first-remediation-plan.md) — 修复动作工具链：读走图、写走 API、决策交给模型（含 Pod owner 全类型矩阵）
- [docs/openviking-shared-memory-plan.md](openviking-shared-memory-plan.md) — OpenViking 记忆单向共享：dingtalk 发布副本，main/002-n 通过共享区 ACL 读取，反向由 User 隔离保证
- [docs/evaluation-report-2026-12-09.md](evaluation-report-2026-12-09.md) — 2026-12-09 全面评估（16 切片全量精读 + 实证复核；P1 清单、文档失真对照与业界对标）
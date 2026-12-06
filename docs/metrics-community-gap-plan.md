# Mutong 监控指标：社区对标与补齐规划

> 2026-12-04 起草。社区依据全部经 `gh api` 读取主干源码/官方文档实证（非 README 自称）。
> P0/P1/P2/P3 已实施；G9 通知失败计数仍待通知功能启用。每项标注落地性：✅ 可直接落地 / 🔶 仅借鉴 / ❌ 不采纳，附理由。

## 1. 现状基线（已实测）

起草时基线：mutong `/metrics` 有 17 个自定义业务指标（`services/alert/metrics.go` 9 个、`services/diagnosis/metrics.go` 6 个、`services/mcp/server.go` 2 个）+ Go runtime/进程指标；Grafana 看板 `mutong-self` 15 面板。
当前 P0-P3 已在此基线上补齐，仓库看板扩至 35 面板；线上部署状态见 `docs/PROJECT_ARCHITECTURE.md`。抓取链路：tf001 vmagent-mutong（30s）→ vminsert 租户 0，`up{job="mutong"}=1`。

起草时已知短板及当前状态：
- 界面 AI 对话路径无埋点 → P1 已补 `path="chat"` 计数与耗时
- LLM token 只有日志与内存累计 → P2 已补真实 usage Prometheus 出口
- 执行器域不可观测 → P1/P3 已补待审批 gauge、执行结果与同步派发耗时
- 看板缺接收/抑制/诊断耗时面板 → P0/P1 已补；P2/P3 面板已上线（线上 v6，35 面板）
- vmalert 自监控仅 MutongDown → P0 已补 3 条规则
- 通知失败独立计数仍缺 → G9 待通知功能启用后实施

## 2. 社区同类工具指标实证

### 2.1 Keep（keephq/keep，告警管理/AIOps，Python）

来源：`keep/api/core/metrics.py`（main 分支，91 行，13 个指标定义，gh api raw 读取）。

| 指标 | 类型 | 标签 | 对应 mutong 域 |
|---|---|---|---|
| `keep_events_in_total` | Counter | — | 告警接收（已有 alerts_received_total） |
| `keep_events_processed_total` | Counter | — | 告警处理完成量（**mutong 缺**：received≠processed，抑制/失败差额不可见） |
| `keep_events_error_total` | Counter | — | 处理失败计数（**mutong 缺**） |
| `keep_processing_time_seconds` | Summary | — | 已有 alert_processing_duration_seconds |
| `keep_running_tasks_current` | Gauge | — | 在途任务数（**mutong 缺**） |
| `keep_workflows_executions_total` | Counter | tenant_id, workflow_id, trigger_type | 执行器执行量（**mutong 缺**） |
| `keep_workflows_execution_errors_total` | Counter | tenant_id, workflow_id, error_type | 执行失败按错误类型（**mutong 缺**） |
| `keep_workflows_execution_status_total` | Counter | tenant_id, workflow_id, status | 执行按状态（**mutong 缺**） |
| `keep_workflows_execution_duration_seconds` | Histogram | tenant_id, workflow_id；buckets 1~600s | 执行耗时（**mutong 缺**） |
| `keep_workflows_execution_step_duration_seconds` | Histogram | + step_name | 单步耗时（mutong 执行器有验证步骤，可借鉴） |
| `keep_workflows_running` | Gauge | tenant_id | 执行中数量 |
| `keep_workflows_queue_size` | Gauge | tenant_id | **待审批/排队深度（mutong 缺，审批队列积压不可见）** |

要点：Keep 把「事件流水线」与「工作流执行」分成两个前缀域，执行域带 status/error_type 标签与队列深度 gauge——正是 mutong executor 缺的部分。

### 2.2 HolmesGPT（robusta-dev/holmesgpt，LLM 根因调查，Python）

来源：`docs/reference/opentelemetry.md`（官方文档，gh api raw 读取）。走 OTel/OTLP 而非 /metrics 拉取；未设 `OTEL_EXPORTER_OTLP_ENDPOINT` 时零开销 no-op。

| 指标 | 类型 | 维度 | 对应 mutong 域 |
|---|---|---|---|
| `gen_ai.client.token.usage` | Counter | model, system, token_type(input/output) | **LLM token 消耗（mutong 缺 Prometheus 出口）** |
| `holmesgpt.investigation.count` | Counter | model | 已有 diagnosis_total（但缺 chat 路径） |
| `holmesgpt.investigation.duration` | Histogram | model | 已有 diagnosis_duration_seconds |
| `holmesgpt.investigation.iterations` | Histogram | model | **每次调查的 LLM 迭代轮数（mutong 缺，Agent 多轮工具循环成本不可见）** |
| `gen_ai.client.operation.duration` | Histogram | model, system | **单次 LLM 调用延迟（mutong 缺，只有端到端诊断耗时）** |
| `holmesgpt.tool.call.count` / `.duration` / `.errors` | Counter/Histogram/Counter | tool_name | **工具调用量/延迟/失败（mutong 缺，MCP 工具与诊断工具均无埋点）** |

要点：HolmesGPT 把「调查（端到端）」「LLM 调用（单次）」「工具调用」三层分开计量，token 按 input/output 分型——mutong 只有端到端一层。

### 2.3 Robusta（robusta-dev/robusta，K8s 告警富化/自动修复，Python）

来源：`docs/setup-robusta/robusta-runner-metrics.rst`（官方自监控文档，含真实 /metrics 输出样例）。

| 指标 | 类型 | 标签 | 对应 mutong 域 |
|---|---|---|---|
| `discovery_errors_total` / `discovery_process_time` | Counter/Summary | — | 资源发现失败与耗时（mutong 拓扑同步 ForceSyncResources 无对应指标，**缺**） |
| `playbooks_errors_total` / `playbooks_process_time` | Counter/Summary | source（含 manual_action） | 修复动作执行失败/耗时按触发源（**mutong executor 缺**；source 标签区分自动/手动值得借鉴） |
| `queue_event_total` | Counter | queue_name, status(queued/processed) | 队列进出计数（mutong 告警批处理有 latency 无进出计数） |
| `queue_process_time` / `queue_size` | Summary/Gauge | queue_name | 队列处理耗时与**当前深度**（mutong 缺队列深度） |

### 2.4 Alertmanager（prometheus/alertmanager，告警路由/通知，Go）

来源：`notify/metrics.go`、`dispatch/metric.go`、`api/metrics/metrics.go`（main 分支，gh api raw 读取）。

| 指标 | 对应 mutong 域 |
|---|---|
| `alertmanager_alerts_received_total` / `alerts_invalid_total` | 接收已有；**非法 payload 计数 mutong 缺**（webhook 400/解析失败不可观测） |
| `alertmanager_notifications_total` / `notifications_failed_total` | 已有 alerts_notified_total，但**无失败计数**（且线上 channel="" 恒 0，通知路径未启用） |
| `alertmanager_notification_requests_total` / `requests_failed_total` | 通知请求级重试观测（mutong 无通知重试，暂不适用） |
| `alertmanager_notifications_suppressed_total`（silenced/inhibited/muted 原因） | 已有 alerts_suppressed_total{reason}，口径一致 ✓ |
| `alertmanager_notification_latency_seconds` | 已有 alert_processing_duration_seconds 近似 |
| `alertmanager_dispatcher_aggregation_groups` / `alert_processing_duration_seconds` | 批处理分组数与耗时；mutong 有批处理 latency ✓ |

### 2.5 K8sGPT（k8sgpt-ai/k8sgpt，K8s AI 诊断，Go）

来源：`pkg/analyzer/analyzer.go:28-31`、`pkg/server/server.go:148-159`（gh api raw 读取）。

- 唯一业务指标 `analyzer_errors{analyzer_name,object_name,namespace}`（GaugeVec）：按分析器×对象暴露发现的问题数。
- server 模式 `/metrics` 只挂 `promhttp.Handler()`（默认 registry），无其他自定义埋点。
- 结论：K8sGPT 自身可观测性**弱于 mutong 现状**，不作为补齐参照；其「按对象暴露问题数」思路与 mutong 巡检（inspection）域可对照，但 mutong 巡检结果已落库可查，不必重复造指标。

## 3. 差距矩阵与落地性裁定

| # | 缺口 | 社区依据 | 落地性 | 理由 |
|---|---|---|---|---|
| G1 | 对话路径诊断埋点（path="chat"） | HolmesGPT investigation.count 不分入口 | ✅ | 已实施：`RecordChatCompletion` 只记 total/duration，不污染置信度直方图 |
| G2 | LLM token Prometheus 出口 | HolmesGPT gen_ai.client.token.usage；Keep 无 | ✅ | 已实施：Eino Generate/Stream 与 HTTP provider 均只累加真实 usage；只要服务端已返回 usage 就记录，无论最终成败；无 usage 不估算 |
| G3 | 单次 LLM 调用延迟 + 迭代轮数 | HolmesGPT operation.duration / investigation.iterations | ✅ | 已实施：调用全流耗时含失败；Agent 轮数含重试、每次运行 Observe 一次 |
| G4 | 工具调用量/延迟/失败（tool_name） | HolmesGPT tool.call.*；Robusta playbooks source | ✅ | 已实施：覆盖两个工具入口；tool 仅取已注册名，未知统一为 `unknown` |
| G5 | 执行器域：执行量/状态/失败类型/耗时 | Keep workflows_*；Robusta playbooks_* | ✅ | 已实施：action/kind/result 全部白名单归一，只计同步派发段，不带对象名标签 |
| G6 | 待审批队列深度 gauge | Keep queue_size；Robusta queue_size | ✅ | 已实施：无标签 Gauge，只报当前 pending 数；approved/rejected 是历史累计，不混入当前状态 |
| G7 | 告警处理完成量/失败量 | Keep events_processed/error_total | ✅ | 已实施：被抑制告警也计 processed；received 与 processed 差额=panic 丢弃；阶段失败由 errors{stage} 单独观察 |
| G8 | webhook 非法 payload 计数 | Alertmanager alerts_invalid_total | ✅ | 403/400 排查本次靠翻日志，有指标可直接告警 |
| G9 | 通知失败计数 | Alertmanager notifications_failed_total | 🔶 | mutong 通知路径未启用（notified_total 恒 0、channel=""），先启用通知再补失败计数，顺序不能反 |
| G10 | 拓扑同步失败/耗时 | Robusta discovery_* | ✅ | 本次日志实测重启窗口大量 `Session pool has been closed` 写边失败，无指标不可告警 |
| G11 | 队列进出计数（queued/processed） | Robusta queue_event_total | ❌ | mutong 告警批处理是同步 worker 池（alert_service.go:389-390），无持久队列，进出计数与 received/processed 重复 |
| G12 | OTel/OTLP 推送体系 | HolmesGPT 全量 OTel | ❌ | mutong 已有 VM 拉取链路且 deploy/ 有 otelcol values 但未启用；双体系并存增加运维面，拉模式够用 |
| G13 | tenant_id 多租户标签 | Keep 全指标 | ❌ | mutong 单租户部署，标签无意义 |
| G14 | analyzer_errors 按对象 gauge | K8sGPT | ❌ | 对象级高基数；巡检结果已落库，走 API 查询 |
| G15 | 通知请求级重试指标 | Alertmanager notification_requests_* | ❌ | mutong 无通知重试机制，指标无宿主 |

## 4. 分期规划（P0-P3 已实施；G9 待通知启用）

### P0 看板与规则补齐（已实施；零代码，改 JSON/YAML + Grafana API）
1. 看板加 3 面板：告警接收/抑制速率（alerts_received_total、alerts_suppressed_total by reason）、诊断耗时 p50/p90（diagnosis_duration_seconds by path）
2. vmalert 增自监控规则（dg-one 那套 CM，与仓库 deploy/logging/vmalert-rules.yaml 同步）：
   - MutongHighMemory：process_resident_memory_bytes > 2GiB for 10m（warning；历史峰值 2.2G、宿主有 OOM 史）
   - MutongGoroutineLeak：go_goroutines > 3000 for 30m（warning；当前基线 ~1485）
   - MutongEnrichmentDegraded：rate(alert_enrichment_degraded_total[10m])*60 > 1 for 15m（warning）
3. 仓库 deploy/logging/vmagent-mutong-scrape.yaml target 对齐线上（127.0.0.1→10.225.14.82，一行）
4. `llm_fallback_total` 面板改名「LLM 调用结果速率」消除语义误导（不改指标名，避免断历史序列）

### P1 埋点补齐第一批（已实施；小改动，复用现有 metrics 结构）
- G1 chat 路径埋点（沿用已出方案）
- G7 alerts_processed_total / alerts_process_errors_total{stage}
- G8 webhook_invalid_total{reason}
- G10 topology_sync_errors_total / topology_sync_duration_seconds
- G6 executor_pending_plans gauge（无标签；只报当前待审批数）
验收：新指标在 /metrics 出现且 VM 可查；对应看板面板有数据；单测覆盖计数路径。

### P2 LLM 与工具层（已实施）
- G2 `llm_tokens_total{token_type="input"|"output"}`：Eino Generate/Stream 与 HTTP provider 均只累加真实 usage；只要服务端已返回 usage 就记录，无论最终成败；无 usage 不估算。
- G3 `llm_call_duration_seconds`（单次调用全流耗时，含失败）+ `agent_iterations`（一次 Agent 运行内模型调用轮数，含重试）。
- G4 `tool_calls_total{tool,result}` / `tool_call_duration_seconds{tool}`：覆盖 MCP `ExecuteTool` 与 Eino `MCPToolAdapter`；tool 仅取已注册名，未知统一为 `unknown`。
验收：对话与告警诊断两条路径都出数；token 与真实 usage 对账一致；工具标签不出现外部原值。

### P3 执行器域（已实施）
- G5 `executor_executions_total{action,kind,result}` / `executor_execution_duration_seconds{action}`：只计 `K8sExecutor.Execute` 同步派发段，异步 verification 不计入；`RecordAudit` 仅落待审批提案，不计 executions。
- action 归一为 13 个已知动作 + `unknown`；kind 按实际作用对象映射到封闭集合；result=`success|failed|pending|rejected`。
- G9 通知失败计数仍排在通知功能启用之后：现有 `alerts_process_errors_total{stage="notify"}` 已覆盖主通道失败出口，但通知未启用且 channel 口径未统一。

### 明确不做
G11-G15（理由见 §3）；拓扑 bucket 扩容（现面板用 sum/count 均值，不受 bucket 封顶影响，仅将来做分位数时再议）；monitoring ns 双链路收编另案（见本会话审查 P1-1，不混入本规划）。

## 5. 风险与约束

- 高基数红线：所有新指标标签禁止 pod/instance 级对象名（K8sGPT object_name 与 Keep workflow_id 的教训），tool/action/kind/result/reason 为封闭枚举
- 指标命名沿用现有无 namespace 前缀风格（alerts_*、diagnosis_*），不引入第二套前缀约定；新增域用 executor_*、llm_*、tool_*、topology_sync_*
- CounterVec 懒创建问题：新 Vec 指标需在启动时初始化零值序列（参照 alert_service.go:231 对 alerts_active 的处理），否则重启后面板 No data
- 每项实施走仓库方案确认流程；P0 涉及线上 Grafana/vmalert CM 变更需单独报批
- CHANGELOG.md:208 声称 token 追踪已含 Prometheus，与代码不符（只有日志+atomic），实施 G2 时顺带修正该条目

## 6. 社区依据索引（gh api 实证，2026-12-04）

| 项目 | 读取路径 | 方式 |
|---|---|---|
| keephq/keep | keep/api/core/metrics.py（91 行全文） | contents raw |
| robusta-dev/holmesgpt | docs/reference/opentelemetry.md（Metrics 节全表） | contents raw |
| robusta-dev/robusta | docs/setup-robusta/robusta-runner-metrics.rst（含 /metrics 真实样例） | contents raw |
| prometheus/alertmanager | notify/metrics.go、dispatch/metric.go、api/metrics/metrics.go | contents raw |
| k8sgpt-ai/k8sgpt | pkg/analyzer/analyzer.go:28-31、pkg/server/server.go:148-159 | contents raw + code search |

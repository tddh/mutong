# P1 监控埋点实施方案

> 2026-12-04 起草并实施。上游规划：`docs/metrics-community-gap-plan.md` §4 P1（G1/G6/G7/G8/G10）。
> 全部入口经代码定位与测试实证；P1 已部署，P2/P3 已实施并部署到 tf001。

## 0. 关键事实修正（影响方案范围）

**chat 主路径走 Eino；HTTP provider 是兼容回落路径**：
- `config.GetLLMProvider` 在 LLM 已启用且 API Key 非空时先构造 Eino chat model，只有创建失败才回落 HTTP；生产配置满足 Eino 构造条件。
- `askChat`（diagnosis_controller.go:826）按 provider 类型分发：eino → `askChatWithEino`；HTTP → 本函数内轮次循环（≤5 轮，`DiagnoseChatWithToolsStream`）。
- `TokenTrackingChatModel` 包 Eino 路径；Eino Stream 末 chunk 已携带真实 usage，但实施 P2 前未聚合。HTTP 路径原 `ChatResponse` 不含 usage，流式解析也未取 usage。
- **结论**：P1 两条 provider 分支都埋 chat 计数/耗时；G2 token 指标在 P2 实施——Eino Stream 聚合真实 usage，HTTP 流请求加 `stream_options.include_usage` 并解析 usage chunk；严格网关 400 且响应正文点名 `stream_options` 时自动去掉该字段重试一次；只要服务端已返回 usage 就记录，无论最终成败，无 usage 不估算。

## 1. 任务分解（5 项，全部小改动）

### T1 chat 路径诊断埋点（G1）

| 项 | 内容 |
|---|---|
| 新指标 | 无新指标名；`diagnosis_total` / `diagnosis_duration_seconds` 增加 `path="chat"` 标签值；`diagnosis_confidence` 不记（对话无置信度输出） |
| 埋点位置 | ① `askChat` HTTP 分支：入口 `start := time.Now()`，三个出口（正常 done :1021、错误 :949-951、轮次耗尽 :1026-1027）统一经 defer 记 `RecordDiagnosis("chat", time.Since(start), 0)`——confidence 传 0 会污染置信度直方图，**改为新增 `RecordChatCompletion(duration)` 只记 total+duration 两个 Vec，不碰 confidence**（diagnosis/metrics.go 加 ~8 行方法）② `askChatWithEino`：同样入口计时 + 出口 defer |
| 废弃路径 | `streamLLMResponse`（:398，nolint:unused，旧端点已注释）**不埋** |
| 口径 | path="chat" 计「一次 ask 请求完成」（含错误完成），与告警引擎 path="llm"/"rule" 的「一次诊断完成」语义并列；错误完成也计数，失败面由 T2 的 errors 指标承担（chat 错误暂只在日志，P2 补 result 标签） |
| 测试 | diagnosis 包新增用例：RecordChatCompletion 后 diagnosis_total{path="chat"} +1、duration count +1、confidence count 不变（testutil.ToFloat64） |
| 工作量 | ~0.5h（2 处 defer + 1 方法 + 1 测试） |

### T2 告警处理完成/失败计数（G7）

| 项 | 内容 |
|---|---|
| 新指标 | `alerts_processed_total`（Counter，无标签）、`alerts_process_errors_total{stage}`（CounterVec，stage 封闭枚举：enrich/suppress/route/save/notify/panic） |
| 口径 | processed = 走完 processSingleAlert 并返回结果的条数（含降级成功）；**与 received 的差额 = panic 丢弃**（:402-407 panic 分支产 nil alert，不计 processed）。stage 错误计「降级继续」的失败（enrich 超时走 fallback :455、save 失败仍返回 :497 等），不是「处理中断」——面板描述必须写明，否则误读 |
| 埋点位置 | `processSingleAlert`（alert_service.go:448）：各 err 分支 +1 对应 stage；返回前 processed +1。panic 分支（Process :399-407）errors{stage="panic"} +1。`ProcessExternal`（:590）同口径补 save/notify 两处 |
| 零值初始化 | errors CounterVec 启动时按 6 个 stage 预创建零值（参照 alert_service.go:205 注释的既有做法）；processed 普通 Counter 注册即有 |
| 测试 | alert 包：构造 enrich 失败/save 失败用例断言对应 stage 计数；正常路径 processed+1 |
| 工作量 | ~1h |

### T3 webhook 非法请求计数（G8）

| 项 | 内容 |
|---|---|
| 新指标 | `webhook_invalid_total{reason}`（CounterVec，reason 封闭枚举：untrusted_ip/bad_signature/replay/body_too_large/bad_payload/external_unauthorized） |
| 埋点位置 | ① AuthMiddleware 403 分支（auth_middleware.go:34）→ untrusted_ip ② WebhookSignatureMiddleware 401（webhook_verifier.go:202）→ bad_signature；VerifySignature 内重放拒绝 → replay、413（:119）→ body_too_large ③ HandleWebhook ShouldBindJSON 400（alert_controller.go:42-47）→ bad_payload ④ HandleExternalWebhook 400（:162-167）→ bad_payload；external 鉴权拒绝（webhook_verifier.go:157-164）→ external_unauthorized |
| 归属 | 指标定义放 services/alert/metrics.go（与其他告警域指标同处），controllers 引用包级函数 `alert.RecordWebhookInvalid(reason)`——避免 controllers 自建第二套注册 |
| 零值初始化 | 6 个 reason 启动预创建 |
| 现网意义 | monitoring ns 链路每 10s 的 403 将直接可见（当前只能翻 GIN 日志）；该缺口本身另案，不在本任务修 |
| 测试 | 复用 auth_middleware_ip_test / webhook_verifier_test 既有拒绝用例，追加计数断言 |
| 工作量 | ~1h |

### T4 拓扑同步失败/耗时（G10）

| 项 | 内容 |
|---|---|
| 新指标 | `topology_sync_errors_total`（Counter）、`topology_sync_duration_seconds`（Histogram，buckets 1/5/10/30/60/120/300） |
| 口径裁定 | **errors 计 ForceSyncResources 每轮真实失败**（LOOKUP 失败 / listFailed 跳过标删），不计单条 InsertEdge 失败——写边失败量极大（12-03 重启窗口刷屏），逐条计数会把同步失败与写边失败混在一个指标里；写边失败尚未纳入当前分期（不随 P2 LLM/工具指标实施）。**`totalGVRs==0` 的启动中止（informer 未就绪）不计 errors**：每次进程启动都会走到，按失败计数会周期性假告警（评审修正，2026-12-04） |
| 埋点位置 | ForceSyncResources 入口 defer 记 duration；err 分支记 errors。StartPeriodicCleanup 每 tick 调 ForceSyncResources 的路径自动覆盖 |
| 归属 | 指标定义放 services/diagnosis/metrics.go 还是新建 services/k8sresource_metrics.go？**裁定：放 diagnosis/metrics.go 拓扑域旁**（topology_nodes_count 等同域），k8sresource 包引用，避免第三个注册点 |
| 测试 | 构造 graphDB mock 返回 err，断言 errors+1、duration count+1 |
| 工作量 | ~1h |

### T5 待审批计划 gauge（G6）

| 项 | 内容 |
|---|---|
| 新指标 | `executor_pending_plans`（Gauge，无标签——status 维度裁定只报 pending 一个数，approved/rejected 是历史累计不是当前状态，报出来语义错） |
| 数据源 | auditStore 已有 `isPendingAudit`（executor.go:104）与 Count(filters)；**需确认 Count 是否支持 pending 过滤**（pg_store.go:22 注释「状态页等只需总数」），不支持则加 `CountPending()`（memory 遍历 isPendingAudit；PG 用 approved_by='' AND auto_executed=false AND success=false AND message NOT LIKE cancelled 前缀） |
| 发布方式 | 复用既有周期：AlertService StartStatsSync ticker 或 executor 侧新 ticker（30s）调 CountPending → Set。**裁定：executor 侧独立 ticker**，不耦合 alert 生命周期；executor 未启用时 gauge 恒 0（启动即 Set(0)） |
| 测试 | memoryAuditStore 造 2 pending + 1 approved + 1 cancelled，断言 gauge=2 |
| 工作量 | ~1.5h（含 CountPending 两实现） |

## 2. 处理流程（实施顺序与依赖）

```mermaid
flowchart TD
  A[T2 alerts_processed/errors<br>alert/metrics.go + alert_service.go] --> B[T3 webhook_invalid<br>同文件注册 + 3 个 controller 拒绝分支]
  B --> C[T1 chat 埋点<br>diagnosis/metrics.go + diagnosis_controller.go 两分支]
  C --> D[T4 topology_sync<br>diagnosis/metrics.go + k8sresource_nebula.go]
  D --> E[T5 executor_pending_plans<br>CountPending + ticker]
  E --> F[本地验证: go build + 五包单测 + go vet]
  F --> G[部署报批: 二进制替换 + 重启<br>沿用 12-02 稳妥流程]
  G --> H[线上验收: /metrics 新序列 + VM 查询 + 看板 P1 面板]
```

T2→T3 相邻（同注册文件）；其余无硬依赖，顺序只为减少上下文切换。

## 3. 验收标准

1. **本地**：`go build ./...` 零错误；alert/diagnosis/executor/controllers 四包单测全绿（含新增用例）；`go vet` 零告警
2. **零值序列**：重启后无事件期间，/metrics 中 alerts_processed_total=0、webhook_invalid_total 6 reason 全 0、executor_pending_plans=0、topology_sync_duration_seconds_count=0（Histogram 注册即有）；alerts_process_errors_total 6 stage 全 0
3. **事件驱动出数**：测试告警（nginx 镜像改坏复测流程，需单独批准）后 processed≥1、diagnosis_total{path="chat"} 在界面问一句后 ≥1、 ForceSync 周期后 duration count≥1
4. **看板**：P1 面板（处理完成vs失败、Webhook 非法、chat 曲线、拓扑同步、待审批 stat）按预览稿布局补入 dashboard JSON 并推 v5（线上变更另批）
5. **不回归**：现有 17 指标名/标签不变；alerts_active 启动即发布行为不变；vmalert 7 条规则不受影响

## 4. 风险与约束

- **confidence 污染**：chat 无置信度，严禁走 RecordDiagnosis(path,dur,0)（会把 0 灌进 diagnosis_confidence 直方图拉低 p50）——T1 用独立方法只记两个 Vec
- **高基数红线**：全部新标签为封闭枚举（stage/reason），无对象名
- **errors 语义**：T2 的 stage 错误是「降级继续」不是「处理中断」，面板 description 必须写明；processed 与 received 差额只反映 panic 丢弃
- **线上 provider 未确认**：T1 两条分支都埋，实施时用启动日志确认主路径，验收以主路径出数为准
- **G2 移回 P2**：HTTP 流式无 usage，需 stream_options.include_usage + chunk 解析改造，不在本期
- 部署沿用 12-02 教训：source .envrc.local + set +H、校验变量数与 REDIS 密码长度、同文件系统 mv -f 原子替换、备份旧二进制
- 文档同步：PROJECT_ARCHITECTURE.md 指标表补 5 个新指标；CHANGELOG 新增条目（顺带修 :208 token 追踪失实表述——该条声称含 Prometheus，实际只有日志，G2 未做前改为「日志与内存累计」）

## 5. 工作量汇总

| 任务 | 估时 | 改动文件 |
|---|---|---|
| T1 chat 埋点 | 0.5h | diagnosis/metrics.go、controllers/diagnosis_controller.go |
| T2 processed/errors | 1h | alert/metrics.go、alert_service.go |
| T3 webhook_invalid | 1h | alert/metrics.go、auth_middleware.go、webhook_verifier.go、alert_controller.go |
| T4 topology_sync | 1h | diagnosis/metrics.go、k8sresource_nebula.go |
| T5 pending gauge | 1.5h | executor/executor.go、pg_store.go、新 ticker |
| 验证+文档 | 1h | 四包单测、架构文档、CHANGELOG |
| **合计** | **~6h** | 部署与看板 v5 另批另计 |

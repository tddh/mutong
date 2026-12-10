# Changelog

## [Unreleased]

### Added

- 告警状态对账 `alert.reconcile`（2026-12-10）：以 vmalert remoteWrite 落入 VM 的 `ALERTS{alertstate="firing"}` 为权威活跃集，定时比对本地 firing，身份键（alertname|namespace|pod|container|cluster）不在权威集且静默超 graceMin 者标 resolved，兜底发送端漏发/AM 超时丢弃恢复；权威集查询失败或为空不动数据；配置 enabled/prometheusUrl/intervalSec/graceMin（见 config.alert.yaml.example）
- 告警链路可观测（2026-12-10）：webhook 入口日志 Debug→Info（groupKey/status/alertCount）；新增 `alert_webhook_in_flight` gauge 与 `alert_webhook_deadline_exceeded_total` counter；`alerts_process_errors_total{stage}` 枚举增加 deadline；对账每轮刷新 alerts_active gauge
- mutongctl 契约全面对齐（CLI 21 个命令模块）：既有命令修复 logs search 参数名 q→query、logs pod namespace 必填、--since 支持 15m/1h/2d 自动换算整数分钟、metrics kind 大小写规范化、inspect list 补 start/end 与 {reports,count} 包装解析、alert suppression 解 {ruleEngine} 包装、system status/stats overview/retro get/retro search/inspect trend DTO 对齐服务端真实结构、告警 DTO 改 models/alert.ProcessedAlert（富化字段为真实字段）、terminal WebSocket 携带登录 token、exec audit 补 fingerprint 过滤与 timestamp、查询参数统一 url.Values 转义（PromQL 含 +/&/空格不再出错）、长任务（巡检执行/复盘生成/诊断）统一 5 分钟超时
- mutongctl 新增命令：exec approve/toggle/diagnose-and-execute（强制 --confirm + admin 门禁，409 三语义透出）、diagnose rerun/tools/mcp/chat（context/ask/会话管理）、inspect rules CRUD+toggle、metrics catalog/health、alert sources/health、topo suggest/edges/metadata/define（search 改服务端模糊匹配）、retro update/resource、stats total/backfill、trace query/spans/services、terminal namespaces/pods/containers、biz calls/app、auth me、logs warn/info；list 六命令支持 --page/--page-size 与 totalCount 截断提示；get pod/node 改按 totalCount 循环翻页查找（此前单页 500 截断会误报 not found）
- mutongctl 输出与护栏：-o table 实现真实对齐表格（此前为提示语+JSON 假实现），默认输出保持 json 不变；403 统一提示 admin 角色/--admin-key；新增三层契约测试（A 层真实 models marshal→CLI 解析、B 层真实 controller+httptest、C 层路由覆盖+豁免表，支持嵌套 group 前缀递归解析），CI go test ./... 自动入闸；修复 Justfile cli-skill-dst 变量嵌套不展开导致 skill 分发到字面量目录的既有 bug
- mutongctl diagnose chat ask 适配服务端真实 NDJSON 事件流（此前按单一 JSON 解析必然报错）：client 新增 DoStream 逐行读取，聚合 token/stream_chunk 内容、tool_call 工具名与 exit 事件 session_id；已知上游 Eino ADK 对同一轮输出可能双发全量+增量事件（Web UI 同样直接拼接），CLI 与 UI 行为一致按序拼接、仅跳过整段精确重发
- 服务端单点修复：GET /monitoring/metrics/Node 不再强制 namespace（Node 为集群级资源，与 MCP/UI 传参一致；此前 Web UI 的 Node 指标同样 400）；namespaced 类型校验不变
- 声明式抑制规则真实接线：`routing.inhibition.rules`（source/target 条件、`${source.xxx}` 变量、same_node/same_owner/calls_app_upstream/calls_app_downstream 作用域、timeWindow）由新匹配器 `services/alert/inhibition_rules.go` 评估，规则抑制决策落 `inhibition_records` 审计表；`inhibition.exceptions` 与 `suppressor.*Exceptions` 合并生效
- Stakeholder 影响通知配置化：`routing.impactRouting`（开关、severity 降级映射、最大跳数、排除本团队、通知去重间隔）接入路由与通知器，渠道支持 Slack/钉钉
- 告警分组聚合接线：`routing.aggregation`（groupBy/groupWait/groupInterval）构造聚合器并随服务启动/停止，FlushReady 按组龄过滤
- 自动诊断接入带 MCP 工具的 Eino ReAct Agent（`wireDiagnosisAgent`）：按需查询指标/日志/相似案例，并发上限 2，饱和/失败降级单次 LLM → 纯规则；Agent 模式与单次模式共享上下文渲染与 JSON 契约
- ImagePull 规则直判快路径：alertname/summary 命中或图快照 waiting.reason 命中镜像类枚举时规则直接给 0.9 分跳过 LLM；`refinePodCauseBySnapshot` 快照精化不受自定义告警名影响；OOM/CPU 知识库条目改 advisory（kubelet 已自动重启，不给 restart_pod）
- 告警详情修复状态徽章（`view/src/utils/remediation-status.js`）：只读聚合执行审计派生（待审批/已验证/就绪待确认/失败），不改告警状态机
- 复盘向量检索链补全：混合检索新增语义召回路（诊断管道以 alertname+summary 转向量检索，新告警无复盘源向量也能命中历史案例）；可选 rerank 精排（`diagnosis.llm.rerank`，DashScope 原生 text-rerank API，未启用/失败自动退化融合排序）；启动后 `BackfillEmbeddings` 异步补齐存量空向量
- 抑制计数按 fingerprint 去重（`AlertService.markSuppressed`）：AM 重发同一被抑制告警只计一次/落一条审计，恢复后再抑制计新事件；指标 series 启动预发布（gauge 从存储读真实值、counter 0 增量预创建），重启后无事件期间面板不再 No data
- 监控 P1 埋点（对标 Keep/HolmesGPT/Robusta/Alertmanager，方案见 `docs/metrics-p1-implementation-plan.md`）：`alerts_processed_total` 与 `alerts_process_errors_total{stage}`（处理完成/降级失败面，stage 封闭枚举）；`webhook_invalid_total{reason}`（IP 白名单/签名/重放/超限/解析/外部鉴权六类拒绝计数，controllers 拒绝分支接线）；界面 AI 对话 `diagnosis_total{path="chat"}` + `diagnosis_duration_seconds{path="chat"}`（HTTP 与 eino 两条 provider 分支出口 defer，不记 confidence 防污染直方图）；`topology_sync_errors_total` / `topology_sync_duration_seconds`（ForceSyncResources 每轮口径）；`executor_pending_plans` gauge（AuditLogStore 新增 CountPending，memory/PG 双实现，30s 刷新，启动即 0）。全部 CounterVec 封闭枚举启动预创建零值序列；新增 8 个单测用例
- 监控 P0 配置（零代码）：vmagent 抓取 target 修正为 `10.225.14.82:8888`；vmalert 规则 4→7（新增 MutongHighMemory / MutongGoroutineLeak / MutongEnrichmentDegraded 自监控规则，`deploy/logging/vmalert-rules.yaml`）；Grafana 看板 v5（25 面板）新增告警流水线 row 4 面板与拓扑同步失败/耗时面板，内存面板加 2GiB 阈值线
- 历史待审批残留清理（2026-12-04，数据运维）：`executor_pending_plans` 上线即 1413，核查确认全部产生于 12-03 去重/作废机制上线前（09-01~12-01，对应告警均已恢复或无告警行）；事务内批量置 `cancelled:historical pending cleanup 20261204` 前缀作废（UPDATE 1413，未删行），DB/metrics/VM 三方对账归零，原值备份可回滚
- 监控 P2 LLM 调用结果：新增 `llm_calls_total{origin,result}`（origin=chat/diagnosis/postmortem/other，result=success/error），Eino `TokenTrackingChatModel`（Generate/Stream）与 HTTP provider 七个调用出口统一埋点，覆盖界面 AI 对话、自动诊断与复盘分析；启动预创建 8 条零值序列。Grafana 面板 id10 改查该指标，不再依赖只覆盖自动诊断降级分支的 `llm_fallback_total`
- 监控 P2 LLM 与工具埋点：`llm_tokens_total{token_type}` 只累加 Eino/HTTP 响应真实 usage（只要已返回 usage 就记，无论最终成败；无 usage 不估算）；`llm_call_duration_seconds` 记单次调用全流耗时（含失败）；`agent_iterations` 记一次 Agent 运行内模型调用轮数（含重试）；`tool_calls_total{tool,result}` / `tool_call_duration_seconds{tool}` 覆盖 MCP `ExecuteTool` 与 Eino `MCPToolAdapter`，tool 仅取已注册名、未知统一为 `unknown`。Eino Stream 用管道透传并聚合末帧 usage；HTTP OpenAI 流请求启用 `stream_options.include_usage`，Anthropic 流解析 `message_start/message_delta` usage
- 监控 P3 执行器埋点：`executor_executions_total{action,kind,result}` / `executor_execution_duration_seconds{action}` 只计 `K8sExecutor.Execute` 同步派发段，异步 verification 与仅落待审批提案的 `RecordAudit` 不计入；action/kind 全量白名单归一，result=`success|failed|pending|rejected`；启动预创建零值 series。G9 通知失败计数因通知链路未启用暂不实施
- Grafana 仓库看板扩至 35 面板：新增 P2「LLM 与工具」6 面板与 P3「执行器」2 面板，拓扑行下移；已推送线上 v6
- P2/P3 部署（2026-12-04，tf001）：新二进制 178,173,649 B / sha256 `82463af1…`，新 PID 3524151，healthz 200；旧件备份 `/root/code/mutong/artifacts/mutong-linux-amd64.bak-p2p3-20261204`。Grafana 推送前备份 `/root/monitoring-p0-backup-20261204/dashboard-v5-before-p2p3.bak.json`
- 文档口径同步（2026-12-09 全面评估，基线 5ca5f05 → 85e92d4）：README 中英/架构文档/TODO/ROADMAP/evolution/SECURITY/配置模板/CLI 手册按代码事实修正——MCP 工具 36=25 诊断+11 执行（含 update_retrospective/scale_workload/rollout_undo_workload）、执行动作 14 类、拓扑渲染引擎口径（force-graph+d3-force，G6 仅复盘图）、MTTD 占位/因果链启发式如实标注、多集群「随机取一项」语义、Nebula 缺失阻断启动/PG-less SeedClients panic/Kafka 空 broker 假成功、生产端无重试（重试在消费端）、query_builder 死代码、vmalert 分组 K8s 3+Mutong 4、Grafana 29 面板+6 row、ServerConfig/auth lifespan 死配置与 embedding 维度陷阱警示、CLI --server/--token/-s/terminal 已知缺陷警示、发布实态（tag 未推送/无 Release/ghcr 404）；TODO 新增 17 项 P1 待整改清单；新增 docs/evaluation-report-2026-12-09.md（16 切片全量精读+实证复核，含 §15 新 HEAD 复核补记）

### Fixed

- 告警抑制器锁序死锁（2026-12-09 事故根因，`services/alert/suppressor.go`）：checkCausalSuppression 持 indexMu 读锁期间再取 activeMu 读锁，与 updateActiveAlerts/evictStaleAlerts 的 activeMu→indexMu 写序交叉等锁，firing/resolved 并发碰撞时 worker 永久挂起 → webhook 不回复 → Alertmanager 重试耗尽丢弃 resolved（线上 7932 次通知失败、10 条孤儿 firing）。现统一 activeMu→indexMu 锁序：读锁内快照下游指纹后再读活跃表；并发死锁复现测试入闸
- webhook 挂死防线（2026-12-10）：Process 单批整体 deadline 8s，到点返回已完成部分、未完成 worker 后台继续落库；富化路径图库查询改 ExecuteWithTimeout 1.5s 服务端上限（NebulaGraphAdapter 新增 ExecuteAndCheckTimeout），图库病态时富化降级而非挂起
- 资源表格搜索（`services/getResource.go`）：GetAllResources 此前忽略 search 参数、仅前端在首 500 条内二次过滤（不选类型搜不到目标）；现分页前按 name/kind/namespace 模糊过滤，search 入缓存键，totalCount/分页随之正确；回归测试入闸
- 执行前一致性守卫误拦（`services/executor/workload.go`、`services/mcp/workload_tools.go`、`services/mcp/exec_tools.go`）：此前比较 `resourceVersion`，而控制器更新 Deployment status（如 ImagePullBackOff/ProgressDeadlineExceeded）也会递增 rv，导致提案后一分钟内审批被误判「目标已变更」拒绝。提案现记录 `metadata.generation`（仅 spec 变化递增），执行前优先比较 generation；旧提案无 generation 时回退 rv，保持兼容；已陈旧的存量提案仍会被 rv 分支拒绝，需重新生成提案后再审批。新增 generation 匹配/漂移/不一致三组回归测试，以及三种 kind 的版本采集测试。
- 已删除 Pod 三态取证（`services/mcp/server.go`、`graph_tools.go`、`services/diagnosis/graph_read.go`）：换镜像/滚动更新后旧 Pod 被删除，告警仍指向旧 Pod 时 `inspect_resource`/`get_ownership_chain` 此前直接 NotFound 或误判「无控制器归属（裸 Pod）」→ 现按三态返回终态结论：API 存活走原路径；API NotFound 且图有节点走历史链（`QueryDeletedOwnershipChain`，child 放开 is_deleted、owner 限存活）附删除前快照+历史事件；图无记录明确「无法取证」。已删除路径绝不输出裸 Pod 判定；`get_pod_logs` NotFound 改终态成功返回引导 ES 历史日志；三处聊天 sysMsg 加防重复搜索规则（NotFound 是终态、禁止换参数重查、取证各查一次）
- AI 诊断对话 markdown 渲染（`view/src/diagnosis/diagnosis.js`）：流式纯换行 chunk 被 `trim()` 过滤丢弃，段落/标题结构破坏（`##` 粘进上一行渲染成普通文本）→ 保留空白 chunk；中文模型常输出无空格标题（`##结论`），CommonMark 不认 → `renderMarkdown` 入口规整（跳过围栏代码块，`(?=[^\s#])` 防回溯改坏规范标题）
- AI 诊断对话排版（`view/src/diagnosis/diagnosis.css`）：段落零间距、标题无层级、长代码块撑爆气泡、助手气泡被压 70% 宽 → 段落间距/行高 1.65/标题分级/pre 限高 280px/助手全宽/表头 nowrap，全部自适应无定宽；用户消息保留 pre-wrap（Shift+Enter 换行），长行内 code `overflow-wrap:anywhere` 防顶破气泡
- 导航「更多」菜单窄视口溢出（`view/src/components/NavBar.js`、`styles/components.css`）：面板左对齐在 ≤1039px 视口伸出右缘 39px 造成整页横滚（visibility:hidden 仍占滚动溢出）→ NavBar 测量后挂 `pop-right` 右对齐，挂载/展开/resize 重算
- 诊断摘要零值元数据（`services/diagnosis/engine.go`）：`buildResult` 此前用只含 RootCauses/Impact 的临时对象生成 Summary，写出「诊断 ID: 空 / 时间: 0001-01-01T00:00:00Z」，经复盘 `enrichFromDiagnosisCache` 带进报告根因字段 → 改为基于完整 result（真实 ID/Timestamp/修复建议）生成摘要
- 复盘向量同指纹去重（`services/retrospective`）：`report.ID` 每次生成都是新 UUID，按 report_id UPSERT 使重生成累积多条向量（检索召回同一事件的过时版本）→ 事务内先删同指纹旧行再插入；存量重复行随下次生成清掉，另提供一次性去重 SQL
- ImagePull 修复引导覆盖首次安装场景（`knowledge_base.go`/`tool_examples.go`/`eino_provider.go`）：原文案一律「改回上一版镜像」，首次安装/仅一个版本时无历史可回滚 → 明确分支：有上一版好镜像改回上一版，无历史则修正当前镜像 tag/digest
- `FaultReportVector.Embedding` 标 `json:"-"`：检索侧刻意不 SELECT 该列，JSON 输出恒 null，曾误导对话 agent 判定「平台向量化链路未生效」→ API/MCP 输出一律不暴露该字段
- 复盘历史页时间窗时区偏移（`view/src/retrospective-history`）：datetime-local 初始值用 `toISOString().slice(0,16)` 填的是 UTC 墙钟，后端按服务器时区解析，+0800 下窗口整体早 8 小时（最近 8 小时的记录被漏掉）→ 新增共享工具 `utils/datetime.js`：输入框按浏览器本地时区显示，提交 API 前转带时区 RFC3339
- 验证诚实性（`services/executor/verify.go`）：改名重建（Deployment/RS/Job）按「当前 Pod − 执行前兄弟 UID 集合」识别真替身，不再对名字序第一个 Pod 下结论（避免健康兄弟冒充新 Pod）；替身须持续就绪 ≥30s 且重启次数不增长才算稳定（防 OOM 间歇 Ready 蒙混）；就绪后宽限 60s 回查触发告警，仍 firing 记「就绪·待告警恢复确认」success=true（resolved 链路延迟内属正常，不判失败），已 resolved 记「执行验证通过」；knownGood 仅 !firing 时写（可选注入 `AlertStatusReader`，nil 时退化为仅就绪检查）
- 抑制语义（`services/alert/suppressor.go`、`inhibition_rules.go`）：拓扑路径按身份跳自身而非 `maxDepth=len-1` 砍尾，修复 Owner（Deployment）告警压不了自己 Pod 的漏压；Node 父告警只认 Node 自身告警，修复同节点兄弟 Pod 互相误抑制；声明式 `same_owner` 加同 namespace 守卫、`calls_app` 按应用实例 (name, namespace) 匹配源（`BusinessAppRef` 增 Namespace 字段，`enrichBizCalls`/`QueryBusinessAppCalls` 填充），修复跨 ns 同名误抑制；因果链下游索引键改用下游自身 ns
- 长故障降噪（`services/alert`）：活跃告警增 `LastReceivedAt`，老化与抑制源新鲜度改按「最近收到 firing 信号」判定（而非 StartsAt），长燃根因持续重发即持续抑制衍生告警，不再超窗即失效
- `restart_pod` 裸 Pod 守卫（`services/executor/executor.go`）：无控制器的裸 Pod 驱逐后不会重建，拒绝重启（与 `delete_pod` 一致），堵住唯一自动白名单动作的不可逆减副本风险
- MCP `search_similar_cases` 自然语言检索（`services/mcp/server.go`）：接入 embedder 后 query 转向量走真实相似度检索；未配置 embedding 时诚实报错；工具描述按 embedder 可用性条件声明 query 参数，不再承诺不兑现的能力
- 复盘向量检索链五层断链修复（历史 82 条向量全空、检索从未命中）：① EinoLLMProvider.GenerateEmbedding 硬编码 stub → 委托装配层注入的独立 HTTP embedder；② 装配层 eino 分支跳过 embedding 配置 → 提前共用；③ GORM 把 []float32 绑定为 record 遭 pgvector 拒（42804）→ 回填与复盘写入侧显式 `?::vector`；④ 线上列 vector(1536) 与模型 1024 维不匹配 → ALTER 对齐；⑤ pgvector 字符串返回不能 Scan 进 []float32 → 检索排除 embedding 列、源向量字符串解析
- 图快照读取双重 JSON 编码（`services/diagnosis/graph_read.go`）：resource_define 写入侧对 JSON 字符串再 json.Marshal，FetchResourceDefine/QueryWorkloadRevisions 直接 UnmarshalJSON 静默失败 → 先 strconv.Unquote；归属链快照边 LIMIT 截断停在 ReplicaSet 误判 CRD → 链尾非终点时回退完整图查询
- 抑制三修复：owner 查询两跳上溯到模板终点（单跳只取 ReplicaSet 致 Deployment 父告警压不住 Pod）；AM 路径被抑制告警不再进自动诊断；因果抑制加 severity 门槛（下游 warning/info 不压上游 error/critical）
- bridge 动作治理：未识别 action 不再猜测（return nil,false），补 update_workload_image/rollout_restart_workload/adjust_resource_limits 显式映射；诊断计数互斥口径（llmCalls 仅成功分支计）
- 待审批计划按告警周期去重（`services/executor/auto_diagnosis.go`、`pg_store.go`）：Alertmanager 对持续 firing 告警每 group_interval 重发，每次重发都落一条「待审批」审计——2026-10-04 一天刷出 58.9 万条（占审计表 739MB 的 99.7%）。`HasPendingPlan(fp, StartsAt)` 以告警周期划界，同周期已有待审批计划不重复落库；审批后或新周期可再生成
- 待审批计划生命周期闭环：resolved 到达即 `CancelPendingPlans` 作废该周期 pending（`cancelled:` 前缀），审批接口对作废记录返回 409；被抑制告警的 resolved 也放行进自动诊断管道，否则旧计划残留仍可被审批执行；落 pending 与 markResolved 共用 cycleMu 串行，不产生「恢复后才落库」的孤儿计划；恢复标记 30min TTL 防泄漏
- `/api/v1/executor/status` 全量拉取审计日志只为取 len()（59 万行 9.94s）→ 改 `count(*)`（DB 层 72ms，历史垃圾清理后 1ms）；`AuditLogStore` 新增 Count/HasPendingPlan/CancelPendingPlans
- 混合检索数据竞争（`7bc8695`）：`HybridRetriever.Search` 的 fp 路与语义路两个 goroutine 无锁并发写同一 `vectorResults` → 各写各的局部变量，`wg.Wait` 后合并；`fuseAndRank` 双路同 fp 按本路名次赋分取高分（此前拼接后按全局下标压分，语义路靠后结果被无故扣分）；补 `Search` 真实入口的 `-race` 用例
- `7bc8695` 的竞态用例改为真实并发写入，检索器抽接口可注入（`5b8ad16`）；executor 路径补 `audit_dedup_test.go`、`auto_diagnosis_lifecycle_test.go`
- Grafana 自身监控面板：活跃告警查询补 status="firing" 过滤（resolved 不再计入「活跃」）；状态页抑制率分子超分母显示 —

### Changed (defaults)

- 抑制器默认 `timeWindowSeconds` 300→14400（4h）、`maxAlertAgeMinutes` 60→360（6h）：窗口/老化按 `LastReceivedAt` 判定，默认值须覆盖 Alertmanager 重发间隔（`repeat_interval` 默认 4h），否则长燃根因在两次重发之间被误判失活。AM 重发间隔不同时应相应调整 `timeWindowSeconds`

- 抑制器：`lastCleanup` 竞态加锁；过期告警驱逐同步清理业务索引（修复永久误抑制）；父节点匹配区分 namespace（Node 除外）
- Kafka 消费 Added 分支：已删顶点拒绝复活（`isAlreadyDeleted` 守卫，防乱序 Added 覆盖 Deleted）
- 复盘 Markdown 导出优先读取存档（保留人工修正 Final 字段），不再每次导出触发重生成 UPSERT 覆盖；向量 upsert 仅在成功生成新 embedding 时更新该列
- 仪表盘概览告警/巡检计数接入真实数据源（此前硬编码 0）
- PagerDuty 聚合通知 payload 补必填 `severity`，dedup_key 按批次区分（此前固定值导致所有聚合合并为单 incident）
- 执行器护栏：裸 Pod（无控制器）拒绝删除；容器名不匹配报错而非静默改第一个容器；资源量解析失败中断而非置零；审批读-改-执加锁防并发双执行；审批 ID 兼容内存存储 UUID 形态
- 删除 jsFilter 死代码规则链构建器（被声明式匹配器取代）
- 复审修复：聚合只收纳未被抑制的 firing 告警（此前被抑制/已恢复告警进入分组通知，把降噪掉的噪声带回）；AlertService.Stop 接入 main 停机链路（聚合/清理协程不再泄漏）；自动诊断 Agent 工具快照剔除 run_diagnosis（防 Agent→Diagnose→Agent 无界递归）；Agent 并发槽位改 defer 释放（panic 不泄漏）
- 独立审查修复（第二批）：审批执行后回写原审计记录审批态（MarkApproved，三存储实现），重复审批命中 409 冲突而非再次执行；执行器构造器 typed-nil 防御（nil *Clientset 不再绕过判空守卫）；maxStakeholderHops 语义生效（0=仅 direct）；聚合增加 enabled 开关并尊重 ChannelEnabled，PD 按组稳定 dedup_key + 组内最高 severity；groupWait 组龄改用组创建墙钟时间（事件 StartsAt 陈旧不再绕过等待期）；InhibitionRecord 迁移补入 DB 初始化路径（memory 存储 + DB 场景不再写表失败）；抑制规则空变量展开不再 ""=="" 误命中、全空规则配置层跳过；ProcessExternal 抑制审计与 Process 对齐；ForceSync 任一 GVR List 失败时跳过标删（防误标活资源）；stakeholder 去重改原子占位、未投递不占窗口
- 独立审查修复（第三批）：maxStakeholderHops 改 *int，缺省归一 1 跳（enricher 只产 indirect，缺省 0 会静默关闭全部 stakeholder 通知）；审批执行前 ReserveApproval 原子占位（PG 条件更新 WHERE approved_by=''，跨副本防双执行）；ForceSync 集群级跳过（RootRestConfig  nil / dynamic client 构造失败）同样置 listFailed；PD severity 取组内实际最高级（不再下限 error）、dedup_key 超 255 字符截断+哈希；规则显式空标签值按字面比较（仅变量展开为空才拒绝）
- 测试修复：session 篡改测试替换字符保证与原字符不同（消除 ~1/64 概率 flaky）
- CLI 登录链路接通：`mutongctl auth login` 由授权码流程（服务端种子客户端不支持，全新部署必然失败）改为设备授权流程（RFC 8628，与服务端 `mutongctl` 客户端预置配置对齐）：请求设备码 → 显示 8 位码并打开批准页 → 轮询换 PAT（1 天有效期，无 refresh token）；过期提示重新登录；`auth logout --revoke` 按 token 类型走真实撤销路径（PAT 经 `/api/auth/tokens` 列表按前缀定位 + DELETE，旧 refresh token 经 `/oauth2/revoke`——此前打到不存在的 `/oauth/v2/revoke`）；401 提示修正为 `auth login`（此前推荐不存在的 `config set token`）
- 设备批准页展示请求客户端名与 scope（仅 pending 状态，HTML 转义），修复盲批风险

### Security

- LLM 返回的 `auto_fixable` 在引擎侧代码强制为 false（此前仅 prompt 约束），兑现「LLM 不可越权」；自动执行授权只来自规则/知识库侧标记 + 执行器配置门禁
- 巡检 command 规则 RCE 面收敛：经 API 创建/更新 command 类型规则强制 admin 门禁（`requireAdminKey` 提取为包级函数与执行器共用，`X-Admin-Key` 或 admin 角色；以引擎实际执行的 CheckConfig.type 为权威，CheckType 列伪装同样拦截）；`checkCommand` 由 `sh -c` 任意命令改为仅直接 exec `inspection.pluginDir` 白名单目录（默认 `/etc/mutong/plugins`，新增配置项）内的可执行文件，命令串按空白切分为字面参数、不经 shell 解释，符号链接解析后仍须在目录内（防穿越/逃逸），目录缺失 fail-closed；非法 checkConfig JSON 在 API 边界 400 拒绝
- OAuth2 authorize 端点鉴权加固：匿名 POST 不再签发空 subject 授权码（401；GET 保持跳登录并保留原始 URL）；请求 scope 经客户端预注册白名单校验后显式授予（fosite 不自动授予，此前授权码流程 token 恒为空 scope、offline_access 缺失导致永不签发 refresh token）
- refresh token 轮换与撤销真实生效：`oauth2_authorization_codes` 增 `request_id`/`token_kind` 列（AutoMigrate 自动加列，旧行随 token 过期自然淘汰），`RotateRefreshToken`/`RevokeRefreshToken`/`RevokeAccessToken` 按授权请求家族撤销（此前拿请求 UUID 匹配签名恒 0 行，轮换不撤旧 token、`/oauth2/revoke` 为静默空操作）；修复 fosite 撤销探测以 nil session 调 `Get*TokenSession` 导致的静默失败；端到端测试覆盖授权码流程、旧 refresh token 重放拒绝、显式撤销后失效

## [0.1.0] - 2026-11-12

首个标记版本。包含平台核心功能与两轮安全加固。

### Security

- Webhook 签名升级为 HMAC-SHA256(secret, 时间戳 + "\n" + body)：此前只签 body，截获一次合法请求改时间戳即可无限重放；请求体上限 1MB（超限 413）
- PAT/SAT 校验用户/服务账户状态：禁用或删除用户的令牌立即失效；Casbin 对空 `user_uuid` 一律拒绝，堵住 RBAC 绕过
- 会话吊销：校验用户状态/角色/密码指纹（30s 缓存），禁用/改密/改角色后会话失效；只读 scope 的 PAT 拒绝写请求
- 设备流（RFC 8628）加固：授权绑定批准用户与 client_id、单次原子消费、token 端点签发真实持久化 PAT（1 天有效期）；`verification_uri` 取自 `MUTONG_ISSUER_URL` 而非 Origin 头
- PromQL 标签值转义 + K8s 命名字符集校验；任意 expr 查询收紧为 admin
- Web 终端 namespace 白名单（`terminal.allowedNamespaces`，默认拒绝系统 ns）+ 会话审计；不再向客户端回显 API 地址
- 执行器操作审计接线（每个动作落库留痕）；自动执行仅限显式开启 autoMode 且规则侧验证的低风险动作，LLM 自报置信度不再作为唯一依据
- 登录限流在 Redis 已配置但故障时 fail-closed（503），不再静默放行
- OIDC state cookie 设置/清除路径一致，state 比较改常量时间
- 前端：删除仪表盘 MockStats 假数据兜底（故障显示显式错误态）；复盘因果图 tooltip XSS 修复；凭据单轨 HttpOnly cookie，sessionStorage 不再存 token；xterm 本地打包，移除公网 CDN 依赖
- `update_nebula.sh` 不再把密码写入日志，凭据改环境变量必填
- 依赖漏洞修复（govulncheck 清零）：klauspost/compress 1.18.5→1.20.2（GO-2026-6865）、quic-go 0.59.0→0.59.1（GO-2026-5676）、Go 1.27.3→1.27.4（GO-2026-6859，net/http MaxBytesReader 竞态）
- Sanitizer 配置键修复：YAML snake_case 与结构体 camelCase 不匹配导致禁用词/注入模式实际为空；新增零值字段默认回落（ApplyDefaults）
- GitHub Issues 搜索结果与 Tavily AI 摘要补上提示注入过滤（此前仅 Tavily 普通结果过滤）
- 外部搜索审计钩子接线（此前传 nil 丢弃审计事件）；终端会话审计存储接线（此前仅写日志）
- 鉴权改为默认拒绝：`/api/v1/k8s/resources/**`、`/api/v1/users`、`/api/v1/roles` 全部需要登录；旧路径 301 到新路径
- 删除 `mutong_session` 的 UUID 回退分支：cookie 只接受 HMAC 验签通过的会话，伪造 UUID 不再能登录
- 会话 Cookie 显式 `SameSite=Lax` + `HttpOnly`，`Secure` 支持 `X-Forwarded-Proto`/`MUTONG_COOKIE_SECURE`
- Casbin RBAC 真正挂载；启动时同步所有活跃用户角色；新增 `auth.rbac_mode`（`enforce`/`shadow`/`off`）
- 执行器危险操作密钥比较改为常量时间
- 告警 webhook 挂载签名校验 + 时间戳窗口 + 重放拒绝；未配置 secret 时默认拒绝（可用 `MUTONG_WEBHOOK_ALLOW_UNSIGNED=true` 显式放行）
- 外部告警源需要 `X-Alert-Token` 或受信 IP；两者都未配置时拒绝
- Secret 的 `data`/`stringData` 在资源详情与图谱接口返回前脱敏
- `/device` 页面与诊断 Markdown 输出做 HTML 转义/DOMPurify 清洗
- LLM 建议不再标记为可自动修复；MCP 执行工具只生成待审批提案，不再自动执行
- Swagger 默认关闭（`server.enableSwagger`）；`/metrics` 默认需要鉴权（`MUTONG_METRICS_PUBLIC=true` 放行）
- CORS 默认拒绝跨域；`MUTONG_ALLOWED_ORIGINS` 中的 `*` 被忽略
- 默认只信任本机回环代理；跨机反代需通过 `MUTONG_TRUSTED_PROXIES` 显式配置，避免 `X-Forwarded-For` 伪造

### Changed (breaking)

- Webhook 签名算法变更：现有集成方需按「时间戳 + "\n" + body」重新实现签名（头名称不变）
- 设备流 token 端点不再返回伪造的 `refresh_token`，改为签发 1 天有效期的持久化 PAT
- K8s 资源 API 从 `/k8s/resources/**` 迁移到 `/api/v1/k8s/resources/**`（旧路径 301）
- 用户/角色 API 从 `/users`、`/roles` 迁移到 `/api/v1/users`、`/api/v1/roles`（旧路径 301）
- 本地登录要求配置 `MUTONG_SESSION_SECRET` 或 `auth.global_secret`，否则返回 503；升级后需要重新登录
- 告警 webhook 需要配置 `MUTONG_WEBHOOK_SECRET` 并发送签名/时间戳头
- `MUTONG_INIT_ADMIN_PASSWORD` 只在管理员不存在时创建账号，不再每次启动重置密码

### Changed (defaults)

- pyroscope 默认禁用（`--scope-server-addr` 默认空），显式配置才启用且失败降级不 panic；gops 独立开关 `--gops`
- `MUTONG_TRUSTED_PROXIES` 未配置时默认信任本机回环 `127.0.0.1/32,::1/128`
- `MUTONG_SESSION_SECRET` 未配置且 `auth.global_secret` 为空时，自动生成 32 字节密钥并持久化到 `data/session_secret`（0600）；可用 `MUTONG_SESSION_SECRET_FILE` 指定路径。多副本部署必须通过环境变量共享同一密钥
- `MUTONG_ADMIN_KEY` 未配置时，执行器危险操作回退为要求 `admin` 角色（不再返回 503）

### Changed

- Go 工具链升级 1.27.4（CI/Dockerfile/go.mod 同步）；gin 升级 1.12
- `just build-ui` 输出改为 `view/dist`（与前端目录解析统一）；两个 Dockerfile 前端产物 COPY 到 `view/dist`，修复镜像内前端 404
- `just build` 不再内嵌 tidy/gofmt 改写工作区；`just run` 按宿主平台选择产物（macOS 不再执行 Linux 二进制）
- 前端主题迁移收尾：复盘两页硬编码色值清零，拓扑图重复代码抽共享模块
- `chat/ask` 从无状态改为自动创建/续接用户会话（登录后首次消息即创建，侧栏同步显示）
- 移除前端快捷诊断按钮和引导面板，改为会话侧栏（新建/切换/删除）
- `chat_sessions` 表新增 `user_id:uint`（联合索引 `idx_user_status`）+ `title:varchar(255)` 字段
- 会话 PG 保留期从 30 分钟改为 30 天
- cmdb_data_silo 巡检规则排除 CRD/FlowSchema/PriorityLevelConfiguration/Lease 资源类型
- 巡检报告前端改为表格展示（级别/规则/资源/建议 4 列）

### Fixed

- `initializeGin` 变量遮蔽导致 `diagEngine`/`chatManager` 恒为 nil：停机链路失效、goroutine 泄漏
- 默认配置启动崩溃：`MUTONG_ALLOWED_ORIGINS` 未设置时 `cors.New` 对空 AllowOrigins panic；改为不挂 CORS 中间件（跨域默认拒绝语义不变）
- `diagnosis.Engine.Stop()` close(nil channel) panic：`NewEngine` 未初始化 `stopCh`（停机链路修复后暴露）
- 内存审计存储 `matchesAuditLog` 忽略 fingerprint 过滤（与 PG 存储行为对齐）
- 前端目录解析修复：旧代码只验目录存在，把包着 dist/ 的外壳目录当 web root 致整站 `/view/*` 404；改为以二进制同级 `view/dist` 定位（不依赖 artifacts）、候选必须含 `index.html`、支持 `MUTONG_VIEW_DIR` 覆盖，启动日志打印 CWD 与搜索路径
- 旧路径 308 重定向丢失 query string：`/k8s/...?resourceId=x` 跳转到 `/api/v1/...` 时参数被丢弃，致 `graph/search` 必填参数缺失返回 400；重定向保留 RawQuery（`/k8s/`、`/users`、`/roles`）
- 告警统计口径不一致：收到总数按 webhook payload 计数、抑制总数按单个告警计数，批量 payload 致抑制率虚高（如 14802%）；`RecordReceived` 改按告警数计，与抑制同口径
- Prometheus 未配置时 nil 适配器绕过判空导致 panic
- `autoDiag` 与终端清理协程纳入应用 ctx 与优雅停机（新增 `StopCleanup`）
- 根 docker-compose 缺 Nebula metad/storaged 导致一键启动失败；deploy compose 单 storaged 与 `replica_factor=2` 冲突且缺 `ADD HOSTS`
- `init_postgres.sh` 硬编码 `-U postgres` 与 compose 用户不一致
- `/healthz` 未注册导致容器 HEALTHCHECK 必失败
- 删除 `config` 包 init() 的 banner + `time.Sleep(1s)` 启动副作用
- 重写 `smoke_test.sh` 对齐现行路由/鉴权/签名；删除误导性陈旧测试（明文 UUID cookie 断言 200）
- 前端 terminal/diagnosis 资源清理补全（dispose/ws.close/AbortController）
- `config.diagnosis.yaml` 与 `config.inspection.yaml` 的 inspection 重复键（移除前者，后者为唯一来源）
- 终端 WebSocket 会话关闭时回收 K8s exec 流与 goroutine；所有写操作串行化
- 告警聚合器 `Stop()` 与刷新协程的 ticker 竞态（可导致 nil panic）；done channel 锁外读改局部变量 + `sync.Once`
- 告警投递与执行审计失败不再被静默丢弃
- 业务拓扑接口错误时返回真实 500，而不是 `200 + {"error": ...}`
- 配置加载失败返回 error，不再从库代码 `os.Exit(1)`/`panic`
- `/api/v1/k8s/resources/:name` 读取 8 列导致的索引越界
- 前端 G6 拆分为独立 chunk，首屏包体不再包含 1.4MB 图库
- ClusterRoleBinding→ClusterRole 关联查询 bug（obj.Name → obj.RoleRef.Name），大量 ClusterRole 不再误报为孤岛
- 巡检报告 YAML 规则 Resource 字段补充 namespace 信息
- 外部搜索配置：`enabled` 改为 `true`，YAML key 统一为 camelCase，支持 MUTONG_TAVILY_KEY / MUTONG_GITHUB_TOKEN 环境变量覆盖
- 诊断 System Prompt 增加外部搜索工具引导
- 配置统一为 `configs/` 目录模式，配置文件提供 `.example` 模板
- 硬编码导出：新增 ServerConfig，扩展 KafkaConfig/ExecutorConf，17 处硬编码替换为可配置项
- configs/ 与 config 结构体完整对齐（18 键零缺失）
- MCP 工具调用全链路 Info 日志（InvokableRun + ExecuteTool）
- GitHub Issues 搜索返回 422：Fine-grained PAT 缺少 `is:issue` 限定符，已自动追加
- GitHub 搜索客户端：添加 User-Agent + 错误响应 body 读取；搜索客户端增加结构化日志
- 测试 mock 并发 write（mockNotifier / mockStorage 加 sync.Mutex）
- saveOAuthToken Token 刷新不持久化（map 副本未写回）
- OAuth Token 刷新 HTTP 请求无超时（http.PostForm → 显式构造 + 30s 超时）
- 无 kubeconfig 时优雅降级不再 crash；kubeconfig 敏感信息脱敏
- config.infra.yaml deleteResource→delete_pod key 不匹配 bug
- NavBar sticky 全局粘性定位
- Pod 终止态过滤（list_resources_from_cache + list_k8s_resources）
- api.js 补充 clusters 对象（修复集群管理页面报错）；诊断 api.js 清理遗留端点
- config.inspection.yaml 字段修正（schedule→cronSpec）
- 优雅停机验证：修复 6 个 goroutine 泄漏 + 重构 initializeGin()
- 巡检持久化修复：DB 接入/列名匹配/ID 防碰撞/GetLatestReport DB fallback

### Added

- `GET /healthz` 无鉴权健康检查
- CI govulncheck job；`release.yml` 发布流水线（tag v* → 多架构二进制**捆绑 view/dist 与 configs** + ghcr 镜像 + checksums）；dependabot 覆盖前端
- `docs/PROJECT_ARCHITECTURE.md` 架构文档；README 中英同步并补安全配置章节；SECURITY.md 扩写
- 终端 namespace 白名单配置 `terminal.allowedNamespaces`
- 设备流端到端测试、鉴权回归测试与 controllers/cmd 覆盖率补充
- AI 诊断聊天会话持久化：`chat_sessions` 表新增 `user_id`/`title` 字段，`chat/ask` 自动创建/续接会话
- 会话历史 API：`GET /chat/sessions`（当前用户列表）、`GET /chat/sessions/:id`（详情）、`DELETE /chat/sessions/:id`（软删除）
- 侧栏会话列表（前端）：新建对话 / 切换会话 / 删除，刷新页面不丢失
- LLM 智能标题摘要（Eino chatModel，15 字内中文，异步非阻塞生成）
- PG 会话定时清理（每小时，720h 保留期），Redis 密码认证支持
- Server `sseWriteTimeoutSec` 配置（SSE 流式写超时，默认 300s）
- 外部知识库搜索（Tavily + GitHub Issues）：MCP 工具 search_knowledge_base / search_github_issues，支持 AI 诊断中 LLM 自动调用及 mutongctl 手动触发
- mutongctl search 命令（github / tavily 子命令）
- HTTP 连接池统一工厂 `services/httpclient`（共享 Transport，MaxIdleConns: 100）
- WebSocket 终端保活机制（Ping/Pong + ReadDeadline + WriteDeadline + 会话过期清理）
- 前端 ESLint + Prettier 代码规范配置
- 多集群 kubeconfig 声明式配置
- CI/CD 自动化（GitHub Actions，含 lint/test/build）
- golangci-lint 静态分析配置
- 英文 README
- 自愈执行器操作类型扩展至 13 种（updateConfigMap / updateSecret / updateResourceLimits / updateDeploymentImage / updateAnnotations / updateLabels 等）
- 巡检规则 CRUD API（GORM 模型 + RuleStore + DBBackedRule + 5 个端点）
- ES 日志索引映射：serviceToIndex 路由 + SearchLogsByBusiness + init_es_template 脚本
- 巡检历史前端页面（列表/详情/对比/趋势分析）
- 指标覆盖率扩展：StatefulSet/DaemonSet/Service 全链路指标支持
- Swagger API 文档生成（swaggo 集成，`just swagger`）
- LLM Token 追踪：TokenTrackingChatModel 包装器，记录每次 LLM 调用 token + 日志（仅 eino 路径；Prometheus 出口未实现，见监控 P2 规划）
- 配置启动校验（必填字段 validate）
- 拓扑页侧边栏资源类型筛选控件
- 健康检查增加 NebulaGraph 连通性（SHOW SPACES）
- API 请求日志中间件（gin.Logger）
- config.retrospective.yaml 复盘自动触发配置
- CLI mutongctl 工具（20 个命令模块，4 种输出格式）
- NavBar 补全 4 个缺失页面链接（监控/终端/追踪/集群）
- 诊断模块单元测试（Phase 1，test_helpers.go 共享 Mock 基础设施）
- 资源 Profiles 拆分为 configs/profiles/*.yml 独立文件（pod/node/deployment/service/statefulset/daemonset/pvc/ingress），按资源类型独立配置 PromQL 指标
- 巡检规则 YAML 文件加载：configs/rules/inspection/*.yml，5 类内置规则独立文件，加载优先级 YAML > Go 内置 > DB

### Removed

- `config.yaml` 单体配置文件
- RuleGo 遗留文件 + MySQL 脚本
- 前端遗留死文件：view/jslibs、view/shared、根目录遗留测试 HTML、playwright 死依赖
- 4 个假 smoke 测试（diagnosis/inspection/retrospective/topology，不 import 真实页面、提供虚假覆盖）
- deploy/values.yaml 上游默认值全量拷贝（保留实际使用的 helm-otelcol-values.yaml）
- `.idea/` 取消 git 追踪；`config/hello.go` 启动副作用
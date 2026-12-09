# Mutong 诊断工具链补齐规划（按问题清单组织）

日期：2026-12-09　状态：已实施（决策点全部按推荐；本地 go build + 受影响包测试全绿，未部署）
读法：每项 = 问题 → 怎么修 → 风险 → 影响面 → 验收。编号 F=缺陷修复、N=新功能、X=清理。
证据基线：本地仓库代码 + 生产 PG 只读实测（tf001，sess_e97866be 案例）。

实施与规划的两处偏差（均为等价或更优实现）：
- N1 live 端点用查询参数形态 `/live/list?kind=&namespace=&cluster=&limit=` 与 `/live/get?kind=&name=&reveal=`（而非路径参数 `/live/:kind/:ns/:name`），避免与既有 `/:name` 通配路由冲突，可选段更自然；CLI 对应 `list <kind>` / `get <kind> <name>` 十类子命令。
- N6 "history+1" 落为新表 `postmortem_revisions` + `GET /retrospective/revisions/:fingerprint` + `mutongctl retro revisions`（既有 `/history/:fingerprint` 返回 PostmortemModel 的契约不动）。

## 总览

| 编号 | 一句话 | 风险 | 波次 |
|---|---|---|---|
| F1 | 指标查询对不支持的 Kind 静默返回 Pod 数据（假证据） | 低 | 1 |
| F2 | PVC 指标键不匹配，查询必失败 | 低 | 1 |
| F3 | scale 动作无 kind 守卫，可能误改同名 Deployment | 低（修复本身）；不修则高 | 1 |
| F4 | 对话归档每轮重复插全量历史（实测 94.8% 重复行） | 低 | 1 |
| F5 | 归档消息时间戳全部失真 | 低 | 1 |
| F6 | 自动诊断请求字段残缺（Kind 当资源名传） | 低 | 1 |
| F7 | 深度排查只在置信度<0.8 触发，80% 贫瘠快照漏网 | 中 | 2 |
| N1 | 平台读不到 cm/pvc 等配置内容 → 通用实时读取链 | 中 | 1-3 |
| N2 | Secret 明文受控读取（reveal） | **高**（安全面） | 2 |
| N3 | StatefulSet 扩缩容工具 | 中（集群写） | 3 |
| N4 | StatefulSet/DaemonSet 回滚 | 中（集群写） | 3 |
| N5 | sts 滚动进度指标 + 三处 kind 硬编码表统一 | 低 | 3 |
| N6 | 对话内更新复盘报告（update 工具 + 身份链 + 防重） | 中 | 2 |
| N7 | 复盘生成引用对话确证与执行审计 | 中 | 3 |
| N8 | 自动诊断扩 Kind + 深度工具对齐 + resolved 收尾 | 中 | 4 |
| X1 | 删除 profile 死配置（evidence/topology 段） | 低 | 4 |
| X2 | 文档/CHANGELOG 同步 | 低 | 各波次携带 |

---

## F1 指标假回落

- **问题**：`get_resource_metrics` 的 default 分支静默按 Pod 查询（`services/mcp/server.go:996-1003`）。对 Job/PVC/Ingress 传资源名，返回的是**同名 Pod 的指标或空**，LLM 拿假证据做诊断。
- **怎么修**：default 改为显式报错"该 Kind 无指标映射"；有映射的 Kind 走通用 `QueryMetric(kind,…)`，不再逐 kind 硬编码。
- **风险**：低。原来"碰巧返回数据"的调用方会开始收到明确错误——这是预期行为修正。
- **影响面**：MCP 工具 1 处；诊断对话/自动诊断的指标证据质量。无 API/CLI 契约变化。
- **验收**：`get_resource_metrics("Job",…)` 报"无指标映射"；单测断言 Pod 查询未被调用。

## F2 PVC 指标键不匹配

- **问题**：profile 的 kind 键写 `"PVC"`（`configs/profiles/pvc.yml`），全链路传参是 `PersistentVolumeClaim` → mapping 查不到，`metrics resource pvc` 必报 no metric mapping。
- **怎么修**：profile kind 改 `PersistentVolumeClaim`；`convertMetricMapping` labelKeys 同步（`cmd/main.go:1202`）；CLI `NormalizeKind` 加 pvc 别名（`query.go:74`）。
- **风险**：低。纯键名对齐。
- **影响面**：1 个 profile 文件 + 2 处代码；PVC 指标从不可用变可用。
- **验收**：`mutongctl metrics resource pvc --name x -n ns` 走通。

## F3 scale 绕过 kind 守卫

- **问题**：executor 的 kind 白名单校验只拦 image/restart/undo 三类动作（`executor.go:312`），**scale 不在内**；`scaleDeployment` 硬编码 `Deployments().GetScale/UpdateScale`（:664-683）。`POST /executor/execute`（admin key）可提交 kind=StatefulSet 的 scale 计划 → 拿 sts 名去改**同名 Deployment**，存在则误改。
- **怎么修**：kind 校验分支纳入 `ActionScaleDeployment`；本期 scale 仅放行 Deployment，其余 kind 明确拒绝（sts 扩缩容由 N3 正规实现）。
- **风险**：修复本身低（加守卫）。**不修的风险高**：误缩容他人负载。
- **影响面**：executor 1 处；CLI `exec execute --kind` 的非法组合从"可能误执行"变"明确拒绝"。
- **验收**：kind=StatefulSet 的 scale 计划被拒，fake clientset 无任何 UpdateScale 调用。

## F4 归档重复写入

- **问题**：前端每次 ask 回传**全量历史**（`diagnosis.js:35` buildHistory 只带 role/content）；controller 每轮把全量消息纯 Create 插入 PG，无去重无唯一约束（`diagnosis_controller.go:1256-1266`、`pg_storage.go:97`）。**实测：sess_e97866be 515 行，去重后仅 27 条，488 行（94.8%）重复**。长会话归档按轮数平方级膨胀。
- **怎么修**：改增量归档（只写本轮新增，对比已归档水位）；或 (session_id, msg_id) 唯一约束 + upsert（需前端回传稳定 msg_id）。与 F5 同一改动面，合并实施。
- **风险**：低。增量逻辑需防"漏归档"（水位判断错误丢消息）——单测覆盖连续多轮场景。存量重复行默认保留（读取侧 dedup 兜底），清理需另行报批。
- **影响面**：controller 归档路径 + ChatMessageModel + 前端消息 id；chat_messages 表增长恢复正常；N7 的对话抽取必须先 dedup。
- **验收**：连续两轮 ask 后行数增量=本轮新增消息数；重复行 fixture 下抽取结论唯一。

## F5 归档时间戳失真

- **问题**：`ChatMessageModel.CreatedAt` 带 `autoCreateTime`（`session_model.go:31`），归档消息 Timestamp 全零值 → GORM 批量填同一当前时间。实测 515 行大量 created_at 完全相同，消息真实时序丢失。
- **怎么修**：归档时显式赋真实时间（优先 Redis 原消息时间，无则按消息序推算）；去掉对 autoCreateTime 的依赖。
- **风险**：低。存量失真数据不可恢复，只修增量；历史排序按 id 兜底。
- **影响面**：与 F4 同改动面；N7"引用最后一条结论"依赖时序可靠。
- **验收**：新归档消息 created_at 与原始时间一致（单测+实测）。

## F6 自动诊断请求字段残缺

- **问题**：`auto_diagnosis.go:210-215` 把 `alert.ResourceType`（Kind）塞进 `req.Resource`（资源名字段），ResourceKind/ResourceName/AlertName/Severity 全空；靠 fingerprint→alertStorage 兜底才没全瞎。
- **怎么修**：字段归位——ResourceKind=alert.ResourceType、ResourceName=alert.ResourceName、AlertName/Severity 补齐。
- **风险**：低。字段语义对齐，engine 侧已支持这些字段（`engine.go:282-299`）。
- **影响面**：自动诊断 1 处；诊断上下文完整性提升，无接口变化。
- **验收**：单测断言请求字段与告警字段一一对应。

## F7 深度排查触发条件失真

- **问题**：深度工具排查仅在 `maxRootCauseConfidence < 0.8` 触发（`auto_diagnosis.go:229`）。nats 案例快照置信度恰 80%、证据只有"Pod 处于 CrashLoopBackOff"一句 → 不触发深度排查，贫瘠快照直接入库供复盘引用。
- **怎么修**：触发改为"**证据不足**（无日志/事件/配置证据，只有状态描述）**OR** 置信度<0.8"。
- **风险**：中。深度排查调用 LLM+工具，触发面扩大会增加 LLM 开销与诊断时延——需限频（同 fingerprint 同周期只深度一次，现有去重逻辑复用）。
- **影响面**：自动诊断管线；LLM 调用量上升（幅度取决于告警证据质量分布，未实测）。
- **验收**：构造证据贫瘠但置信度 0.8 的快照 → 深度排查仍触发（单测）。

## N1 通用实时读取链（cm/pvc/ingress 等内容）

- **问题**：平台读不到配置内容——HTTP API 只有图快照查询（无实时端点，README 里的 `{kind}/{ns}/{name}` 是虚构文档）；`inspect_resource` 只认 5 种 Kind；mutongctl get 只有 pod/node。nats 排障要看 cm 里的 routes 文本，平台内无路可走。
- **怎么修**：
  1. GVR 解析抽共享包 `pkg/k8sgvr`（MCP 与 controller 共用）；
  2. 新增 `GET /api/v1/k8s/resources/live/:kind[/:ns[/:name]]`：informer 缓存优先、dynamic client 兜底（复用现有全量 informer，零新增常驻开销）；
  3. mutongctl 通用 `list <kind>` / `get <kind> <name>`（旧子命令保留为别名）；
  4. `inspect_resource` 加 default 分支支持任意 Kind（Secret 强制脱敏，见 N2）。
- **风险**：中。新端点扩大读面——cm 内容对登录用户可读（与现有图 define 行为一致，非新增泄漏）；路由注册须在通配 `/:name` 之前（gin 优先级，有单测锁定）。
- **影响面**：新 API 2 条路由 + CLI 2 个子命令 + MCP 1 个工具分支；覆盖 cm/pvc/ingress/job/cronjob/sa/ns/pv/sc 及任意 CRD。Web 暂不改（后续可接）。
- **验收**：`mutongctl get configmap <nats-cm> -n runai-backend -o yaml` 实时看到 routes 文本；`list pvc` 确认 nats-1/2 PVC；inspect cm 含内容。

## N2 Secret 明文受控读取（reveal）

- **问题**：Secret 内容平台内永远读不到（返回前删 data/stringData，`getResource.go:813`，有单测锁定）。排障需要看 secret 里的配置时无路可走。**注意**：脱敏只在返回层——明文其实已落盘 BigCache/Nebula/Kafka（collector 全量 MarshalJSON），这是既有事实，本项不扩大也不修复该面。
- **怎么修**：live 端点加 `?reveal=true`，门控三重：`RequireRole("admin")` + 配置开关 `k8s.allowSecretReveal`（**默认 false**，off 时 403）+ 每次访问落审计（who/when/kind/ns/name/IP，不落明文）；独立限流桶（10 次/分/用户）。CLI 对应 `get secret <name> --reveal`。MCP 工具/图接口/LLM 上下文**永不**给明文。
- **风险**：**高（安全面）**。缓解：默认关、admin 专属、审计、限流；SECURITY/README 的脱敏声明改为"默认脱敏+显式受控例外"。无 PG 时审计降级为日志（响应头标记），是否直接 403 待决策。
- **影响面**：live 端点 1 个参数 + 新审计表 `secret_access_audit` + 配置项 1 个 + CLI 1 个 flag；仅 admin 且显式开启后可用。
- **验收**：admin+开关 on 见明文且审计可查；viewer 403；开关 off 时 admin 也 403；图接口 Secret 脱敏单测原样通过。

## N3 StatefulSet 扩缩容

- **问题**：sts 无扩缩容工具（Deployment 有 scale_deployment）；nats 案例人工扩回 3 副本只能走 kubectl。
- **怎么修**：新工具 `scale_workload`（kind=Deployment/StatefulSet；DaemonSet 拒绝并说明无 replicas）；executor 按 planKind 分发 `StatefulSets().GetScale/UpdateScale`；旧 scale_deployment 保留为别名。走既有安全组门禁（autoMode+审批）。
- **风险**：中（集群写操作）。缓解：复用现有门禁与 resourceVersion 一致性复核；提示词注明 sts 缩容不删 PVC。
- **影响面**：MCP 新工具 1 个 + executor scale 分发；CLI exec execute 已有 --kind 参数可直接用。
- **验收**：`scale_workload kind=StatefulSet replicas=3` 提案→审批→作用于 StatefulSets（fake clientset）。

## N4 StatefulSet/DaemonSet 回滚

- **问题**：`rollout_undo` 显式拒绝非 Deployment（"二期实现"，`executor.go:318`），但 `list_workload_revisions` 已能查 sts/ds 的 ControllerRevision——查得到回不去。
- **怎么修**：放开限制，按 planKind 用 ControllerRevision 恢复 spec.template；**volumeClaimTemplates 不可变守卫**：revision 间存储模板有差异时拒绝并提示。仍走提案审批（RiskHigh）。
- **风险**：中（集群写+存储语义）。缓解：只回滚 template、存储模板守卫、审批链路不变。
- **影响面**：executor 回滚分支 + 守卫；sts/ds 获得与 Deployment 对等的回滚能力。
- **验收**：revision 恢复 spec.template；volumeClaimTemplates 差异时拒绝（两例单测）。

## N5 sts 进度指标 + kind 表统一

- **问题**：sts profile 只有 3 项副本数，缺 Deployment 有的 rollout 进度类指标；monitoring REST/CLI NormalizeKind/Web 监控下拉三处硬编码 6 种 kind，新增 profile 也不生效。
- **怎么修**：sts 补 updated 副本数 + current_revision==update_revision 布尔，ds 补 updated_number_scheduled（getDefaultMapping 同步）；三处 kind 表改走 `QueryMetric(kind)` 通用调用 + catalog 动态取表。
- **风险**：低。指标新增无破坏；kind 表统一后 Node 特例保留。
- **影响面**：2 个 profile + 默认映射 + monitoring controller + CLI + Web 下拉；新 Kind 指标全链路自动生效。
- **验收**：sts 新指标出现在 /monitoring/catalog 与 get_metric_catalog。

## N6 对话内更新复盘报告

- **问题**：对话只有 `generate_retrospective`（每次新建），没有 update 工具——而 **HTTP API 的 PUT 更新接口早已存在**（`retrospective_controller.go:34`）。nats 案例 AI 自述"不能更新报告"，反复 generate 产出两版错误报告。另有前置缺口：MCP 工具 ctx 无用户身份（C13），UpdatedBy 记不了人。
- **怎么修**：
  1. askChatWithEino 把 userID 注入 ctx，工具 handler 取出作 UpdatedBy 并按身份校验角色；
  2. 新工具 `update_retrospective`（fingerprint + 至少一个修正字段 + reason），走现有 UpdatePostmortem；
  3. generate 防重：同 fingerprint 已有报告默认返回旧 report_id，显式 regenerate=true 才新建；
  4. 提示词三处副本同步"报告有误→update，勿反复 generate"。
- **风险**：中。写报告文本（非集群变更）；门禁推荐 operator+ 直接写+审计（决策点 8）。身份链是新代码，需单测锁定。
- **影响面**：MCP 新工具 1 个 + ctx 注入 + generate 语义变化（防重）；对话用户可修正报告，history 留痕。
- **验收**：对话"把根因改成 X"→ Final=X、history+1、AIGenerated 保留；UpdatedBy=登录用户；viewer 被拒；二次 generate 返回旧 id。

## N7 复盘生成引用对话确证

- **问题**：复盘输入只有告警+时间线+因果链+首次诊断快照——对话中人工/AI 确证的根因（routes 3 节点 vs 1 副本无 quorum）、人工扩容处置全不在输入里，重生成永远复述贫瘠快照（nats 案例"自行恢复"错误叙述）。两个已核实细节：①会话 alert_fingerprint 可能为空（资源入口创建），只按 fingerprint 关联会漏；②审计 enrich 已存在（`enrichFromExecutionRecords`），缺的是带外人工处置与 LLM 叙述约束。
- **怎么修**：
  1. 会话定位双路：fingerprint 匹配 + 资源 kind/name/ns+故障时间窗匹配；
  2. 抽取对话确证（先按 F4 dedup）作 LLM 综合输入，优先级：对话确证>深度诊断>首次快照；无 LLM 时规则摘录兜底；
  3. `enrichWithLLM` prompt 注入 ExecutionActions 与对话确证，约束"不得与执行记录矛盾"；带外人工处置从对话 user 确证段提取进 Resolution（标注来源）；
  4. 报告加 evidence_sources（诊断 ID/session_id/审计 ID）。
- **风险**：中。LLM 叙述约束非硬保证——验收用 nats 真实案例回放兜底，必要时加"与 ExecutionActions 矛盾则保留审计文本"的规则后处理。依赖 F4/F5 先落地。
- **影响面**：retrospective 生成链；报告内容质量提升，结构加字段（向后兼容）。
- **验收**：用 sess_e97866be 场景重生成：RootCause 含 quorum 结论、evidence_sources 含该 session（资源匹配路径命中）、Resolution 反映人工扩容、不再出现"自行恢复"。

## N8 自动诊断增强（扩 Kind + 工具对齐 + 收尾）

- **问题**：①门槛只认 Pod/Node/Deployment——StatefulSet 告警不自动诊断（`auto_diagnosis.go:150`）；②深度排查工具集与根因需求不匹配（nats 根因需要 cm 文本+sts spec+处置记录）；③resolved 只作废计划，无收尾动作；④LLM provider 不支持工具调用时仅 Warn 日志静默降级。
- **怎么修**：门槛加 StatefulSet/DaemonSet/Service；深度 agent 工具集对齐（依赖 N1 的 inspect 任意 Kind）；resolved 且周期内有诊断/处置记录时自动生成复盘草稿（走 N7 输入链，不自动发布）；降级状态在系统健康接口显式暴露。
- **风险**：中。扩 Kind 增加自动诊断量；收尾钩子产草稿不发布，风险可控。
- **影响面**：自动诊断管线 + 通知渠道（草稿链接）；依赖 N1/N7。
- **验收**：StatefulSet firing 告警触发自动诊断；resolved 有处置记录→生成草稿（mock 时钟单测）。

## X1 删除 profile 死配置

- **问题**：所有 profile 的 evidence/topology 段全仓库无消费方（convertMetricMapping 只取 Metrics）——死配置误导维护者。
- **怎么修**：删两段与结构体字段（接线诊断属新功能，另立项）。
- **风险**：低。确认无消费方后删除；若有外部配置引用这两段，加载器忽略未知字段不报错。
- **影响面**：8 个 profile 文件 + config 结构体。
- **验收**：加载单测绿；grep 无残留引用。

## X2 文档同步

- **问题**：README.en 存在虚构端点；SECURITY 脱敏声明需随 N2 更新；新 API/CLI/配置项无文档。
- **怎么修**：PROJECT_ARCHITECTURE API 表、mutongctl-usage、SECURITY/README、config 示例、CHANGELOG 随各波次提交携带（仓库规则强制）。
- **风险**：低。
- **影响面**：仅文档。
- **验收**：无虚构端点残留；allowSecretReveal 三处一致。

---

## 实施波次

| 波次 | 内容 | 依赖 |
|---|---|---|
| 1 | F1 F2 F3 F4+F5 F6 + N1 步骤 1-2（GVR 包+live service） | 无，可并行 |
| 2 | N2 reveal 门控 + N6 update 工具/身份链 + F7 触发条件 | N1 步骤 1-2 |
| 3 | N1 步骤 3-4（CLI+inspect）+ N3 N4 N5 + N7 复盘引用 | F4/F5（N7）、N6 |
| 4 | N8 扩 Kind/收尾 + X1 X2 + 端到端验收 | N1/N7 |

- 集群写类（N2/N3/N4）与报告写类（N6）实施前逐项确认。
- 每步 TDD、一提交；`go build ./...` + 受影响包测试全绿。

## 待确认决策点

| # | 决策 | 推荐 | 备选 |
|---|---|---|---|
| 1 | N2 secret 明文门控 | admin+默认关开关+审计 | operator 也放开／只给 keys |
| 2 | N1 cm 内容权限 | 登录即可读（与现行为一致） | 收紧 operator+ |
| 3 | N2 无 PG 时 reveal | 降级日志审计放行 | 直接 403 |
| 4 | N1 范围 | P0 十种 Kind+通用 CRD | 缩小 |
| 5 | F1-F6 缺陷修复 | 随波次 1 一并实施 | 单独先行 |
| 6 | N4 sts/ds 回滚 | 本期做（template+存储守卫） | 维持"二期" |
| 7 | X1 死配置 | 删除 | 接线诊断 |
| 8 | N6 update 门禁 | operator+ 直接写+审计（依赖身份链） | 提案审批／仅 admin |
| 9 | N3 scale_workload | 本期做（既有门禁） | 后置 |
| 10 | N7 对话抽取 | LLM 综合+规则兜底 | 纯规则 |
| 11 | F7 深度触发 | 证据不足 OR 置信度<0.8 | 仅证据不足／只修字段 |
| 12 | N8 resolved 草稿 | 本期波次 4 | 后置 |
| 13 | F4 存量重复行 | 只修增量+读取 dedup | 报批后清理存量 |

## 附：取证记录（备查）

- nats 案例会话 sess_e97866be：515 行归档/去重 27 条（PG 实测 2026-12-09）；最后一条 assistant 消息自述"不能更新报告/重生成依旧错/要改自动诊断"，逐条对代码核实属实。
- 复核修正史：一轮曾误判"复盘不读审计"（实际 enrichFromExecutionRecords 已存在，缺口是带外处置+LLM 矛盾叙述）；"按 fingerprint 拉对话"会漏资源入口会话（alert_fingerprint 为空）——均已并入 N7 设计。
- 既有风险（不在本规划修复）：Secret 明文已落盘 BigCache/Nebula/Kafka，能读存储者可绕过 API 脱敏；建议另立存储层脱敏专项。
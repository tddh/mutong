# 规则快路径修复 + bridge 治理 + 告警修复状态关联 实施规划

> 状态：**规划 v2 待确认（2026-12-02），未实施**
> 关联：`docs/graph-first-remediation-plan.md`、`services/diagnosis/engine.go`、`services/diagnosis/knowledge_base.go`、`services/executor/bridge.go`、`view/src/alerts/alerts.js`
> v2 变更：按用户澄清，**简单场景规则直判、不调模型是一等设计**。Task 1 从"清理垃圾记录"改为"修复规则快路径断点 + bridge 只收编显式动作"。

## 1. 结论

四个任务，合计约 2 天：

1. **规则快路径修复 + bridge 治理**（~0.5 天）：修 D1（ImagePull 无规则分支）/D2（中文建议与枚举混同致 bridge 猜测）/D3（collector 知识库预匹配传 nil）/D4（OOM/CPU 条目 restart_pod 逻辑错误，用户指出）四断点；补上次遗漏的 deep_diagnosis 提示词新工具同步（1d）；执行验证回查竞态 B 方案（1e）。
2. **告警修复状态关联**（~0.5 天，已确认）：前端告警详情按 fingerprint 聚合审计，派生修复状态徽章。
3. **告警抑制逻辑修复**（~0.5 天，用户确认补入）：修 S1（两入口抑制语义分裂）/S2（owner 单跳致 Deployment 压不住 Pod，**优先级最高**——图拓扑核心优势）/S3（因果抑制无严重度守卫）三项；**S4（源恢复唤醒）提为二期优先**（AM #5805 同构 bug 业界未修好，mutong 有图+索引更有条件做）；S5 另案。
4. **构建部署验收**（~0.5 天）。

## 2. 规则快路径排查结果（2026-12-02 逐场景读码）

### 2.1 现有机制（设计是对的）

```
analyzeRootCause（规则，按 alertname 匹配）→ ruleConfidence
→ computeDiagnosisConfidence（+关联告警 0.15/0.25 +业务关键度 0.15）
→ composite ≥ 0.8（confidenceThreshold）→ 跳过 LLM，走 buildResult（规则+知识库建议）
→ composite < 0.8 → Agent/LLM
自动诊断管道另有第二道：maxRootCauseConfidence < 0.8 → deepDiagnoser（auto_diagnosis.go:188）
```

### 2.2 逐场景现状

| 场景                   | 规则分                     | 跳过 LLM？ | 知识库建议命中？                                                                                                      | 问题                                                                        |
| -------------------- | ----------------------- | ------- | ------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------- |
| Node NotReady        | 0.95                    | ✅       | ✅（证据"节点处于 NotReady 状态"含关键词）                                                                                   | 无——**快路径样板，行为正确**                                                         |
| Pod OOMKilled        | 0.9                     | ✅       | ✅ → restart_pod + AutoFixable=true                                                                                    | **D4：动作无意义**——kubelet 按 restartPolicy 已自动重启容器，再 restart_pod 是重复动作；根治是调 limits/查泄漏（见 2.3） |
| Pod CPUThrottling    | 0.85                    | ✅       | ✅ → restart_pod + AutoFixable=true                                                                                    | **D4：动作错误**——限流是 CFS 配额行为，容器根本不会退出，重启不改变任何事；正解是调 CPU limits 或优化应用 |
| Pod CrashLoop        | 0.8                     | ✅（恰好达标） | ❌ 证据是"Pod 处于 CrashLoopBackOff 状态"，但 KB 匹配用的是 **cause.Evidence**，其中"告警: KubePodCrashLooping"含 CrashLoop → 实际命中 | 建议 action="排查崩溃 Pod"（中文）→ bridge default 回落 restart_pod → **垃圾计划**（本规划要修） |
| Pod Pending          | 0.7（Node 根因）            | ❌ 走 LLM | —                                                                                                             | 合理：Pending 原因多样，值得模型查                                                     |
| Node DiskPressure    | 0.6                     | ❌ 走 LLM | —                                                                                                             | 可接受                                                                       |
| Deployment 异常        | 0.7                     | ❌ 走 LLM | —                                                                                                             | 可接受                                                                       |
| Service 端点           | 0.6                     | ❌ 走 LLM | —                                                                                                             | 可接受                                                                       |
| **Pod ImagePull**    | **无规则分支** → default 0.5 | ❌ 走 LLM | ❌ KB 无 ImagePull 条目                                                                                           | 12-02 e2e 走 LLM 成功，但**简单场景本可规则直判**（见 2.3）                                 |
| kube-system 基础设施 Pod | 0.7                     | ❌ 走 LLM | —                                                                                                             | 可接受                                                                       |

### 2.3 发现的四个断点

| #      | 断点                                                                                                 | 证据                                            | 后果                                                                                                        |
| ------ | -------------------------------------------------------------------------------------------------- | --------------------------------------------- | --------------------------------------------------------------------------------------------------------- |
| **D1** | **ImagePull 无规则分支**：`analyzePodRootCause` 的 switch 无 ImagePull/ErrImagePull case；知识库也无对应条目         | `engine.go:586-643`、`knowledge_base.go` 全 8 条 | 镜像拉取失败这种**模式极固定**的场景每次走 LLM（~20s+token）；12-02 e2e 实测 Agent 跑了 3 轮工具调用                                     |
| **D2** | **中文建议无可执行性标记**：KB 6 条中文 action（"排查崩溃 Pod"等）与显式枚举混在同一字段，bridge 无法区分"人工指引"与"可执行动作"（D4 修正后 KB 将不再有 restart_pod 枚举条目，但 bridge 白名单机制仍需治理 LLM 输出的未识别 action） | `knowledge_base.go:57,74,90,107,123,139`      | bridge default 猜测回落 → 垃圾待审批记录（audit-590264/590265 链路）                                                     |
| **D3** | **collector 的知识库预匹配传 nil 证据**：`GetSuggestions(alert.ResourceType, nil)` 恒返回空                       | `context_collector.go:322`                    | LLM 路径的 KNOWLEDGE BASE MATCHES 段恒空（engine.go:341 兜底才用真证据）；规则路径不受影响（generateRemediations 用 cause.Evidence） |
| **D4** | **OOM/CPU 条目的 restart_pod 建议逻辑错误**：OOMKilled 后 kubelet 按 restartPolicy（默认 Always）自动重启容器，"再重启一次"是重复动作；反复 OOM 进 CrashLoopBackOff 时 kubelet 也在自动退避重启，restart_pod 依旧无效——两种情形根治都是调 memory limits/查泄漏。CPUThrottling 更甚：限流不杀容器，重启毫无作用。两条还标 `AutoFixable: true`，autoMode 开启时会对刚 OOM 的 Pod 再执行一次无意义驱逐 | `knowledge_base.go:26-36,42-52`；K8s restartPolicy 语义 | 用户指出的逻辑硬伤。v1/v2 规划曾把这两条当"正确样板"，**错误，本版修正** |

### 2.4 ImagePull 规则直判的可行性（D1 修复依据）

图快照增强（12-02 已上线）使规则路径**不调 LLM 也能拿到完整证据**：
- `ResourceDetail` 含 waiting.reason=ImagePullBackOff + 镜像名
- `OwnershipSummary` 含最终 owner + 可修复性（服务端已从图算出）
- `RevisionHistory` 含上一版镜像（条件增强已采集）

规则分支只需：alertname/证据命中 ImagePull 类 → 置信度 0.9（模式固定）→ 知识库新条目给出结构化建议。**但注意**：规则建议的 action 给 `update_workload_image` 时缺 image 参数，bridge 参数化门禁会拒产计划——这是对的：规则路径产出**诊断结论+建议文本**（含上一版镜像，来自 RevisionHistory），执行提议仍由 MCP 工具带参发起或人工操作。规则直判省的是 LLM 调用，不是审批链。

### 2.5 社区同类问题调研（2026-12-02，gh api 检索含 closed）

| 项目                                                                                                                         | 发现                                                                                                                          | 状态                           | 采纳                                                                         |
| -------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------- | ---------------------------- | -------------------------------------------------------------------------- |
| **k8sgpt**                                                                                                                 | 分析器先于 LLM、纯确定性：`pkg/analyzer/pod.go` 按 `containerStatus.State.Waiting.Reason`（K8s 标准枚举）+ Events 判故障，LLM 只做解释                | 主干                           | ✅ 1b 触发条件增强：优先用图快照 waiting.reason，alertname 作兜底（告警名可自定义，waiting reason 不会） |
| **k8sgpt** [#1885](https://github.com/k8sgpt-ai/k8sgpt/issues/1885)/#1879                                                  | 误报回归语料：数据驱动夹具 `expectResults` 空列表=必须沉默，FP 修复必附案例，正反例成对                                                                      | open PR，机制已验证                | ✅ 测试范式：advisory 不产计划（反例）+ 显式枚举仍产计划（正例）成对钉住                                 |
| **k8sgpt** [#1805](https://github.com/k8sgpt-ai/k8sgpt/pull/1805)/[#1813](https://github.com/k8sgpt-ai/k8sgpt/issues/1813) | System One：LLM 后接第二模型做严格类型化动作分类；dry-run 哲学永不自动执行                                                                            | open 设计讨论，维护者要求先设计 issue，未合并 | ⚠️ 立场一致（类型化枚举、人始终在环）但**不采纳双模型**——多一次模型调用违背"简单场景零模型"意图；确定性枚举映射零成本等效         |
| **keep** [#5259](https://github.com/keephq/keep/issues/5259)                                                               | 改 incident 状态把 status 写进 alert enrichment，**覆盖丢失之前全部富化**                                                                    | open bug                     | ✅ 反面教材印证 Task 2 选前端只读聚合：派生状态写回告警记录（方案 B）正是此坑                               |
| **keep** [#6300](https://github.com/keephq/keep/issues/6300)                                                               | 万级告警 enrich 写入高延迟                                                                                                           | open bug                     | ✅ 写放大代价实证，支持不改告警存储                                                         |
| **robusta** [#2253](https://github.com/robusta-dev/robusta/issues/2253)                                                    | `rollout_restart`/`kubectl_command`/`alert_handling_job` 通用写动作全部弃用；修复是显式 trigger→action 的 playbook 直执行（**无独立审批层**，与我们提案制不同） | 已合并                          | ✅ 只采纳"动作显式绑定、不猜测"与"收窄通用写动作面"；审批门禁是我们自己的加强，非社区通行做法                          |
| **kubernetes** [#5315](https://github.com/kubernetes/kubernetes/issues/5315)                                               | Event TTL 48h→1h 有意为之                                                                                                       | 已合并                          | ✅ 印证"历史 Events 只能走图"非缺陷                                                    |

## 3. 方案

### Task 1：规则快路径修复 + bridge 治理（后端）

**1a. 知识库建议加可执行性区分（修 D2）**

`RemediationSuggestion` 已有 `AutoFixable` 但语义是"可自动执行"，与"可结构化执行"不同。**不新增字段**（复用现有语义，避免模型膨胀）：约定 **action ∈ 执行器枚举/别名 = 可执行；其余 = advisory（人工指引）**。bridge 侧落实：

- `bridge.go` default 分支 → `return nil, false`（未识别即 advisory，不猜测）
- 显式枚举与 12 个旧别名 case 保留不动
- KB 中文条目不改文案（它们本来就是人工指引语义，前端照常展示）

**1a-2. OOM/CPU 条目动作修正（修 D4，用户指出）**

- OOMKilled 条目：action 改 advisory（"排查内存问题"），AutoFixable=false；Description 明确"容器已被 kubelet 自动重启，无需再重启；反复 OOM 需调 memory limits 或查内存泄漏"；Steps 保留查内存/调 limits，**删除 rollout restart 步骤**
- CPUThrottling 条目：action 改 advisory（"排查 CPU 限流"），AutoFixable=false；Description 明确"限流不会导致容器退出，重启无效；调 CPU limits 或优化应用"
- 依据：restart_pod 的合法场景是**进程卡死但容器仍 Running**（假死/挂起），不是 OOM/限流。执行器 restart_pod 能力保留（MCP 工具路径供模型对假死场景使用），只修知识库的错误映射
- 既有测试 `TestKnowledgeBaseSuggestions` 只断言"有建议"不断言 action，改 advisory 不破坏；新增断言：OOM/CPU 建议 AutoFixable=false 且 action 非执行器枚举
- **行为变化（有意收敛，验收勿判回归）**：D4 修完后 KB 无任何 `AutoFixable=true` 条目（原仅 OOM/CPU 两条，`knowledge_base.go:35,51`）。`autoExecutableActions` 白名单虽仍含 restart_pod，但规则/KB 路径不再有来源 → **autoMode 开启也不再自动执行任何动作**，所有执行提议统一走 MCP 工具提案+人工审批。这是安全方向的正确收敛（原先唯一自动执行面恰好给了无意义动作）；`canAutoExecute` 机制与配置保留不删，未来若有真正适合自动执行的动作（如假死 Pod 重启）可经评审重新启用

**1b. ImagePull 规则分支 + 知识库条目（修 D1）**

- `analyzePodRootCause` 加 case：**优先**图快照 `ResourceDetail` 的 waiting.reason ∈ {ImagePullBackOff, ErrImagePull, InvalidImageName, CreateContainerConfigError}（k8sgpt 同款，K8s 标准枚举不受告警名自定义影响）；**兜底** alertname/summary 含 `ImagePull`/`ErrImagePull`（快照缺失时）→ RootCause{Pod, 0.9, 证据含 reason 与 alertname}
- `knowledge_base.go` 加条目：ResourceType=Pod、Keywords=["ImagePull","ErrImagePull"]、建议 action="人工排查"（advisory）、Description 模板"镜像拉取失败：检查镜像 tag/imagePullSecrets；可修复 owner 见 OWNERSHIP 段，上一版镜像见 REVISION HISTORY"、Steps 含 get_ownership_chain→list_workload_revisions→update_workload_image 工具链指引、RiskLevel=low、AutoFixable=false
- 效果：ImagePull 告警 composite 0.9 ≥ 0.8 → **跳过 LLM**，规则+知识库秒出结论；建议文本指引模型/人工走工具链（聊天路径或 MCP 提议不受影响）
- **时序约束**（读码核实）：`analyzeRootCause`（engine.go:313）先于 `collector.Collect`（:320）执行，拿不到 ResourceDetail。实现方式：Collect 之后加 `refinePodCauseBySnapshot(quickCauses, pipelineCtx)`——快照 waiting.reason 命中镜像类时把对应 cause 置信度提到 0.9 并补证据（复用 `IsImagePullReason`）；alertname 兜底分支仍在 analyzePodRootCause 内（快照缺失时生效）。composite 置信度在 refine 之后计算，跳 LLM 判定不受影响

**1c. collector 知识库预匹配传真证据（修 D3）**

`context_collector.go:322` 改为传 `[]string{alert.Labels["alertname"], alert.Annotations["summary"]}`（nil 安全过滤空串）。LLM 路径的 KNOWLEDGE BASE MATCHES 段恢复作用。

**1d. 深度诊断提示词同步新工具（补上次遗漏）**

`controllers/deep_diagnosis.go:24` 的 action 枚举仍是旧 7 个（restart_pod/rollout_restart/scale_deployment/update_deployment_image/adjust_resource_limits/delete_pod/rollout_undo），未含 `update_workload_image`/`rollout_restart_workload`，也无 ImagePull 决策树——低置信 Pod 告警走 deepDiagnoser（`auto_diagnosis.go:188`）时模型只会提议旧动作。上次工具链改动只覆盖了 diagnosis_pod.md/agent header/chat sysMsg/few-shot，漏了这条独立路径。

- 枚举补两个新工具名；risk_level=high 约束行同步含 update_workload_image
- 追加一句 ImagePull 决策指引（与 agent header 同款）：镜像拉取失败先 get_ownership_chain 定 owner，可修复则 list_workload_revisions 找上一版镜像后提议 update_workload_image；禁止 restart/delete
- 测试：`TestDeepDiagnosisPromptContainsNewTools`——deepDiagnosisSystemPrompt 含 update_workload_image、rollout_restart_workload、get_ownership_chain（字符串断言，防再漏）

**1e. 执行验证回查与 resolved 链路竞态（B 方案，用户确认）**

**问题**（窗口实值已核）：`graceRecurrence=60s`（verify.go:28）< resolved 端到端延迟——vmagent scrape 30s + vmalert interval 1m + alertmanager group_interval 10s ≈ 1.5~2.5m（12-02 e2e 实测坏 Pod 删除后仍 firing ~2m，series 需等 staleness）。就绪后 60s 回查大概率抢跑，把成功修复误判「就绪但告警未恢复」。

**B 方案**（不依赖窗口估算，优于调大 graceRecurrence）：
- `verify.go` 回查仍 firing 时：消息改 **「就绪·待告警恢复确认（resolved 链路延迟内属正常）」**，`finalSuccess=true`（就绪是事实，告警恢复交给 webhook）；不再写「就绪但告警未恢复」降级文案
- 真正的根因未消除由后续信号兜底：告警持续 firing 超 repeat_interval 会再次通知；人工可从徽章 ⏳ 与告警状态组合判断
- knownGood 更新策略不变（就绪即记录，模板健康是事实）
- 测试：mock alertReader 恒 firing → 审计消息含「待告警恢复确认」且 success=true；恒 resolved → 「执行验证通过」
- **消息契约变更**：旧串「就绪但告警未恢复」不再产生（历史审计记录仍含旧串，徽章规则保留兼容行）

**测试**（先红后绿）：
- `TestBridge_UnknownActionNoPlan`：action="排查崩溃 Pod" + Pod 根因 → plan==nil
- `TestBridge_ExplicitEnumStillPlans`：action="restart_pod" + Pod 根因 + autoMode → 计划照产（回归）
- `TestAnalyzePodRootCause_ImagePull`：alertname=KubePodImagePullBackOff → 规则分 0.9
- `TestImagePullSkipsLLM`：composite ≥ threshold 时 llmProvider 不被调（mock 计数）
- `TestKbImagePullSuggestion`：GetSuggestions("Pod", ["告警: KubePodImagePullBackOff"]) 命中新条目
- 回归：`TestRemediationBridge_CreatePlanFromDiagnosis`（Restart 别名）、`TestShouldExecuteWhitelist`、`bridge_action_test.go` 3 用例、`engine_test.go` 既有 KB 用例

### Task 2：告警详情修复状态徽章（前端，方案已确认）

`deriveRemediationStatus(auditLogs)` 纯函数 + buildBasicTab 异步拉 `API.executor.audit({fingerprint})` + 徽章 section + 失败静默降级。vitest 覆盖 7 派生规则（含 1e 新消息串）。

| 条件（按序匹配，**消息串规则必须先于通用 success/失败行**） | 徽章 |
|---|---|
| 无审计 | 不显示 |
| !success && "pending approval" && !approvedBy | 🟡 修复待审批 |
| success && "执行验证通过" | 🟢 修复已验证 |
| success && "就绪·待告警恢复确认"（1e 新语义恒配 success=true） | ⏳ 就绪·待告警恢复确认（告警状态 resolved 后前端组合显示为已恢复） |
| success（无上述消息串） | ⏳ 执行中·验证中 |
| !success && "就绪但告警未恢复"（**仅历史审计**，1e 后不再产生） | 🟠 已执行·根因未消除 |
| 其余失败 | 🔴 修复失败·需人工 |

### Task 3：告警抑制逻辑修复（S1/S2/S3，2026-12-02 读码核实，用户确认补入；**S2 优先级最高**——图拓扑是核心优势，单跳 bug 让优势打折）

**审查结论**：三层抑制（拓扑/声明式规则/因果）主体逻辑健壮（按身份跳自身、Node 只认 Node 父告警、跨 ns 防误压、变量空值防误匹配、老化同步清索引均有守卫），但存在以下已核实问题：

| # | 问题 | 证据 | 修法 |
|---|---|---|---|
| **S1** 🔴 | **两入口抑制语义分裂**：AM webhook 路径被抑制告警仍进自动诊断（`alert_service.go:489` 无守卫），external 路径却过滤（`:618` 有 `!IsSuppressed`）；`OnAlertProcessed` 内部也不查 Suppression | 读码实证 | AM 路径对齐 external：`!suppression.IsSuppressed` 才进诊断管道；被抑制告警省 LLM/队列（与降噪目标一致）。测试：抑制告警不入队（mock pipeline 计数） |
| **S2** 🟠 | **owner 单跳**：`enricher.go:222` `OPTIONAL MATCH (p)-[:OwnedBy]->(d)` 只取一跳，Pod→RS→Deployment 场景 OwnerKind=ReplicaSet，TopologyPath 缺 Deployment → Deployment 父告警压不住 Pod | nGQL 实证 | 查询改 `OwnedBy*1..2` 取最终 workload（复用图读工具链同款上溯语义，Deployment/StatefulSet/DaemonSet 为终点）；TopologyPath 追加最终 owner。测试：RS 场景路径含 Deployment；既有抑制测试回归 |
| **S3** 🟠 | **因果抑制无严重度守卫**：下游任何告警（含 warning/info）都压上游 error 告警（critical 有豁免、error 没有） | `checkCausalSuppression:312-336` 无 severity 过滤 | 下游源 severity ∈ {warning, info} 时不压上游 error 及以上；或配置化最低源严重度（默认 error）。测试：下游 warning 不压上游 error、下游 error 压上游 error |
| S4 🟠 | 源 resolved 后被抑制告警最长 4h（repeat_interval）才重评；**AM 同构 bug [#5805](https://github.com/prometheus/alertmanager/issues/5805)（open）至今未修**——被抑制告警丢失 resolved 通知，接收端永远 firing | updateActiveAlerts 只删源无唤醒 | **二期优先**（用户确认提级）：mutong 有图+活跃表+bizApp 索引，比 AM 更有条件做"源恢复唤醒被抑制者"；需被抑制者反向索引（suppressedBy → 被抑制指纹集合），源 resolved 时重评并放行/通知。改动面大，本期不做 |
| S5 🟡 | 声明式规则引擎线上零规则（`config.alert.yaml:25 rules: []`） | 配置实值 | **另案**：能力闲置非 bug；结合 S2 修复后评估是否启用 same_owner 规则替代部分拓扑抑制 |

**验收**：S1 抑制告警不烧诊断（日志无该 fingerprint 的 diagnosis pipeline started）；S2 构造 Deployment 告警+Pod 告警（RS 中间层）确认抑制生效；S3 下游 warning 不压上游 error。

**社区/业界对比（2026-12-02 gh api 实证，含 open bug）**：

| 方案 | 拓扑能力 | 抑制语义 | 状态与启示 |
|---|---|---|---|
| **Alertmanager**（事实标准） | ❌ 无拓扑，纯标签 `equal` | source/target matchers + equal 标签；缺失标签=空值易误抑制 | 主干；[#4351](https://github.com/prometheus/alertmanager/issues/4351) 跨标签名比较（equal_pairs）仍 open PR——**标签表达不了"Pod 的 owner 是 Deployment"异名关系，图天然解决**；[#5805](https://github.com/prometheus/alertmanager/issues/5805) 被抑制告警丢 resolved 通知（与 S4 同构，业界未修好） |
| **keep Topology Processor** | ⚠️ 手工维护/提供商导入（Datadog/PagerDuty/ArgoCD），非实时图 | 应用级**聚合为 incident**（非抑制）；10s 轮询+15m 回看 | 默认关闭；open bug [#6701](https://github.com/keephq/keep/issues/6701) 跨应用误关联、[#6702](https://github.com/keephq/keep/issues/6702) 独立服务不建 incident、[#5463](https://github.com/keephq/keep/issues/5463) 外键违例——**手工拓扑+轮询关联的可靠性代价，mutong 实时图+事件驱动是优势** |
| **robusta** | ❌ 无抑制层 | playbook 直执行 | 无拓扑关联 |
| **k8sgpt** | ❌ 无抑制 | known-issues 排除清单提案（[#372](https://github.com/k8sgpt-ai/k8sgpt/issues/372) open） | — |

**mutong 图拓扑优势（业界没有的）**：K8s 资源图实时自动采集（Informer→Kafka→Nebula，keep 要手工维护）；物理（OwnedBy/RunsOn）+业务（CallsApp）双层抑制（keep 只有应用层）；scope 用图边而非标签（AM #4351 想做的异名比较天然解决）。**差距**：keep 的"按拓扑应用聚合 incident"视角 mutong 没有（aggregator 只按 alertname+ns 分组）——产品取舍非缺陷，不本期做。**不采纳**：keep 手工拓扑维护、AM 纯标签 equal。

### Task 4：构建部署 + 端到端验收

- 全量编译 + diagnosis/executor/mcp 三包单测 + vet；前端 build + vitest
- 直传 tf001（sha256 校验、同 fs mv、备份）；`.start-mutong.sh` 重启（报批）
- e2e 矩阵：
  - **ImagePull 重放**：改坏 nginx 镜像 → 告警 → 诊断应走**规则路径**（日志 diagnosisPath=rule-only、无 LLM 调用、秒级完成），建议含工具链指引
  - **CrashLoop 场景**：确认不产垃圾计划（advisory 建议只展示）
  - **OOM 场景**：建议为 advisory（调 limits 指引），**不产 restart_pod 计划**；autoMode 开启也不执行（D4 修正验证）
  - **Node NotReady**：快路径样板回归（0.95 跳 LLM）
  - **深度排查路径**：构造低置信 Pod 告警触发 deepDiagnoser，确认提示词含新工具（单测钉住）；若实测触发 LLM，观察 action 输出为新枚举
  - 告警详情徽章：对 audit-590264 的 fingerprint 显示 🔴
  - **验证竞态（1e）**：修复执行后 60s 回查时告警仍 firing（resolved 链路未走完）→ 审计为「就绪·待告警恢复确认」success=true，徽章 ⏳；webhook resolved 到达后告警状态 ✅已恢复
  - **抑制三项（Task 3）**：S1 被抑制告警日志无诊断启动；S2 Deployment 父告警压住 RS 链下 Pod 告警；S3 下游 warning 不压上游 error
- 文档：PROJECT_ARCHITECTURE.md 诊断双路径描述补"ImagePull 规则直判"；本规划状态改已实施

## 4. 风险

| 风险 | 对策 |
|---|---|
| ImagePull 规则分支误吞复杂场景（如 registry 全局故障） | 规则只给"镜像拉取失败"结论+指引，不给执行动作；复杂根因仍可由人工触发 rerun 走 LLM（rerun 路径不受 threshold 限制与否需实测，若受限则注明） |
| 删 default 回落影响既有自动提案 | 显式枚举/别名不受影响，回归钉住；中文建议本来就是人工语义 |
| 规则分 0.9 + 关联告警加分使更多场景跳过 LLM | 这正是目的（省 token）；阈值 0.8 不变，加分逻辑不变 |
| 审计文案串匹配脆弱 | vitest 钉住；文案属执行器契约 |
| KB 新条目关键词与既有 CrashLoop 条目重叠 | ImagePull 关键词独立（ImagePull/ErrImagePull），不共享 |
| autoMode 自动执行面收敛为空被误判为回归 | **有意为之**（见 1a-2）：原唯一 AutoFixable=true 来源是逻辑错误的 OOM/CPU 条目；验收断言应为"autoMode 开启也不自动执行"，而非"restart_pod 仍可自动执行" |

## 5. 明确不做（另案）

- 重复审计行根因（审批幂等绕过）
- 告警状态机加字段 / 列表页徽章
- 规则路径直接产执行计划（缺参数，门禁正确拒绝；执行提议走 MCP 工具）
- 其余低分场景（Pending/Deployment/Service）提分跳 LLM——原因多样，值得模型查，不动
- bridge 模糊匹配 action（保持显式映射）

## 6. 变更记录（v1→v5）

- v1 Task 1 仅"bridge default 治理"；用户澄清**简单场景规则直判是原始设计意图**后，排查发现 D1/D2/D3 三断点，Task 1 扩为"规则快路径修复+bridge 治理"（1a/1b/1c）；评审又发现 deep_diagnosis.go 提示词枚举漏同步（上次工具链遗漏），并入 1d。总工时 1→1.5 天（含验收矩阵扩大）
- v2→v3：用户指出 **OOMKilled 后 kubelet 已自动重启容器，restart_pod 建议无意义**——复查确认 D4（OOM/CPU 两条 KB 建议动作逻辑错误且标 AutoFixable=true），v1/v2 误将其当正确样板。新增 1a-2 修正：两条改 advisory（调 limits/查泄漏指引），restart_pod 能力保留给假死场景；e2e OOM 断言反转（不产 restart 计划）
- v1 "中文 action 改枚举"方案 B 的否决理由更新：不是"错层"，而是**中文建议=advisory 语义应保留**，bridge 按枚举白名单收编即可
- v3→v4：用户问"报警抑制逻辑是否有问题"，读码审查发现 S1~S5 五项（全部核实存在，含 S2 的 enricher.go:222 单跳 nGQL 实证），用户确认补入：S1/S2/S3 入 Task 3（~0.5 天），S4（源恢复唤醒）/S5（规则空转）记录另案。总工时 1.5→2 天
- v4→v5：社区/业界抑制方案调研（AM/keep/robusta/k8sgpt，gh api 实证含 open bug）补入 Task 3；**S4 提为二期优先**（用户确认）——AM #5805 证明源恢复丢通知是业界未解难题，mutong 有图+索引更有条件做唤醒机制；S2 标注优先级最高（图拓扑核心优势）。总工时不变（S4 二期）
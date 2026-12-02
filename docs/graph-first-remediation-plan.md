# 修复动作工具链方案：读走图、写走 API、决策交给模型

> 状态：**方案已确认（2026-12-02），未实施**
> 关联：`docs/PROJECT_ARCHITECTURE.md` §4.3（采集链路）、`services/executor/`、`services/mcp/`
> 起因：镜像拉取失败告警 → 诊断给出 `restart_pod` → 执行器拒绝 Pending Pod → 「批准→拒绝」死循环；且工具只覆盖 Deployment，漏掉 StatefulSet/DaemonSet/CRD

## 1. 核心原则（用户确认的边界）

**除了写操作和执行后验证，全部读图。**

| 操作 | 数据源 | 依据 |
|---|---|---|
| 归属链 / 拓扑邻居 | 图（OwnedBy 边） | 多跳一条语句；API 需自行拼 ownerReferences |
| 当前镜像 / 容器状态 | 图（`resource_define` 完整对象），**执行前 API 复核 resourceVersion** | 快照含 spec+status（实测） |
| revision 历史与旧镜像 | 图（ReplicaSet / ControllerRevision 顶点） | 图已采集（实测 149 / 94 个） |
| 历史 Events | **只能走图** | API 侧 Event TTL 1h；图 Event **顶点**（K8sResource，无 TTL）长期留存（实测已删 2646 条 vs API 0 条），结构化 **Events 边** TTL 24h |
| 写操作（改镜像/回滚/重启） | API | 图是只读快照 |
| 执行后就绪验证 | API | 必须实时 |

诊断策略（选什么动作）**不写死在 Go 里**：上下文给全 → 提示词决策树 → 模型选工具。执行器只保留安全护栏（如 Pending Pod 拒绝重启）。

## 2. 已核实事实（2026-12-01/02 实测）

### 2.1 图数据

| 事实                                                                                   | 证据                                                                                                        |
| ------------------------------------------------------------------------------------ | --------------------------------------------------------------------------------------------------------- |
| `resource_define` = 完整对象 JSON（spec+status）                                           | `k8sresource_kafka.go:263` `unstructuredObj.MarshalJSON()`；Pod 快照含 `containerStatuses`（抽样 3/3 true，8491B） |
| Informer 采集全部 API 资源（含 Event/RS/ControllerRevision）                                  | `k8sresource_collector.go:350` discovery 遍历；`handleResourceEvent` 无 kind 过滤                               |
| Event 专门建边                                                                           | `collector.go:125-130` 两分支 → `relationships.go:728` `INSERT EDGE Events(eventTime,note,reason,...)`       |
| Event 总量 2658（存活 12：core/v1=3、events.k8s.io/v1=9；已删 2646：1209+1437）                            | K8s Event TTL 1h → Deleted 事件标记 is_deleted；图保留历史，API 当前 0 条，两边一致，**无漏采**                                  |
| Events 边 87 条                                                                        | 实测                                                                                                        |
| Pod owner 分布（存活）：DaemonSet 56、ReplicaSet 46、StatefulSet 27、Cluster 1、NebulaCluster 1 | OwnedBy 按 owner_kind 聚合                                                                                   |
| Pod→RS→Deployment 两跳可通；RS→Deployment 边 150 条                                         | mirror-redpanda-connect、cert-manager 实测                                                                   |
| Pod→StatefulSet 一跳可通                                                                 | dg-one/vmagent-0 → vmagent                                                                                |
| 同名历史顶点残留，必须 `is_deleted:false`                                                       | vmagent-0 三顶点 → 过滤后 1                                                                                     |
| RS 149 / ControllerRevision 94 / Job 3 / CronJob 0（存活）                               | ControllerRevision 快照 4.4-7.2KB 含 image                                                                   |

### 2.1b 告警自动诊断已有的上下文（可复用，代码实证）

| 内容 | 位置 | 形态 |
|---|---|---|
| 物理拓扑（**带方向**） | `context_collector.go:138` → `topology.go:33` `GetTopologySnapshot(uid)`，2 跳 BFS；`parseEdges` 查 `type(e), id(src), id(dst)` | 已渲染进提示词：`Edge: <uid> -[OwnedBy]-> <uid>`（`llm_http.go:332`、`eino_provider.go:157`） |
| 业务拓扑 | `PipelineContext.BusinessCalls` + `BizImpactCtx`（`context_collector.go:301`） | 业务调用链 + 影响面，已进提示词 |
| 影响评估 / 日志 / 指标 / 相似案例 / 知识库 | `ImpactAssessment`、PodLogs、EsLogs、Metrics、SimilarCases、KnowledgeMatches | 已采集并进提示词 |

**缺口**：边只有 type 无 owner_kind；节点结构含 Kind/Name/Namespace/UID/IsDeleted（`models/diagnosis/diagnosis.go:66-72`），但渲染只输出 Kind/Name/UID/IsDeleted，namespace 未进提示词，模型需自行拼 uid 对边；无可修复性判定；无 waiting.reason/当前镜像/revision 历史/Events。

**结论**：自动诊断路径**增强现有快照**，不重复造采集；`get_ownership_chain` 等 MCP 工具只服务 chat/Agent 路径（该路径无预采集上下文）。

### 2.2 现有实现缺口

| 位置                                                      | 现状                                                                  | 问题                         |
| ------------------------------------------------------- | ------------------------------------------------------------------- | -------------------------- |
| `mcp/server.go:348` `query_topology`                    | 扁平邻居列表 + 边类型集合                                                      | 无方向无边属性，模型分不清父/子/兄弟        |
| `mcp/server.go` `inspect_resource(Pod)`                 | phase/容器状态/image/conditions                                         | 无 ownerReferences、无 Events |
| `mcp/exec_tools.go`                                     | `restart_pod_safe`/`delete_pod` 任意 Pod；其余 5 个执行工具**全部仅 Deployment** | STS/DS/CRD 无工具可用           |
| `executor.go:639` `rolloutUndoDeployment`               | 仅 Deployment（遍历 RS revision）                                        | 无 STS/DS 实现                |
| `verify.go:248`                                         | 默认 `checkDeploymentRollout`                                         | 非 Deployment 动作验证必错        |
| `bridge.go:141`                                         | RolloutUndo/Restart 要求 root.ResourceType=Deployment，否则不生成计划         | STS/DS 落回 restart_pod      |
| `executor.go:498`                                       | 非 Running/Succeeded 拒绝重启                                            | 正确护栏，保留                    |
| `configs/prompts/diagnosis_pod.md` + `tool_examples.go` | 镜像拉取场景只说"检查镜像名/secret"                                              | 无决策树、无工具链示例                |
| `services/diagnosis/remediation_escalate.go`（未部署）       | 硬编码 Pod→RS→Deployment 升级                                            | **错层，删除**                  |

### 2.3 伴生缺陷（另案处理）

- 同一 plan_id 两条审计（590264/590265，间隔 2min，success=false）；审批幂等 409 保护被绕过，原因未查清
- 告警状态机只有 firing/resolved，无「已执行待确认」，修复动作与告警状态无关联

## 3. Pod owner 全类型矩阵（一次考虑全）

| #   | owner_kind                               | 现存 Pod | podTemplate 可改                 | 处置                                                    |
| --- | ---------------------------------------- | ------ | ------------------------------ | ----------------------------------------------------- |
| 1   | ReplicaSet → Deployment                  | 46     | ✅                              | 工具执行：update_workload_image / rollout_undo（high，待审批）   |
| 2   | StatefulSet                              | 27     | ✅（**禁碰 volumeClaimTemplates**） | 工具执行：update_workload_image / rollout_restart_workload |
| 3   | DaemonSet                                | 56     | ✅                              | 同上                                                    |
| 4   | Job（→CronJob）                            | 3/0    | ❌ template 不可变                 | **不生成计划**：给人建议（删重建 / 改 jobTemplate）                   |
| 5   | CRD 控制器（Cluster/NebulaCluster/CloneSet…） | 2      | ❌ 需改 CR spec                   | **不生成计划**：指出 CR 名与字段                                  |
| 6   | Node（静态 Pod）                             | 0      | ❌ 节点清单                         | **不生成计划**                                             |
| 7   | 裸 Pod                                    | 0      | ❌ 无控制器                         | **不生成计划**（重启=永久减副本）                                   |

**拒绝发生在工具契约层**：不支持的 kind 立刻返回「为什么不行 + 该改什么」，不产生必然失败的待审批计划。

## 4. 工具设计

### 4.1 读工具（全部走图）

| 工具 | 实现 | 输出 |
|---|---|---|
| `get_ownership_chain(kind,name,ns)` | `OwnedBy*1..3` + `is_deleted:false`；图查不到时回退 API ownerReferences | 链路 + 最终 workload + **可修复性判定** + 建议工具名 |
| `query_topology`（改造） | GO 语句 YIELD dst+type(edge)+properties(edge) | 边三元组：`Pod x --OwnedBy(owner_kind=..)--> RS y` |
| `list_workload_revisions(kind,name,ns)` | Deployment→RS 顶点 revision 注解；STS/DS→ControllerRevision 顶点；从 resource_define 提取镜像 | revision → 镜像 → 是否 active |
| `inspect_resource`（增强） | Pod 状态从 resource_define 解析；**Events 从图 Events 边取（含历史）** | 补 waiting.reason/message、image、imagePullSecrets 名、Events |

### 4.1b 自动诊断路径：增强现有快照（优先于新增工具）

| 增强 | 做法 | 额外查询 |
|---|---|---|
| 边可读化 | 渲染时 uid 换成 `kind/name`，边带 owner_kind | 0（复用已取的边） |
| ownership 摘要 + 可修复性 | 服务端从**已取回的边**算出最终 workload、是否可修、建议工具名，一段摘要进提示词 | 0 |
| waiting.reason / 当前镜像 | 采集时 `FETCH PROP resource_define`（图里已有） | 1 |
| revision 历史 / 历史 Events | **条件增强**：waiting reason 命中镜像类才查 RS/CR 顶点与 Events 边 | 0～2 |
| 业务影响用于审批 | `BizImpactCtx` 已知受影响业务 → 提案风险标注与审批上下文 | 0 |

### 4.2 写工具（走 API，提案制）

| 工具 | kind 白名单 | 风险 | 执行门禁 |
|---|---|---|---|
| `update_workload_image(kind,name,ns,container,image,fingerprint)` | Deployment/StatefulSet/DaemonSet | high | 永远待审批；执行前 API 取 resourceVersion 与提案时快照比对，不一致拒绝 |
| `rollout_restart_workload(kind,name,ns,fingerprint)` | 同上 | medium | 待审批 |
| `rollout_undo`（现有） | Deployment | high | 不变 |

旧 `update_deployment_image`/`rollout_restart` 保留为 kind=Deployment 别名。

### 4.3 执行器与验证按 kind 分派

| 动作 | Deployment | StatefulSet | DaemonSet |
|---|---|---|---|
| 改镜像 | patch spec.template | patch spec.template（字段白名单，禁 volumeClaimTemplates） | patch spec.template |
| 重启 | 现有 | 按逆序逐 Pod | 逐节点 |
| 回滚 | 现有 RS revision | **二期**（ControllerRevision 恢复，涉存储风险） | **二期** |
| 验证 | checkDeploymentRollout | 新增：observedGeneration+readyReplicas | 新增：desired==numberReady |

### 4.3b 数据源选择依据（读图 vs 全 API，实测）

| 指标 | 读图 | 全 API |
|---|---|---|
| 两跳归属 | 1 条语句，服务端 9.9ms | ≥2 次调用（kubectl 墙钟 82/77ms，含客户端开销） |
| 拿全归属+历史版本+各版镜像+历史 Events | 3～4 条图查询 | 5～6 次 API |
| 历史 Events | 顶点长期留存（2646 条已删）；Events 边 TTL 24h | 0 条（TTL 1h） |
| 已删对象/超 revisionHistoryLimit 的历史 | 仍在（is_deleted:true） | 已裁剪 |
| 新鲜度 / 故障域 / 实现复杂度 | 异步滞后；多依赖 Nebula+Kafka；需 sanitizer 与 is_deleted 纪律 | 实时权威；只依赖 apiserver；直白 |

写操作两者都必须 API。读图胜在多跳、历史、apiserver 压力与权限面；代价是滞后与额外依赖，用「执行前复核 resourceVersion + 图查不到回退 API」对冲。

### 4.4 提示词决策树（diagnosis_pod.md + tool_examples.go）

```
镜像/配置拉取失败（ImagePullBackOff/ErrImagePull/InvalidImageName/CreateContainerConfigError）：
1. get_ownership_chain(Pod) → 最终 owner + 可修复性
2. owner ∈ {Deployment,StatefulSet,DaemonSet}：
   list_workload_revisions → update_workload_image(上一版镜像)
   Deployment 整版回退可用 rollout_undo
3. owner ∈ {Job,CronJob}：给重建/改 jobTemplate 命令，不调执行工具
4. owner = CRD：指出需修改的 CR 字段，不调执行工具
5. owner = Node：静态 Pod，改节点清单
6. 裸 Pod：无控制器，人工处理
✗ 禁止对 Pending Pod 调 restart_pod_safe
```

### 4.5 删除硬编码

删 `services/diagnosis/remediation_escalate.go` + `engine.go` 两处调用（该改动从未部署到 tf001，线上二进制不含它）。保留 executor 的 Pending 拒绝护栏。

## 5. 落地步骤与验收

| 步 | 内容 | 验收 | 估时 |
|---|---|---|---|
| 1 | get_ownership_chain + query_topology 边三元组（**仅 chat/Agent 路径**；自动路径见 1b） | vmagent-0 → StatefulSet/vmagent；grafana Pod 跨两跳 → Deployment/grafana；nebula-storaged-0 → StatefulSet（标注禁改存储）；pg Pod → Cluster CRD（不可修复标注） | 0.5 天 |
| 1b | 自动诊断快照增强（边可读化 + ownership 摘要 + 条件增强） | 提示词含可读边与可修复性摘要；ImagePull 场景带出 revision 与 Events | 0.5 天 |
| 2 | list_workload_revisions（图） | nginx 返回 revision 29/30 与镜像，与 API 抽查一致 | 0.5 天 |
| 3 | inspect_resource 增强（图状态 + 图 Events） | 输出含 waiting.reason 与历史 Events | 0.5 天 |
| 4 | 写工具 + executor kind 分派 + 三种验证 + resourceVersion 复核 | 单测三 kind；STS 临时对象验证 volumeClaimTemplates 不变；快照滞后时拒绝执行 | 1.5 天 |
| 5 | 提示词六分支 + 示例 | 重放 ImagePull 告警产出 update_workload_image；重放 OOM/CrashLoop 不误伤 | 0.5 天 |
| 6 | 删硬编码、构建、部署（clum-cli push 直传，禁压缩）、重启验收 | healthz 200；端到端：改坏 nginx 镜像 → 告警 → 诊断给对工具 → 批准 → Running → resolved | 0.5 天 |

按 owner 类型各测一遍：Deployment（nginx）、StatefulSet（临时 STS）、DaemonSet（dry-run 提案）、CRD（nebula-storaged，应无计划）、裸 Pod（应无计划）。

## 6. 风险

| 风险 | 对策 |
|---|---|
| 图快照滞后（Informer→Kafka→Nebula 异步，resync 30min） | 提案携带 resourceVersion，执行前 API 复核，不一致拒绝 |
| 历史顶点残留 | 全部查询强制 is_deleted:false |
| 图查不到刚建的资源 | get_ownership_chain 回退 API ownerReferences |
| STS 误改存储模板 | patch 字段白名单 + 单测断言 |
| 提示词改动影响其它诊断场景 | 重放 OOM/CrashLoop/ImagePull 三类历史告警比对 |
| 重复审计/状态机缺陷 | 另案，不混入本方案 |

## 7. 勘误记录（本方案讨论中更正过的错误判断）

1. ~~"图不存容器状态，需 API"~~ → resource_define 是完整对象，含 status
2. ~~"revision 历史图里没有"~~ → RS/ControllerRevision 均已采集且含镜像
3. ~~"Events 采集不全（仅 12 条），需走 API"~~ → 12 是存活数，历史 2646 条顶点在图里；API 因 TTL 反而只剩 0。注意 Events **边** TTL 24h（`schema.ngql:161`），`QueryResourceEvents` 读边，结构化事件留存约 1 天；Event **顶点**无 TTL 长期留存
4. ~~"只考虑 ReplicaSet→Deployment"~~ → 实测 DaemonSet 56 > RS 46，另有 STS 27 与 CRD 2，全矩阵见 §3
5. ~~"模型看不到父资源"~~ → 仅对 MCP `query_topology` 成立；告警自动诊断提示词里本就有带方向的物理拓扑与业务拓扑，应复用增强而非重复采集
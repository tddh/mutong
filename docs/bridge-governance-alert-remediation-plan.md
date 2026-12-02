# 规则快路径 + bridge 治理 + 修复徽章 + 抑制修复 实施方案

> 状态：已实施并验收（2026-12-02 部署 tf001，最终二进制 d31380284021625a，含后续统计口径修复）。实施中发现并修复的既有缺陷：① 图内 resource_define 双重 JSON 编码导致 FetchResourceDefine/QueryWorkloadRevisions 静默失败（读取侧补 strconv.Unquote）；② 快照边 LIMIT 截断使归属链停在 ReplicaSet 被误判 CRD（链尾非终点时回退完整图查询）；③ 抑制计数对 AM 重发重复累计（324916 vs 真实事件 1）→ 按 fingerprint 去重 + DB 清洗；④ 指标 series 惰性创建致重启后 No data → 启动预发布；⑤ Grafana 活跃告警面板漏 status=firing 过滤。排查过程备份 docs/archive/bridge-governance-alert-remediation-plan.v1-v4.md

四个任务并列，合计约 2 天。Task 1/2/3 相互独立可并行，Task 4 收口。

## Task 1：规则快路径修复 + bridge 治理（后端，~0.5 天）

| # | 怎么改 | 缺点/代价 |
|---|---|---|
| 1a | `bridge.go` default 分支改 `return nil, false`：未识别 action 不猜测、不产计划；显式枚举与 12 个旧别名不动 | 未映射的新动作名不产自动提案（诊断建议文本仍展示，MCP 工具路径不受影响） |
| 1a-2 | 知识库 OOM/CPU 两条：action 改 advisory（"排查内存问题"/"排查 CPU 限流"），AutoFixable=false，描述写明"kubelet 已自动重启，无需再重启；根治调 limits/查泄漏"，删 rollout restart 步骤 | **autoMode 自动执行面收敛为空**（KB 不再有 AutoFixable=true 来源）——有意为之，验收断言"autoMode 也不自动执行"；canAutoExecute 机制保留，未来经评审可重启用 |
| 1b | ImagePull 规则直判：`analyzePodRootCause` 加 alertname/summary 兜底 case（0.9 分）；Collect 后加 `refinePodCauseBySnapshot`——图快照 waiting.reason ∈ {ImagePullBackOff, ErrImagePull, InvalidImageName, CreateContainerConfigError} 时提分补证据（复用 IsImagePullReason）；知识库加 ImagePull 条目（advisory，Steps 含 get_ownership_chain→list_workload_revisions→update_workload_image 指引） | 规则只给结论+指引不给执行动作（缺 image 参数，门禁正确拒绝）；registry 全局故障等复杂根因需人工 rerun 走 LLM |
| 1c | `context_collector.go:322` 知识库预匹配改传真证据 `[alertname, summary]`（过滤空串） | 无 |
| 1d | `deep_diagnosis.go:24` 提示词枚举补 update_workload_image/rollout_restart_workload + ImagePull 决策指引（禁 restart/delete） | 无 |
| 1e | `verify.go` 回查仍 firing：消息改「就绪·待告警恢复确认（resolved 链路延迟内属正常）」，success=true；旧串「就绪但告警未恢复」不再产生 | 消息契约变更，前端徽章需同步（Task 2）；真未恢复靠告警持续 firing + 人工判断 |

**测试**：UnknownActionNoPlan（中文 action+Pod→nil）／ExplicitEnumStillPlans（restart_pod 回归）／OOM/CPU 建议 AutoFixable=false／ImagePull 规则 0.9 且跳 LLM（mock 计数）／KB ImagePull 命中／DeepDiagnosisPrompt 含新工具（字符串断言）／回查 firing→新消息 success=true、resolved→「执行验证通过」／既有 bridge/engine 测试回归。

## Task 2：告警详情修复徽章（前端，~0.5 天）

| 怎么改 | 缺点/代价 |
|---|---|
| `alerts.js` 新增纯函数 `deriveRemediationStatus(auditLogs)`；buildBasicTab 异步拉 `API.executor.audit({fingerprint})` 渲染徽章 section；失败静默降级 | 仅详情页有徽章，列表页没有（后续需要再评估）；每次开抽屉多一次请求 |

派生规则（按序，消息串先于通用行）：

| 条件 | 徽章 |
|---|---|
| 无审计 | 不显示 |
| !success && "pending approval" && !approvedBy | 🟡 修复待审批 |
| success && "执行验证通过" | 🟢 修复已验证 |
| success && "就绪·待告警恢复确认" | ⏳ 就绪·待告警恢复确认 |
| success（无上述串） | ⏳ 执行中·验证中 |
| !success && "就绪但告警未恢复"（仅历史审计） | 🟠 已执行·根因未消除 |
| 其余失败 | 🔴 修复失败·需人工 |

**测试**：vitest 覆盖 7 规则 + 空数组 + 多条取最新。

## Task 3：告警抑制修复（后端，~0.5 天，S2 最优先）

| # | 怎么改 | 缺点/代价 |
|---|---|---|
| S2 | `enricher.go:222` owner 查询改 `OwnedBy*1..2` 上溯到最终 workload（Deployment/StatefulSet/DaemonSet 终点），TopologyPath 追加最终 owner | 图查询多一跳（毫秒级）；topologyCache 结构不变 |
| S1 | `alert_service.go:489` AM 路径加 `!suppression.IsSuppressed` 守卫，对齐 external 路径 | 被抑制告警不再自动诊断（降噪本意）；人工仍可对被抑制告警手动 run_diagnosis |
| S3 | `checkCausalSuppression` 加严重度守卫：下游源 severity ∈ {warning, info} 不压上游 error 及以上 | 下游低级别告警不再压上游——噪声略增，正确性优先 |

**测试**：RS 中间层场景路径含 Deployment、Deployment 父告警压住 Pod；抑制告警不入诊断队列（mock 计数）；下游 warning 不压上游 error、下游 error 压上游 error；既有抑制测试回归。

**二期优先（本期不做）**：S4 源恢复唤醒被抑制者（需 suppressedBy 反向索引，改动面大；AM #5805 同构 bug 业界未修好，mutong 有图+索引更有条件做）。

## Task 4：构建部署 + 端到端验收（~0.5 天）

- `go build ./...` + diagnosis/executor/mcp/alert 包单测 + vet；前端 build + vitest
- 直传 tf001（clum-cli push、sha256 校验、同 fs mv、备份 .bak）；`.start-mutong.sh` 重启（**报批**）
- e2e 断言：
  1. ImagePull 重放 → 诊断走规则路径（日志 rule-only、无 LLM、秒级），建议含工具链指引
  2. CrashLoop → 不产垃圾计划
  3. OOM → advisory 建议，不产 restart 计划，autoMode 也不执行
  4. Node NotReady → 0.95 跳 LLM 回归
  5. 深度排查提示词含新工具（单测钉住）
  6. 徽章：audit-590264 的 fingerprint 显示 🔴
  7. 验证竞态：回查时告警仍 firing → 「就绪·待告警恢复确认」success=true 徽章 ⏳；webhook resolved 后告警 ✅已恢复
  8. 抑制：被抑制告警无诊断启动日志；Deployment 压住 RS 链下 Pod；下游 warning 不压上游 error
- 文档：PROJECT_ARCHITECTURE.md 补 ImagePull 规则直判与新工具行为

## 明确不做（另案）

重复审计行根因／告警状态机加字段／列表页徽章／规则路径直接产执行计划／低分场景提分跳 LLM／bridge 模糊匹配／S5 规则空转
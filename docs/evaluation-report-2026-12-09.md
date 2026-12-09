# 重明（Mutong）项目全面评估报告

| 项目 | 说明 |
| --- | --- |
| 评估日期 | 2026-12-09 |
| 评估对象 | `gitee.com/tddh/mutong`（GitHub 镜像 `tddh/mutong`），分支 `develop`，审计基线 HEAD `5ca5f05`（2026-12-07 推送）。⚠️ 同日 15:48-15:49 用户新增提交 `ef90e68`/`85e92d4`（87 文件 +3,573 行），部分发现已缓解/口径已变化——**以 §15 补记复核为准** |
| 评估方式 | **16 个并行切片全量精读**（全部 Go 源码与测试 85,255 行 + 前端 14,408 行逐行读完）+ 父进程工程切片（构建/CI/部署/配置/脚本/文档）+ 高危结论逐条实证复核（overlay 单测、独立 go run、gh API、CI 日志） |
| 证据标准 | **以代码为准**：文档声明一律当待验证假设，逐条给「属实/不属实/部分属实」+ file:line；子代理假阳性经父进程实证修正（见 §0.3）；未验证项显式标注 |
| 前次基线 | `docs/evaluation-report-2026-11-12.md`（HEAD `913d6e7`，69 项发现，总分 6.5/10），本次为 27 天后复评 |
| 编号规则 | `P1`（高：功能不可用/安全缺陷/数据丢失）、`P2`（中）、`P3`（低）；本次未发现 P0（无未认证 RCE/数据破坏级缺陷） |

---

## 0. 评估方法与证据基线

### 0.1 实测基线（全部为本次实际运行结果）

| 实测项 | 结果 |
| --- | --- |
| `go build ./...` / `go vet ./...` | 通过 / 零告警（go1.27.4 darwin/arm64） |
| `go test -race ./...` | **全绿**：39 个有测试包，0 失败，0 数据竞争；4 包无测试（interfaces/alert、models、models/audit、models/executor） |
| 覆盖率（双口径） | 自有测试口径 **38.3%**；全仓 `-coverpkg=./...` 去重语句口径 **42.1%（8,925/21,202）**。两口径差异来自跨包测试 exercised 代码，引用时必须注明 |
| 前端 | ESLint 0 error / 32 warning；vitest **13 文件 83 用例全过**（1.44s） |
| `gofmt -l` | **20 个文件未格式化**（含 8 个非测试文件） |
| `go mod verify` / `tidy -diff` | 验证全过；tidy 有漂移（client_model 应为直接依赖） |
| `govulncheck ./...` | **1 个可达漏洞**：GO-2026-6974（otel/sdk+trace 1.45.0，修复版 1.47.0；可达路径 fosite introspect、llm_http GenerateEmbedding）；另 6 个导入不可达 + 1 个 require 不可达 |
| **远端 CI（HEAD 5ca5f05）** | **红**。Lint 失败：gofmt×3、gosec G703 路径穿越×2（cmd/main.go:631、casbin.go:29）、ineffassign×1（engine.go:326，经复核为无害死存储）、unused×6；Govulncheck 失败（同上）。Test/Build/Frontend/Docker 四 job 绿 |
| 发布实态 | 远端 **tags 空、releases 空、ghcr 包 404**；本地 tag v0.1.0 未推送。release.yml 完整但**从未触发** |
| GitHub 指标 | 5 star / 1 fork / 1 watcher / 10 open issues（全部 dependabot，最早 2026-06-09）；MIT；created 2026-06-09 |
| 提交统计 | 138 提交，56 个 fix（**40.6%**）；首提交 2026-06-02；月度：6月46 / 7月0 / 8月15 / 9月30 / 10月1 / 11月18 / 12月28 |

### 0.2 代码规模与审计覆盖

| 部分 | 规模 | 审计方式 |
| --- | --- | --- |
| Go 源码（含测试） | 457 文件 / 85,255 行（测试 156 文件 30,254 行；测试函数 950 个） | 16 切片逐行全读（附录 A） |
| 前端 view/src | 38 个 js / 14,408 行 + 10 个测试 ts / 851 行 | 3 切片逐行全读 |
| mutongctl CLI | 15,815 行 / 21 命令模块 / 96 子命令 | 2 切片逐行全读 |
| 构建/CI/部署/配置/脚本 | Justfile、2×Dockerfile、2×compose、entrypoint、schema.ngql、smoke_test.sh(547行)、update_nebula.sh、init 脚本、deploy/logging 全部、configs 全部 example+profiles+prompts+rules、ci.yml/release.yml/golangci/dependabot/pre-commit | 父进程全读 |
| 文档 | README 中英、PROJECT_ARCHITECTURE、CHANGELOG(240行)、TODO(334行)、ROADMAP、evolution、SECURITY、CONTRIBUTING、mutongctl-usage、ngql.md、前次评估报告 | 父进程全读 |
| 明确不在逐行范围 | view/dist 构建产物、node_modules、code-city 生成 HTML 与 vendor、artifacts 二进制、.git 对象 | 副产物/生成物，非核心代码 |

### 0.3 实证复核与假阳性修正（评估自身的质量控制）

高危结论一律二次实证。本次修正的假阳性/夸大表述：

| 原断言 | 实证结果 |
| --- | --- |
| 「Nebula 密码进 Debug 日志」（ConfigAsm） | **否定**：overlay 单测实测 `zap.Any(SessionPoolConf)` 输出 `{}`（unexported 字段被编码器跳过） |
| 「server.address 被顶成 0.0.0.0 暴露面放大」（ConfigAsm） | **修正**：实测 address/port 正常加载；被丢弃的是 7 个 camelCase 字段 |
| 「Get 接口也泄漏 Secret」（TopoBiz） | **修正**：Get 查询只 RETURN 7 列，resource_define 恒空；泄漏口仅 GetResourceDefine |
| 「MCP 工具 32 个」（CtrlBiz） | **修正**：漏数 `s.searchSimilarCasesDef()` 函数调用项（server.go:341）；终裁 **33 = 24 诊断 + 9 执行** |
| 「流式全程空气泡」（FePages1） | **校准**：工具事件触发重渲染时批量显现；纯 Generate 路径才全程空白 |

父进程独立实证（overlay 单测不落仓库、独立 go run、亲读代码）：Secret 脱敏失效、profile 指标模板断裂、SeedClients(nil) panic、ServerConfig 加载行为、CLI 三个 P1、EndpointSlice 越界+worker 减员、限流语义、重放大小写绕过、MCP 工具计数。

---

## 1. 执行摘要

**总评分：6.1 / 10**（维度加权见 §13；与前次 6.5 口径不同——本次审计深度更大、维度拆分更细，数值不可直接对比，见 §11）。

**一句话结论**：安全骨架、执行闭环设计与测试反例文化明显高于同规模个人项目平均水平；但系统性弱点是**「集成接缝」**——单元各自正确、组合起来断裂。本次 17 项 P1 中绝大多数不是「写不出好代码」，而是**跨文件契约没人测**：模板生产者与消费者格式不符、YAML 规则遮蔽 Go 规则、CLI flag 声明与读取断链、前端页面与后端端点不存在、脱敏函数与存储编码不符。

**当前适用形态**：单集群、单副本、admin 单用户（或小团队互信）场景下，核心闭环（告警→抑制→诊断→提案→审批→执行→验证→回滚→复盘）真实可用且设计保守扎实。**不适合**：多用户权限隔离（越权缺陷）、多集群（语义烂尾）、程序化服务账号（SAT 恒 403）、生产级 SLA（CI 红、发布未闭环、采集 worker 可瘫痪）。

**Top 风险（P1 摘录，全表见 §12）**：

1. **Secret 明文泄漏**：`/api/v1/k8s/resources/graph/resource-define` 脱敏 fail-open，任何 read 角色可取 Secret 全量 data（含 base64 私钥）——overlay 单测实证。
2. **资源指标子系统默认部署下静默全坏**：profile 模板 `%[1]s` 与填充逻辑 `%s` 计数契约断裂，渲染出 `%!s(BADINDEX)` 坏 PromQL——go run 实证。
3. **会话越权组合拳**：`by-alert` 无属主校验读他人会话 + `closeChat` 无属主校验删任意会话。
4. **CLI 远程能力全断**：`--server/--token` 无效、`auth login -s` 无效、`terminal` 协议错配 100% 不可用。
5. **PG-less 降级启动必崩**（SeedClients(nil) panic，实证）；**采集 worker 可被逐个杀死至停摆**（EndpointSlice 越界 + recover 后不补充，实证）。
6. **长燃告警无界重复诊断**：AM group_interval=10s 下最坏 8,640 次完整诊断/天/指纹（含 LLM+Agent），无冷却无并发上限。
7. **CI 红 + 发布从未闭环**：HEAD Lint/Govulncheck 失败；tag 未推送、无 Release、ghcr 404。

---

## 2. 功能完整性矩阵（以代码为准）

| 模块 | 状态 | 关键证据 |
| --- | --- | --- |
| 资源采集→Kafka→Nebula 拓扑 | ✅ 闭环（单集群） | 乱序防御/误删闸/DLQ 真实存在；但生产端无重试（kafka.go:78-79）、worker panic 减员（P1-9） |
| 拓扑可视化 | ✅ 可用 | **仅 force-graph+d3-force，无 G6/三引擎切换**（topology.js:1-3；README 失真）；无节点数护栏、力导向永不冷却 |
| 告警接入/抑制/聚合/通知 | ✅ AM 路径闭环且质量高 | 抑制语义反例测试全仓上乘；**external 路径 P1 panic**（alert_service.go:615-619）+通知指标口径错 |
| AI 诊断（规则+LLM+Agent） | ✅ 闭环 | 三级回退/auto_fixable 强制 false/槽位 2 属实；**指标证据源全坏**（P1-4）；置信度自反馈债（0.5+0.15+0.15 跳 LLM，TODO 自认） |
| 诊断对话（Web） | ⚠️ 可用但有缺陷 | 流式渲染绕过 Vue Proxy（P1，工具事件间内容不刷新）；前端 300s>后端 180s 硬停 |
| 自愈执行器 | ✅ 闭环（设计亮点） | 13 动作/白名单仅 restart_pod/验证真替身+30s 就绪+60s 回查/generation 复核/自动回滚属实；PDB 回落硬删（P2）、PG 作废口径分叉（P1-16） |
| 巡检 | ⚠️ **核心规则默认失效** | 随包 6 个 YAML 全部遮蔽同名 Go 规则：cert_expiry 退化为存在性提醒、monitoring_blindspot 告警方向反转（P1-12） |
| 复盘分析 | ⚠️ 闭环但有数据缺陷 | 重新生成**覆盖人工修正**（P1-10）；MTTD 恒 "<1s" 占位；「因果链 DAG」实为平铺启发式 |
| 知识检索（pgvector+图+语义） | ⚠️ 链路已修但默认配置断 | 五层断链修复属实、竞态修复真 barrier 测试；**模板默认 1536 维模型 vs 列 vector(1024) 硬编码→写入静默失败**（P1-11） |
| 日志查询 | ⚠️ 环境未接通+假功能 | ES 不探测连通性；前端 warn/info 级别过滤是死代码（logs.js:30-46） |
| 指标查询 | ❌ **默认部署静默全坏** | P1-4（模板契约断裂）；另 GetDeploymentCPU/MemoryUtilization 等待的指标名全仓无生产者 |
| 链路追踪 | ❌ 协议错配不可用 | 请求 Jaeger Query 风格 API 打在 OTLP 接收端口 4318（otel_query.go:42/95/168）；开启 enabled 也全 404 |
| Web 终端 | ✅ 可用 | 帧协议正确/系统 ns 拒绝/白名单/审计/100 并发属实 |
| CLI 终端 | ❌ 100% 不可用 | io.Copy(UnderlyingConn()) 裸 TCP 绕过 WS 帧（ws.go:101-110，P1-7） |
| MCP 工具服务器 | ✅ 33 工具（24 诊断+9 执行） | 最小 21（无条件）最大 33；/tools 展示未接线工具；安全组实际也一律只提案（比文档更强） |
| mutongctl CLI | ⚠️ 本地可用/远程断 | 21 模块 96 子命令；--server/--token/-s 三断链（P1-5/6）；config 写回丢 admin_key |
| 认证/RBAC | ⚠️ 骨架强/有越权 | 默认拒绝/四身份/HMAC 会话/设备流 RFC8628 属实；closeChat/by-alert 越权（P1-2/3）、SAT 恒 403（P1-14） |
| 多集群 | ❌ 声明存在实际烂尾 | 采集=第一个成功连接集群；终端/执行器/诊断=map 随机一项；缓存键无 cluster 维度；Enable 字段无消费 |
| 业务拓扑（Beyla/OTel） | ✅ 闭环 | BLS/TTS/Flow 三同步器属实；多集群 bizUID 前缀不确定（P2） |
| 用户/角色管理 | ⚠️ 只读+假角色 | 无 CRUD；RoleService 硬编码返回 Default Role；/api/v1/users 硬编码 ID=1 |
| 外部知识检索 | ✅ 可用 | PII 脱敏+注入过滤真实；审计仅日志不落库（文档如实标注） |
| 自身监控 | ✅ 亮点 | P0-P3 指标体系+7 条 vmalert 规则+Grafana 29 面板+6 row；指标口径纪律（token 不估算/封闭枚举/预创建零值）全仓最高 |
| consent 授权页 | ❌ 前端在船后端无端点 | /api/auth/consent 不存在，approve/deny 无 catch 静默失败 |

**精确口径数字（全部亲自计数）**：MCP 工具 33=24+9；执行动作 13；CLI 21 模块 96 子命令；HTML 入口 17；导航 12 可见+3 隐藏；vmalert 规则 7=K8s 3+Mutong 4（架构文档写 4+3，分组失真）；Grafana 35=29 面板+6 row；AutoMigrate 22 模型（14+8）；Kafka 客户端 4。

---

## 3. 架构评估

### 3.1 优点（核实属实）

- **分层与依赖方向干净**：controllers→services→interfaces，config 为唯一反向装配点，models 纯数据，pkg 无业务依赖；无循环依赖。interfaces 契约层使 mock 测试成为可能（950 个测试函数的基础）。
- **装配顺序/中间件链/优雅退出与架构文档逐项吻合**（ConfigAsm 12 步中间件、9 步装配全核对）；healthz 先于鉴权链、308 保留 query、resolveViewDir 候选校验均有专项测试。
- **执行闭环的纵深防御**是架构上最有价值的部分：提案/审批/执行/验证/回滚五层 + 周期生命周期（StartsAt 划界去重、resolved 作废、cycleMu 串行、ReserveApproval 跨副本原子占位），LLM 输出永不构成执行授权（auto_fixable 代码强制 false + risk 归一化 + 白名单）。
- **降级哲学一致**：诊断三级回退、enrich 2s 超时降级、检索单路失败不阻断、rerank 失败退化——「数据源故障不阻塞主流程」贯彻到位。

### 3.2 结构性债务

| 问题 | 证据 | 影响 |
| --- | --- | --- |
| God file/function | config.go 1,703 行 12 职责（4 个 Kafka 客户端构造 80% 重复）；initializeGin 单函数 ~550 行；diagnosis_controller 1,377 行；retrospective_service 1,613 行 | 前次 CODE-02/06 遗留未动；接缝缺陷的温床 |
| 单副本硬约束 | 活跃告警集/抑制去重集/stakeholder 窗口/webhook 重放缓存四者全进程内存 | 多副本 HA 不可行（TODO 自认）；重放防护跨副本失效 |
| Nebula 启动硬依赖 | host 缺失→连接 ":9669" 失败→os.Exit(1)；文档「只记 Error」失真 | 错误信息误导（看不出根因是 host 缺失） |
| PG 降级承诺断裂 | SeedClients(nil) panic（实证） | 文档承诺的「PG 缺失降级内存启动」不可达 |
| 多集群三套语义 | 采集=第一个成功连接（config.go:397-401）；操作=map 随机一项（main.go:783/872/998）；缓存键无 cluster | 多集群下可能采 A 集群、操作 B 集群；CollectAllClusters 死代码 |
| 双重 JSON 编码存储契约 | resource_define 写入再 Marshal，读取必须 Unquote | 脆弱但已文档化；本次 Secret 泄漏正是某读出口忘记该契约 |
| 接口抽象漏底 | Logger 泄漏 zap.Field、GraphDB 绑死 Nebula 类型 | 前次 CODE-07 遗留；换图库成本高 |
| 事件留存窗口 | Events 边 TTL 24h（schema.ngql:161） | 已删除 Pod 取证的历史事件窗口仅 24h |

### 3.3 数据流可靠性

- **生产端无重试**（seedToKafka Publish 失败仅日志，靠 30min resync 兜底）——架构文档「失败重试 maxRetries/backoff」失真，重试实在消费端。
- 消费端重试+指数退避+DLQ（失败不 commit）真实且有测试；但 **worker panic 后永久减员**（P1-9）与 bizPublishChan 满即丢（缓冲 500）是两处静默可靠性缺口。
- Updated 事件 BigCache miss 直接丢弃（TTL 40min 跨窗更新丢失）；乱序防御（Added 复活守卫/Deleted 重放守卫）设计正确但**零测试**。

---

## 4. 设计取舍评析

| 取舍 | 得 | 失 | 评析 |
| --- | --- | --- | --- |
| **AI Native 交互**（Web 只看+聊，写操作全走 API/CLI/Agent） | 与 2026 agentic ops 趋势同向；掩盖前端短板；API-first 使 CLI/Agent/MCP 三消费方共享契约 | 前端出现假开关/死页面/consent 死流程；CLI 质量债集中爆发（3 个 P1） | 方向正确，但「把交互交给 CLI/Agent」的前提是这两者质量过硬——当前恰恰是接缝最弱处。evolution.md 对此取舍的自我披露诚实 |
| **提议-审批 + LLM 不可越权** | 安全边界清晰：白名单仅 restart_pod、提案组永不自动执行、LLM 自报 risk/confidence 不授权 | 自动化上限低于商业竞品（Datadog/Dynatrace 已走向自主修复）；PDB 回落硬删击穿唯一自动动作的安全前提 | 对个人/小团队项目是**正确的保守**；与业界「autonomous remediation + guardrails」趋势相比，guardrails 扎实而 autonomy 克制。修复 PDB 回落后该取舍自洽 |
| **规则快路径 + LLM 深度 + 三级回退** | 成本/时延优化；ImagePull 直判 0.9 跳过 LLM 有实战依据 | 置信度公式自反馈（同源派生告警推分过阈值）；饱和时带空上下文烧 LLM | 混合诊断是业界共识（k8sgpt analyzer+LLM 同构）；公式校准是已知债（TODO 自认），需独立证据源 |
| **NebulaGraph 图库** | 拓扑/因果链/业务归属的图查询表达力；40+ 边类型建模认真 | 上游 2.5 年无 release（v3.8.0=2024-05）、710 open issues；双重编码契约脆弱；内存超限史（-3600） | **生态风险已成实质**：Apache AGE 持续发版（2026 三个 rc）、PG 原生可复用现有 PG 运维。换库评估触发条件已满足（与既有治理结论一致）；短期先修 Secret 写入侧截除与读出口契约 |
| **Eino（字节）Agent 框架** | ReAct/流式/工具适配开箱即用；TokenTracking 口径纪律好 | ADK 双发全量+增量事件的坑需消费端去重；间接引入个人 fork go-openai；版本 0.8.13 落后（dependabot 0.9.23 挂着） | 可接受；fork 依赖是供应链 noted risk |
| **单体 + 六外部依赖**（PG/Nebula/Kafka/Redis/ES/Prom） | 部署一键 compose；个人可维护 | 依赖矩阵大、两份 compose/Dockerfile 漂移、ES/OTel 默认未接通 | 最小启动只需 Nebula+Kafka 的设计合理；但「可选依赖」的降级路径必须真测（PG-less 崩溃即反例） |
| **前端 ESM 无 SFC + h() 渲染** | XSS 面天然小（文本节点自动转义，本次全前端零 XSS）；无构建框架锁定 | 2,000+ 行单文件、样式样板重复、响应式陷阱（流式渲染 P1 正是裸对象绕过 Proxy） | 取舍自洽；但 Vue 响应式语义是该模式的必修题，本次 P1 说明没修 |
| **测试策略：契约测试 + 反例文化** | CLI 三层契约（AST 解析真实路由）、抑制语义/门禁矩阵/插件逃逸 7 连等反例密度高 | **所有 P1 都活在零测试的接缝上**：模板契约/YAML 遮蔽/flag 绑定/WS 协议/脱敏编码/属主组合 | 单点测试文化优秀，**集成验证缺失**是本次评估最重要的方法论结论：绿灯测试 ≠ 系统可用 |

---

## 5. 实现质量

### 5.1 覆盖率分布（全仓 -coverpkg 口径）

| 目录 | 覆盖率 | 目录 | 覆盖率 |
| --- | --- | --- | --- |
| controllers/oauth2 | 90.2% | services/alert | 47.2% |
| services/terminal | 76.4% | services/diagnosis | 42.9% |
| pkg | 72.5% | cmd(root) | 40.4% |
| services/auth | 69.2% | services/retrospective | 36.8% |
| controllers(root) | 61.8% | services/prometheus | 36.3% |
| services/executor | 55.0% | services(root) | 30.1% |
| cmd/mutongctl | 54.4% | config | 18.9% |
| services/inspection | 13.2% | **services/mcp** | **8.3%** |
| services/logsearch / search / trace / prompt / mergebizapp / resetadmin | **0%** | | |

零覆盖文件 43/275，最大者：alert/notifier.go（233 语句，通知渠道全裸）、diagnosis/redis_storage.go（146）、logsearch/es_query.go（139）、query_builder.go（121，整文件死代码）、mcp/search_tools.go（84）、inspection/rules/cert_expiry.go（60）。**MCP 是 LLM 的工具基座，8.3% 覆盖与其地位严重不匹配**（server.go 1,877 行仅 graph_tools/workload_tools/exec_tools 有薄测试）。

### 5.2 错误处理与并发

- **优点**：降级哲学一致；auth 层 fail-closed 纪律好（限流 Redis 不可达 503、casbin 空身份 403 不分模式、设备流孤儿授权不发 token）；锁使用大体正确（suppressor 双锁/SessionGuard/审批互斥/seenSigs 全持锁）。
- **静默面过大**：生产端丢消息/biz 通道丢弃/worker 减员/向量写入失败/巡检报告落库失败/PG 清理三连删——全部仅日志或无日志，**无指标**。与 diagnosis 侧「失败必计数」的口径不一致。
- **err.Error() 直传客户端残留 6 控制器**（inspection/retrospective/business_topology/k8sresource/trace/log）——SEC-17 整改漏网，对照组 monitoring/metrics/alert 已改且有防泄漏测试。
- **并发例外**：casbin currentMode 无锁读写（data race）；stopCh double-close 竞态；GetVectorRetriever 懒初始化无锁；evict(active→index) vs causal(index→active) 潜在 AB-BA 锁序。

### 5.3 死代码/死配置清单（本次核实）

QueryBuilder 整文件 236 行（架构文档声称的读路径构建器，实际零调用）、eino_agent.RunStream（行为分叉的退化版）、executor.getActionConf、diagnosis_controller 6 处 nolint:unused、RedisStorage.UpdateLastActive、BuildSafeQuery（带注入隐患）、CollectAllClusters、collector.Test()（误接即对生产 Pod 打标签）、k8s-icons.js 70 行、ViewAuthGuard+双白名单、root 层 -o/--no-color、--log-level、deadLetterTopic 配置、config.auth example access_token_lifespan、MUTONG_API_KEY 注释（已删但 TODO 未更新）、mcp_topology_cache_* 死指标、PrometheusCache.Clear。

### 5.4 测试反例覆盖盘点（用户重点）

**真实存在的高质量反例**（各切片报告逐一核实）：webhook 签名链全要素（含换时间戳重用旧签名、1MB+1 超限、恰好 1MB 放行、reason 不双计）；属主矩阵 7 例+无属主历史会话拒绝；插件逃逸 7 连（symlink/穿越/非可执行/目录缺失 fail-closed/命令替换不解释+marker 断言）；执行门禁五类拒绝+人工审批放行+裸 Pod 拒删+容器名不匹配零变更+generation 两侧；验证回滚（健康兄弟不掩盖未就绪替身/重启增长阻断/knownGood 不健康不写）；抑制语义（兄弟 Pod 不互压/跨 ns 不误压/长燃持续抑制/空变量展开不误命中/因果 severity 守卫正反例）；token 口径（无 usage 不记/错误后已到 usage 仍记/三流式入口）；CLI confirm 门禁零请求断言；前端 safeRedirect 逐攻击向量/status 全离线降级。

**系统性缺口——每个 P1 恰好都在零测试路径上**：

| P1 | 缺失的反例 |
| --- | --- |
| Secret 泄漏 | 脱敏测试只喂单层 JSON，未喂真实存储形态（双重编码） |
| 指标模板断裂 | profile→QueryMetric 渲染集成测试（默认 mapping 有测试且断言无 MISSING，恰好证明作者知道风险但没测 profile 路径） |
| closeChat/by-alert | 属主测试只覆盖 deleteSession/getSession，两个遗留端点零测试 |
| CLI flag 断链 | 无任何「--server 真正改变请求目标」断言 |
| CLI terminal | terminalRun 零测试（discover 有测试） |
| PG-less 崩溃 | initialize_gin_test 用 sqlite 非 nil DB |
| EndpointSlice/worker | 无 owner 用例零测试；乱序防御零测试 |
| 复盘覆盖人工修正 | Generate→Update→再 Generate 路径零测试 |
| 维度失配 | 1536 维写入 vector(1024) 零测试 |
| YAML 遮蔽 | 同名 skip 语义有测试，随包 6 对规则加载后实际生效版本零测试 |
| SAT 403 | Bearer 中间件单测放行 SAT，无 SAT+Casbin 组合用例 |
| 重放大小写 | 全部用规范小写签名，无非规范大小写载荷 |
| 限流语义 | 只测 2 token/20ms 手工参数，未测默认 (100,1s) |

**结论**：测试文化在「单点反例」上优秀，在「跨文件契约」上系统性缺位。修复建议不是「加更多单测」，而是**为每条跨文件契约补一个集成断言**（存储形态→脱敏、模板→渲染、flag→请求目标、规则加载→生效版本、WS 客户端→服务端帧协议）。

---

## 6. 安全评估

### 6.1 已验证属实的安全控制（抽样核对代码+测试）

默认拒绝鉴权（白名单逐项一致）；四身份来源（PAT/SAT 哈希查库+active 复核+只读 scope 拒写、OIDC、OAuth2 introspect、HMAC 会话+SessionGuard 30s）；无 UUID cookie 回退（有反例测试）；Argon2id(64MB/t3/p4)+常量时间比较；登录限流 fail-closed 503；初始管理员不重置密码；webhook HMAC 时间戳绑定+±300s+1MB 413+未配 secret 默认拒；external token 常量时间或 IP 白名单否则拒；PKCE 强制 S256；authorize 匿名 POST 401+scope 白名单显式授予；refresh 家族撤销真实生效；设备流 RFC8628 全要素（issuer 不取 Origin/批准绑定中间件身份/原子单次消费/1 天 PAT）；审批跨副本原子占位；执行门禁三层（白名单+配置 risk+阈值）；终端系统 ns 拒绝+白名单+审计；插件门禁四要素（不经 shell/字面切分/symlink 双侧解析/目录缺失 fail-closed）；CORS 默认拒+`*` 忽略；可信代理默认回环；/metrics 默认鉴权；Swagger 默认关；容器非 root+镜像仅 example 配置；前端凭据单轨 HttpOnly cookie+DOMPurify+safeRedirect；nGQL 读路径 sanitizer 集中（85.3% 覆盖）。

### 6.2 残留风险（分级）

**P1（安全相关）**：

| # | 风险 | 证据 | 前置条件 |
| --- | --- | --- | --- |
| S1 | Secret data/stringData 经 resource-define 端点泄漏（脱敏 fail-open） | getResource.go:807+813-819；overlay 单测实证 | 任何 read 角色（viewer）认证 |
| S2 | closeChat 无属主校验删任意会话 | diagnosis_controller.go:390-396 | 任何登录用户+会话 ID（可经 S3 获得） |
| S3 | getSessionByAlert 无属主校验读他人会话全部消息 | diagnosis_controller.go:299-322 | viewer 可从告警列表拿 fingerprint |
| S4 | PG 后端过期计划仍可审批执行（CancelPendingPlans 精确匹配漏掉 Execute 拒绝消息行；内存后端全作废） | pg_store.go:334-347 vs executor.go:139-158 | PG 部署+告警恢复后残留行 |
| S5 | SAT 默认 enforce 恒 403（功能不可用，非提权） | auth_middleware.go:127-135 | 默认配置 |

**P2（安全相关）**：webhook 重放大小写变体绕过（webhook_verifier.go:131 vs :137，父证实）；限流语义差 100 倍（突发 100+持续 1/s，父证实）；MCP debug 端点 query_metric_timeseries 任何登录用户可调任意 PromQL（HTTP 同功能限 admin，口径不一致）；/api/v1/users 硬编码 ID=1 泄漏 admin 资料给 viewer；refresh cookie Secure 不认 X-Forwarded-Proto；introspect 空口令 Basic 旁路（SeedClients bcrypt("")+fosite 不豁免 public 客户端，**fosite 源码级判定，未运行时复现**）；nGQL INSERT 8 值裸拼（kind 为 CRD 可控注入面，前置=集群 CRD 创建权限）；casbin currentMode data race；token.go rand.Read 错误忽略；sessionID rand 失败回退时间戳；eviction 失败回落硬 Delete 绕过 PDB；err.Error() 直传 6 控制器。

**P3（安全相关）**：Secret 名称可被 LLM 枚举；Secret 明文入图存储（data-at-rest，建议写入侧截除）；设备流 scope 不校验白名单（批准页展示为补偿）；device_codes 永无清理；用户名锁定键大小写不归一；重放缓存进程内存（单副本）；公开仓库含内网 IP（deploy/logging 5 文件入库）；sawmill v0.1.0（0★）供应链单点；nebula-go/websocket pseudo-version、个人 fork go-openai 间接依赖。

### 6.3 安全文化评价

SECURITY.md 诚实列出已知限制、CHANGELOG 安全修复可追溯、整改有专项反例测试——**安全文化好于多数同规模项目**。但存在清晰的**「同批整改漏网」模式**：SEC-17（错误文案）漏 6 控制器、属主校验漏 2 端点、SEC-03（PromQL）漏 MCP 通道、UUID 回退删了但 SAT uuid 没补。建议整改以「语义面」为单位收口（同一语义的所有出口逐一清点），而非按发现逐点修。

---

## 7. 工程与发布

| 项 | 现状 | 评价 |
| --- | --- | --- |
| CI | 6 job（lint/test/build/govulncheck/frontend/docker），最小权限+concurrency 取消；**HEAD 红**（Lint+Govulncheck） | 骨架好；红灯未修即推送是流程缺口 |
| 发布 | release.yml 完整（3 平台二进制+前端捆绑+checksums+多架构镜像+gh release）；**tag 未推送、从未触发、ghcr 404** | ROADMAP「已发布」失真；前次 ENG-01 仍未闭环 |
| 依赖更新 | dependabot 覆盖 gomod/actions/npm；10 个 PR 积压（gin 已手动升 1.12 但 PR 未关；otel 1.47 修复版未升） | 可达漏洞 GO-2026-6974 挂红即后果 |
| 迁移 | 全靠 GORM AutoMigrate，无版本化/回滚（前次 ENG-04 未动）；vector(1024) 硬编码无维度校验 | 生产化缺口 |
| 构建 | Justfile 死配方 2（README 已如实标注）；build 用 -mod=mod 与「不改写 go.mod」注释矛盾；gofmt 20 文件未格式化；本地 golangci-lint go1.26 构建无法分析 1.27 | 工具链滞后 |
| 部署资产 | 两份 Dockerfile（根缺 mutongctl）/两份 compose（pg16 vs 15、redpanda 版本漂移、redis 可选但登录限流 fail-closed）；schema.ngql 4 处 DDL 无 IF NOT EXISTS（重跑报错）；fluent-bit 钉死单节点 | 漂移与幂等缺口 |
| 自身监控 | **亮点**：P0-P3 指标（封闭枚举/预创建零值/token 不估算）+vmalert 7 规则+Grafana 29 面板+事故驱动修复（58.9 万审计行→周期去重、9.94s count→72ms） | 运维成熟度高于代码平均 |
| 冒烟 | smoke_test.sh 547 行动态发现+签名+401 反例，质量高；但抑制场景只断言端点 200 未断言抑制生效 | 需活服务，未入 CI |

---

## 8. 文档与知识管理

### 8.1 优点

- **PROJECT_ARCHITECTURE.md 口径准确度高**：本次逐条核实装配 9 步/中间件 12 步/默认值表 10 项/白名单/执行门禁/验证语义/三态取证/指标口径绝大多数属实——是维护过的文档。
- **CHANGELOG 诚实**：如实记录自身事故（58.9 万审计行、向量五层断链从未命中、假 smoke 测试删除、假表格输出），事故注释密度高，防腐价值大。
- **TODO/SECURITY 透明**：已知缺口（审计不落库/单副本/多集群）如实标注，不粉饰。
- evolution.md 的取舍自我披露（前端短板→AI Native）诚实且有洞察。

### 8.2 文档失真清单（本次核实，以代码为准）

| # | 位置 | 声明 | 代码事实 |
| --- | --- | --- | --- |
| D1 | README:159 / evolution:43 | MCP 29=22+7 | **33=24+9**（架构文档正确） |
| D2 | README 功能特性/拓扑 | 三引擎 G6/force-graph/d3 | 拓扑页仅 force-graph+d3-force；G6 只在复盘因果图 |
| D3 | README:123 | 时间线含 MTTD 延迟标注 | MTTD 恒 "<1s" 占位（Timeline[0]=StartsAt） |
| D4 | README:23/124 | 因果链 DAG 推断 | 两层平铺启发式，扁平 Links，无 DAG 算法 |
| D5 | ROADMAP:15 | 链路追踪 [x] 完成 | 协议错配+默认关闭+菜单隐藏 |
| D6 | ROADMAP:3 | v0.1.0 已发布 ghcr | 远端无 tag/release/镜像 |
| D7 | TODO:52 | 多集群取「最后一个」 | 四处 for...break 取 map 随机一项；采集取第一个成功连接 |
| D8 | 架构文档 §7 | Nebula host 缺失「记 Error」 | 实际阻断启动（os.Exit(1)） |
| D9 | 架构文档 §7 | PG 缺失降级内存启动 | SeedClients(nil) panic，起不来 |
| D10 | 架构文档 §4.1 | seedToKafka 失败重试 | 生产端无重试，重试在消费端 |
| D11 | 架构文档 §2/§4.3 | 读路径走 query_builder | QueryBuilder 整文件死代码 |
| D12 | 架构文档 §4.1 | vmalert K8s 4+Mutong 3 | 实为 K8s 3+Mutong 4 |
| D13 | 架构文档 §5.1 | diagnosis.yaml 顶层含 inspection | 已移除，仅 inspection.yaml 有 |
| D14 | README 前端页面 | 诊断对话分层超时 300/15/60 | TTFT/空闲均置 0 禁用，仅总 300s |
| D15 | README/CLI 手册 | CLI 流式输出/分层超时 | CLI 聚合后一次性打印，单一 5min 硬超时 |
| D16 | TODO:269 | requireAdminKey 注释仍称 MUTONG_API_KEY | 注释已删，全仓零引用 |
| D17 | 架构文档 §4.2 | /api/v1/users 返回当前用户 | 硬编码 GetUserByID(1) |
| D18 | config.auth example | access_token_lifespan: 15m | 死配置；真实签发 1h（fosite），DB 会话行 15min（第三处不一致） |
| D19 | diagnosis example | embedding text-embedding-3-small | 1536 维 vs 列 vector(1024)，默认模板必断 |
| D20 | TODO:240 | 无测试模块清单 | 漏 services/search（同 0 测试） |
| D21 | execToolDefs 描述 | 安全组「由自动模式与审批决定」 | 实际一律只提案（代码比文档更强） |
| D22 | useTheme/theme 注释 | 跨标签页 storage 同步 | 无 storage 监听，仅刷新时收敛 |

**机制评价**：.agents/AGENTS.md 有文档维护规则且架构文档执行良好，但 README/ROADMAP 的「功能卖点层」失真集中——**卖点文案没有随代码复核**。建议：README 功能声明逐条挂 file:line 锚点（架构文档已是此风格），发布前跑一次「文档口径核对」。

---

## 9. 业界趋势与竞品定位

### 9.1 开源 AI SRE 格局（2026-12 核实）

| 项目 | Star | 定位 | 与 mutong 对比 |
| --- | --- | --- | --- |
| k8sgpt | 8,374 | 固定 analyzer+LLM 解释，CLI/operator | mutong 的图拓扑+抑制+执行闭环是其没有的；k8sgpt 无写操作 |
| HolmesGPT | 4,085 | CNCF Sandbox，调查型 Agent，只读设计+可选修复 toolset | 同为「调查+提案」哲学；Holmes 多栈（VM/云/SaaS），mutong 专注 K8s+业务拓扑 |
| kagent | 4,666 | CNCF Sandbox（2025-05），CRD 原生 Agent 框架+MCP 原生（kmcp）+A2A | 框架非产品；mutong 是开箱产品。kagent 的 CRD 化/声明式 Agent 管理是 mutong 可借鉴方向 |
| Robusta | 3,144 | 告警 enrichment+自动修复；**2026-10-28 被 Freshworks 收购**（官方公告） | 商业化退出独立赛道；mutong 的抑制/富化与其同构 |

### 9.2 商业与国内市场

- **Datadog Bits AI**：Bits Investigation GA + **Bits Autonomous Operations GA**（2026-12 初）——检测→调查→修复全自主+AI Control Plane；自研 Scout 模型。
- **Dynatrace SRE Agent GA**：自主调查分诊；**New Relic SRE Agent**（2026-02-24 发布）。
- 国内：爱分析《2026 运维 Agent 市场分析及厂商评估》（擎创等）定义运维 Agent 任务链「异常发现→影响分析→故障定位→处置建议→操作执行→结果验证→经验沉淀」——**与 mutong 闭环逐字对应**，说明产品方向与市场定义吻合。

**趋势判断**：(1) MCP 成为工具接入事实标准（kagent/k8sgpt/Holmes 均支持）——mutong 33 工具 MCP 服务器方向正确；(2) 商业走向「自主修复+护栏」，mutong 的「提议-审批」更保守，是差异化也是功能差距；(3) 知识沉淀/复盘闭环是 mutong 相对开源单点工具的独特组合；(4) CRD 化/声明式 Agent 管理是下一波工程形态。

### 9.3 图库生态风险

Nebula 最后 release v3.8.0（2024-05-17），2.5 年无发版、710 open issues、pushed 2026-09-08；Apache AGE 2026 持续发版（PG15/17/18 v1.7-1.8 rc）、pushed 2026-11-23。**换库评估触发条件已满足**（与既有治理结论 AGE 首选一致）；mutong 的 GraphDB 接口绑死 Nebula 类型是迁移主要成本。短期缓解：Secret 写入侧截除、读出口契约统一、清理任务幂等修复。

### 9.4 定位结论

mutong 不是商业 AIOps 的竞品，而是**「小团队/个人集群的图基 K8s 自愈闭环」**。在开源生态中，「资源图+业务归属+因果抑制+提议审批执行+复盘知识」的组合是稀缺的（k8sgpt 无执行、Holmes 只读、kagent 是框架）。差距在 TODO 已自认：成本（OpenCost）/安全合规（Kubescape）/SLO/ML 异常检测/变更关联/Runbook 引擎。**建议优先级：先修接缝 P1 保住「闭环真实可用」的差异化，再谈功能扩张**——当前指标/巡检/追踪/CLI 终端的断裂恰恰侵蚀核心卖点。

---

## 10. 社区与可持续性

- **社区实态**：5★/1fork/1watcher，10 个 issue 全 dependabot，无外部贡献者；Gitee 主仓+GitHub 镜像；module path 仍 gitee（迁移暂缓）。贡献基础设施齐全（CONTRIBUTING/PR 模板/COC/SECURITY 响应承诺）但无社区活动。
- **bus factor = 1**。138 提交/6 个月、40.6% fix 占比、月度爆发式节奏（6月46/10月1/12月28）——典型「AI 辅助高速迭代+审计整改周期」模式。质量高度依赖定期深度审计（本次与前次即该机制），**建议把「接缝集成测试」固化为 CI 门禁**，降低对人工审计周期的依赖。
- 许可 MIT 清晰；依赖许可无 GPL 污染（fosite Apache/BSD 系、nebula Apache-2.0、eino Apache-2.0）。
- 工作区卫生较前次改善：artifacts/kubeconfig、{{output_dir}}、私人文档已清；170MB 二进制仍在磁盘（未入库）。

---

## 11. 与前次评估（2026-11-12）对比

| 前次问题 | 本次复核 |
| --- | --- |
| FUNC-01/02/03（装配遮蔽/nil panic/假数据仪表盘） | **已修且有回归测试**（initialize_gin_test/main_test/stats 不吞错） |
| SEC-01/02/05（webhook 重放/PAT 绕过/body 上限） | **已修**（时间戳绑定签名+active 复核+MaxBytesReader，测试在案）；但重放防护新增大小写变体绕过（P2） |
| TEST-01/02/04（陈旧测试/失效冒烟/假测试） | **已修**（冒烟重写对齐、4 个假 smoke 删除、UUID 断言改反例） |
| ENG-01（发布链路） | **仍未闭环**：workflow 建好但 tag 未推送、从未发布 |
| ENG-04（版本化迁移） | 未动 |
| CODE-02/06（god file/重复） | 未动（config.go 反而增至 1,703 行） |
| REPO-01/04（kubeconfig/私人文档） | **已清** |
| DOC 系列 | 架构文档大幅改善（本次核实绝大多数属实）；README 卖点层失真仍在（§8.2） |

**新增发现的性质变化**：前次以「单点缺陷」为主（nil panic、假数据、必失败脚本）；本次以「集成接缝」为主（模板契约、规则遮蔽、flag 断链、协议错配、编码契约）。说明**单点整改有效，但缺集成验证**——27 天里新增的功能（CLI 契约整改、监控 P1-P3、三态取证、向量链路）质量不错，而更早的接缝（profile 模板、YAML 遮蔽、CLI terminal）一直没人测到。

**评分口径说明**：前次 5 维度 6.5 分基于 5 切片审计；本次 9 维度 6.1 分基于 16 切片全读+实证，发现密度更高。分数下降主要反映**审计深度**而非项目退化；同口径下项目在安全整改、自身监控、文档准确性上实质进步，被新暴露的接缝缺陷抵消。

---

## 12. 风险清单与整改建议

### P1（17 项，建议本周期修）

| # | 问题 | 证据 | 修复建议 |
| --- | --- | --- | --- |
| 1 | Secret resource-define 泄漏 | getResource.go:807（实证） | redact 前先 Unquote（或 fail-closed）；写入侧截除 Secret data；补双重编码脱敏测试 |
| 2 | closeChat 越权删 | diagnosis_controller.go:390-396 | 复用 deleteSession 属主模式 |
| 3 | by-alert 越权读 | diagnosis_controller.go:299-322 | 补属主校验（或 admin 限定） |
| 4 | profile 指标模板全坏 | main.go:1214 vs query_service.go:476（实证） | 统一模板契约（位置参数或 %s 二选一）+profile→渲染集成测试 |
| 5 | CLI --server/--token 无效 | root.go init 指针拷贝（亲读） | 模块 RunE 时取全局 factory，或 Factory 持 **Client 指针 |
| 6 | CLI login -s 无效 | login.go:57-64（亲读） | 绑定 ServerURL flag |
| 7 | CLI terminal 协议错配 | ws.go:101-110（亲读） | ReadMessage/WriteMessage 帧协议+单写者；补端到端测试 |
| 8 | PG-less 启动 panic | main.go:750 SeedClients(nil)（实证） | nil 判断跳过 seed；补降级启动测试 |
| 9 | EndpointSlice panic+worker 减员 | relationships.go:1382 / kafka.go:124-132（亲读） | len 守卫；worker recover 后重启+减员指标 |
| 10 | 复盘覆盖人工修正 | retrospective_service.go:285/652-674 | generate 时检测已有人工 Final→合并/跳过；补覆盖路径测试 |
| 11 | embedding 维度失配静默断 | fault_report_vector.go:16 vs example:20 | 维度配置化+启动校验；模板改 text-embedding-v4；失配 fail-fast |
| 12 | 巡检 YAML 遮蔽 Go 规则 | config.go:1421-1432 + 6 对同名 | 解除遮蔽（改名/删 YAML）；monitoring_blindspot 方向修正；cert_expiry 解析 PEM notAfter |
| 13 | 无界重复诊断 | auto_diagnosis.go:217（无冷却/无缓存复用/无并发上限） | 诊断前查 15min 缓存或 per-fp 冷却+信号量；量化护栏 |
| 14 | SAT enforce 恒 403 | auth_middleware.go:127-135 | SAT 合成稳定 sub 纳入 Casbin；补组合测试 |
| 15 | OTel trace 协议错配 | otel_query.go:42/95/168 | 接 Jaeger/Tempo Query 后端或摘除功能与 ROADMAP 勾选 |
| 16 | PG 过期计划仍可审批 | pg_store.go:334-347 | 与内存实现统一 isPendingAudit 口径；审批前查告警状态 |
| 17 | CI 红+发布未闭环 | run 47843999079 | gofmt+unused 清理+otel 升 1.47+G703 处置；推 tag 走一次真实发布 |

### P2（摘要，建议下周期）

webhook 重放大写绕过（归一化签名键）；限流语义修正（refill=maxTokens/window）；MCP timeseries 权限与 HTTP 对齐；/users 返回当前用户；refresh cookie 复用 cookieSecure；introspect 空 Basic 旁路（种子客户端不设空哈希或 introspect 要求机密客户端）；eviction 失败自动模式禁回落；nGQL INSERT 全参数化（kind 攻击面）；casbin currentMode 加锁；token/sessionID rand 错误 fail-closed；stopCh sync.Once；external 路径 nil 防御+RecordNotified 口径；双重通知互斥；decision_records/inhibition_records 清理；BLS MarkCommit 移到 flush 后；多集群 clusterName 统一注入+消息 Cluster 字段消费+缓存键加 cluster；ServerConfig 补 yaml tag；DeadLetterTopic 接线或删除；validate() missing 上抛；集群连接失败不注册/Enable 消费；err.Error() 6 控制器收口；consent 死流程摘除或补后端；api.js 补 401/超时语义；前端流式渲染取回 Proxy；retrospective-history 分页 totalPages() 修正；logs 级别过滤接真；trace 瀑布几何修正；clusters 假开关摘除；QueryRange URL 编码；SearchKnowledge 吞错；chatContext 超时/文案；updateRule 显式结构体绑定；stats sync 503；PG last_active_at 更新+清理语义；会话 Delete/Get 复活窗口；Redis by-alert 排序；拓扑快照 Error 渲染；collector 饱和护栏。

### P3（摘要）

死代码/死配置清单（§5.3）清理；schema.ngql 幂等；两份 compose/Dockerfile 收敛；fluent-bit 全节点；device_codes 清理；introspect RFC7662 语义；用户名锁定归一化；内网 IP 出库；sawmill 换 lumberjack 评估；前端 P3 清单（tooltip 泄漏/原型键/id 碰撞/遗留页/硬编码色/登出兜底/DataTable 省略号）；CLI P3 清单（-vv 虚假/退出码子串劫持/短 token 掩码/10MB 边界/DoStream 401 口径）；文档失真 22 条修正（§8.2）。

---

## 13. 评分

| 维度 | 权重 | 得分 | 依据 |
| --- | --- | --- | --- |
| 功能完整性 | 20% | 5.5 | 核心闭环可用，但指标/追踪/CLI 终端/巡检核心规则断裂，多处假功能 |
| 架构 | 15% | 7.0 | 分层/依赖方向/执行闭环纵深优秀；单副本/多集群/god file 债 |
| 安全 | 15% | 6.5 | 控制体系与安全文化强；Secret 泄漏+越权×2+口径缺口 |
| 实现质量 | 10% | 6.0 | 降级哲学/锁纪律好；静默面大、死代码多、接缝断裂 |
| 测试工程 | 10% | 6.5 | 950 测试/反例文化/契约测试亮点；42.1% 覆盖、接缝零测试 |
| 文档与知识 | 10% | 7.0 | 架构文档/CHANGELOG 诚实高质量；README 卖点层 22 条失真 |
| 工程发布 | 10% | 5.0 | CI 红、发布从未执行、迁移无版本化；自身监控加分 |
| 社区可持续 | 5% | 2.0 | 5★、bus factor 1、无外部贡献 |
| 趋势契合 | 5% | 8.0 | 闭环与运维 Agent 市场定义逐字吻合；MCP/提议审批方向正确 |
| **加权总分** | | **6.1 / 10** | |

**判断**：把 §12 的 17 项 P1 修掉（多数是行级修复+一个集成测试），项目可到 **7.5+**；再补发布闭环与多用户权限语义，才谈得上生产级。当前最大的杠杆不是新功能，是**给每条跨文件契约补一个集成断言**。

---

## 14. 边界与未验证项（诚实清单）

1. **tf001 运行时未实测**（远程只读边界）：指标断裂/Secret 泄漏/限流语义为代码+单测级实证，未在活服务复现；MUTONG_METRICS_PUBLIC 实际设置未知。
2. **LLM 诊断效果未评估**：根因准确率/召回率需真实故障注入实验，本次只评工程链路。
3. **性能/负载未测**：大集群图查询、告警风暴吞吐、Nebula 内存行为未压测（历史 -3600 事故来自既有记忆）。
4. **nGQL kind 注入未对实库验证**：攻击面为代码级判定（前置=CRD 创建权限）。
5. **introspect 空 Basic 旁路**：fosite v0.49.0 源码级判定，未运行时复现（置信度中高）。
6. **前端未浏览器目视验证**：结论来自逐行读码+vitest；流式渲染缺陷经最小复现验证机理。
7. **本地 golangci-lint 版本滞后**（go1.26 构建）：lint 结论以 CI 日志为准。
8. **Gitee 主仓状态未查**（GitHub 镜像为准）；code-city/artifacts 副产物未逐行审计。
9. 子代理报告中的跨切片引用均经父进程抽验或双切片互证；单一来源且未抽验的条目已在正文标注。

---

## 附录 A：16 切片全读覆盖清单

| 切片 | 范围 | 行数 | 状态 |
| --- | --- | --- | --- |
| DiagCore | diagnosis 引擎/拓扑/图读/Eino 30 文件 | 7,320 | 全读 |
| DiagLLM | diagnosis LLM/会话/存储/检索/指标 13 文件 | 5,173 | 全读 |
| AlertPipe | services/alert 30 文件 | 7,979 | 全读 |
| ExecMcp | executor+mcp 33 文件 | 8,725 | 全读（+Secret 补充裁定） |
| CtrlAuth | controllers 认证/security/oauth2 32 文件 | ~5,355 | 全读 |
| CtrlBiz | controllers 业务 31+11 文件 | ~6,275 | 全读 |
| AuthInsp | auth/inspection/terminal/audit/models/interfaces/pkg 51 文件 | 7,748 | 全读 |
| TopoWrite | 采集/图写入 14 文件 | 6,801 | 全读 |
| TopoBiz | 业务拓扑/读路径 12 文件 | 4,290 | 全读 |
| ConfigAsm | config+cmd（除 CLI）17 文件 | 5,412 | 全读 |
| CliCore | CLI internal/auth/config/root 42 文件 | 7,094 | 全读 |
| CliCmd | CLI 命令层 100 文件 | 8,721 | 全读 |
| FePages1 | alerts/diagnosis/retrospective | 5,740 | 全读 |
| FePages2 | 其余 11 页面 | 6,629 | 全读 |
| FeShared | 共享层/测试/构建 | ~3,900 | 全读 |
| SvcMisc | retrospective/prometheus/logsearch/trace/search 10 文件 | 4,362 | 全读 |
| 父进程 | 工程资产+文档+实证复核 | — | 全读 |

各切片完整报告（含逐文件覆盖确认与 file:line 证据）存于会话 agent://<切片名>；工作底稿 /tmp/mutong-eval-notes.md。审计全程只读，overlay 验证文件均在 /tmp，未修改仓库任何文件。

## 附录 B：业界数据来源

- HolmesGPT/k8sgpt/kagent/Robusta/Nebula/AGE 指标：gh api repos（2026-12-09 查询）。
- Freshworks 收购 Robusta（2026-10-28）：freshworks.com 官方公告 + robusta.dev 博客。
- kagent CNCF Sandbox（2025-05-22）：cncf.io/projects/kagent。
- Datadog Bits Autonomous Operations GA：datadoghq.com/blog/bits-ai-autonomous-ops（2026-12）。
- Dynatrace SRE Agent GA：dynatrace.com/news/blog（2026-11）。
- 爱分析 2026 运维 Agent 市场定义：cloud.tencent.com/developer/article/2802081（转载）。
- GO-2026-6974：pkg.go.dev/vuln/GO-2026-6974（本地 govulncheck + CI 双复现）。

---

## 15. 补记：同日新 HEAD 复核（ef90e68 / 85e92d4，2026-12-09 15:48-15:49）

评估审计基线为 `5ca5f05`。审计进行期间用户提交了两个新 commit（会话归档去重与真实时间戳 + 诊断工具链补齐），文档同步已按新 HEAD `85e92d4` 执行。对新 HEAD 逐项复核如下（全部经读码/计数核实）：

### 15.1 口径更新（以新 HEAD 为准）

| 口径 | 审计基线（5ca5f05） | 新 HEAD（85e92d4） |
| --- | --- | --- |
| MCP 工具 | 33 = 24 诊断 + 9 执行 | **36 = 25 诊断 + 11 执行**（新增 update_retrospective / scale_workload / rollout_undo_workload；最小无条件 21） |
| 执行动作 | 13 类 | **14 类**（新增 scale_workload；rollout_undo 支持 StatefulSet，DaemonSet 拒绝） |
| 自动诊断门槛 | ResourceType∈{Pod,Node,Deployment} | 扩至 **{Pod,Node,Deployment,StatefulSet,DaemonSet,Service}**；深度排查触发=证据不足 OR 置信度<0.8 |
| Secret 工具面 | inspect_resource 拒绝 Secret | inspect_resource 任意 Kind（**Secret 只返回 keys**）；新增 live list/get 端点，reveal 三重门控+限流+secret_access_audit |
| 复盘修正 | 无修正工具 | update_retrospective 工具 + postmortem_revisions 留痕 + /revisions 端点；generate 默认防重返回旧报告 |
| profiles | metrics/topology/evidence | topology/evidence 死配置已删除，仅 metrics |

### 15.2 已缓解/修复的发现（复核确认）

- **MCP/工具侧 Secret 明文出口**：inspect_resource 对 Secret 只给 keys，live reveal 受控——工具链 Secret 面收敛（N1/N2）。**但 P1-1（HTTP `graph/resource-define` 出口 fail-open）原样仍在**（redactResourceDefineString 与 GetResourceDefine 代码未变，本次重读确认）。
- **P1-10 复盘覆盖人工修正 → 部分缓解**：MCP generate 默认返回旧报告（防重）+ update_retrospective 留痕修正；`regenerate=true` 与服务层 GeneratePostmortem 直接调用仍重置 Final 字段覆盖人工修正。
- **DiagLLM P1-3 关联的归档零值时间戳**：ef90e68 归档增量去重+显式真实时间戳（有单测）；会话内存 LastActive 已在 Get/SendSSE 更新。**PG 行 last_active_at 的持续更新与 30 天清理语义仍需专项验证**（CleanupExpired 仍按该列判定）。
- **前端打字卡顿**：渲染结果缓存 msg.html（有 XSS 不回归测试）。**流式渲染 P1 仍在**：`currentStreamMsg = assistantMsg` 裸对象引用未改，flushTokens 仍绕过 Proxy。
- **指标假回落**：GetDeploymentCPU/MemoryUtilization 假 0 改报错（F1）+ GetPVCMetrics 全链路。**P1-4 profile 模板契约断裂原样仍在**（convertMetricMapping 仍产 `%[1]s`，QueryMetric 仍按 `%s` 计数，本次重读确认）。

### 15.3 复核确认仍存在的 P1（未变）

P1-1 Secret resource-define 泄漏、P1-2/3 closeChat/by-alert 越权、P1-4 指标模板断裂、P1-5/6/7 CLI 三断链（root.go/login.go/ws.go 未被新提交触及）、P1-8 SeedClients(nil)（main.go:753 仍无条件调用）、P1-9 EndpointSlice+worker、P1-11 embedding 维度（vector(1024) 硬编码+模板 1536 未变）、P1-12 巡检 YAML 遮蔽、P1-13 无界重复诊断（auto_diagnosis.go 仍无指纹冷却/缓存复用/并发上限，且门槛扩 kind 后暴露面更大）、P1-14 SAT 403、P1-15 OTel 协议错配、P1-16 PG 作废口径。P1-17：go.mod 未升级 otel（GO-2026-6974 预期仍在），新 HEAD 的 CI 状态未重新查询。

### 15.4 文档同步记录

2026-12-09 按新 HEAD 同步：README 中英（工具 36/动作 14/引擎口径/MTTD/因果链/超时/追踪/CLI 警示/Secret 例外/sawmill）、PROJECT_ARCHITECTURE（基线/vmalert 分组/生产端重试/query_builder/多集群语义/Nebula/PG/Kafka 缺失行为/诊断门槛/MCP 提案语义/profiles/已知缺口表）、TODO（17 项 P1 清单+口径修正）、ROADMAP（发布实态/拆项状态）、evolution（36 工具/提案语义）、SECURITY（Secret 例外/限流语义/重放变体/fail-closed/越权与 SAT 限制）、config.auth/diagnosis 示例（死配置与维度陷阱警示）、mutongctl-usage（缺陷警示/14 动作/5min 超时）、CHANGELOG（同步记录）。代码层缺陷未在本次改动（文档同步任务边界）。

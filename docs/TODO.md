# 重明 (Mutong) 待办事项

> 最后更新：2026-12-09（全面评估同步：新增 17 项 P1 待整改清单；修正多集群/users/MCP 计数等口径失真；详见 [evaluation-report-2026-12-09.md](evaluation-report-2026-12-09.md)）
>
> 版本级计划见 [ROADMAP.md](../ROADMAP.md)，安全修复明细见 [remediation-plan.md](remediation-plan.md)。

---

## 2026-12-09 全面评估发现（待整改）

> 来源：[evaluation-report-2026-12-09.md](evaluation-report-2026-12-09.md)（16 切片全量精读 + 实证复核，基线 `5ca5f05`；同日 `85e92d4`/`ef90e68` 已缓解部分项，复核状态见报告 §15）。17 项 P1：

- [ ] P1-1 Secret resource-define 出口脱敏 fail-open（overlay 单测实证；修复前建议网络策略收敛该端点）
- [ ] P1-2 closeChat 无属主校验，任意登录用户可删他人会话
- [ ] P1-3 getSessionByAlert 无属主校验，可按指纹读他人会话（与 P1-2 构成枚举→读→删组合）
- [ ] P1-4 profile 指标模板契约断裂（`%[1]s` vs `%s` 计数，默认部署资源指标查询静默返回空；go run 实证）
- [ ] P1-5 CLI 全局 `--server`/`--token` flag 无效（init 期指针拷贝）
- [ ] P1-6 CLI `auth login -s` 未绑定（远程设备流登录恒连 localhost）
- [ ] P1-7 CLI terminal 数据平面绕过 WebSocket 帧协议（交互终端 100% 不可用，零测试）
- [ ] P1-8 PG-less 时 `SeedClients(nil)` panic（实证；文档承诺的降级启动不可达）
- [ ] P1-9 EndpointSlice `svc[0]` 越界 panic + 消费 worker recover 后不补充（可逐个杀死 worker 至采集停摆）
- [ ] P1-10 复盘强制重生成覆盖人工修正（85e92d4 后 MCP 默认路径已防重+update_retrospective 留痕；`regenerate=true` 与 API 直接生成仍覆盖）
- [ ] P1-11 embedding 维度失配（模板默认 1536 维 vs 列 vector(1024) 硬编码，无启动校验，写入静默失败）
- [ ] P1-12 随包巡检 YAML 遮蔽同名 Go 规则（cert_expiry 退化为存在性提醒、monitoring_blindspot 告警方向反转）
- [ ] P1-13 长燃告警重发触发无界重复诊断（无指纹冷却/缓存复用/并发上限；AM group_interval=10s 最坏 8640 次/天/指纹）
- [ ] P1-14 SAT 默认 enforce 恒 403（服务账号通道整体不可用；原 P2 遗留升级）
- [ ] P1-15 OTel trace 查询协议错配（Jaeger Query 风格 API 打在 OTLP 接收端口 4318）
- [ ] P1-16 PG CancelPendingPlans 精确匹配漏网（与内存实现口径分叉，过期计划 PG 后端仍可审批）
- [ ] P1-17 CI 红（Lint gofmt/unused/G703 + Govulncheck GO-2026-6974）+ 发布从未闭环（tag 未推送/无 Release/ghcr 404）

> P2/P3 全集与 22 条文档失真对照见报告 §12/§8.2。文档层已于 2026-12-09 同步修正，代码层缺陷仍待整改。

---

## 2026-11-23 诚实性修复已完成

> 视角：代码是 AI 的上帝视角 + 工具基座，命门是「世界模型诚实 + 反馈诚实」。本批次让系统更诚实更保守，未扩大 LLM 权限。

- [x] **验证诚实**：改名重建按「当前 Pod − 执行前兄弟 UID 集合」识别真替身（不拿健康兄弟冒充）；持续就绪 ≥30s + 重启次数不增长；就绪后回查触发告警，仍 firing 记「就绪·待告警恢复确认」success=true（resolved 链路延迟内属正常，不判失败；2026-12-02 契约更新，旧串「就绪但告警未恢复」不再产生），knownGood 仅 !firing 时写（`AlertStatusReader` 可选注入）
- [x] **抑制语义**：拓扑路径按身份跳自身（修 Owner 漏压）；Node 父告警只认 Node 自身（修兄弟误压）；`same_owner` 同 ns 守卫、`calls_app` 按应用实例 (name,ns) 匹配（`BusinessAppRef` 增 Namespace，`enrichBizCalls`/`QueryBusinessAppCalls` 填充）；因果下游键用下游 ns
- [x] **长故障降噪**：活跃集增 `LastReceivedAt`，老化/源新鲜度按最近收到 firing 判定；默认窗口 4h/老化 6h 覆盖 AM 重发间隔
- [x] **裸 Pod 重启守卫**：`restart_pod` 拒绝无控制器裸 Pod（与 `delete_pod` 一致）
- [x] **NL 检索接真**：MCP `search_similar_cases` 接 embedder 走真实相似度检索；未配置诚实报错；工具描述按 embedder 可用性条件声明 query

### 本批次遗留（需独立方案确认）

- [ ] 抑制状态外置（PG/Redis）——多副本 HA 前置（活跃集仍进程内存，单副本约束未变）
- [x] 验证回查的告警恢复宽限（60s）与部署级动作告警解析滞后的平衡——2026-12-02 已解决：回查仍 firing 不再判失败，改「就绪·待告警恢复确认」success=true，告警恢复交给 webhook resolved 链路独立确认
- [ ] 复盘展示型 `BusinessAppRef`（retrospective 独立类型）未带 Namespace（仅显示用，不参与抑制匹配）

---

## 2026-11-20 评估修复已完成

- [x] **P0-1 告警死配置接线**：`routing.inhibition/impactRouting/aggregation` 配置字段补齐并真实生效；声明式规则匹配器（source/target/变量/四种拓扑作用域/时间窗）+ `inhibition_records` 审计表；聚合器构造与启停接线；jsFilter 死代码删除
- [x] **P0-2 自动诊断证据通路**：`WithEinoAgent` 接线（MCP 工具快照注入引擎），Agent 按需取指标/日志/相似案例；并发护栏 + 降级链；LLM `auto_fixable` 代码强制 false
- [x] **P1 批次**：Added 复活守卫、复盘导出读存档（保留人工修正）+ embedding 条件更新、仪表盘真实计数、PD payload severity/dedup_key、抑制器竞态/索引泄漏/跨 ns 误抑制、执行器四处护栏（裸 Pod/容器名/资源量解析/审批并发+UUID 兼容）

### 评估遗留（P2，需独立方案确认）

- [ ] nGQL INSERT 路径全参数化（uid/name/kind/cluster 裸拼，CRD 自定义名攻击面）
- [ ] SAT 分支补 user_uuid（enforce 下 SAT 访问非公开路由恒 403）——2026-12-09 评估升级为 P1-14：默认配置下服务账号通道整体不可用
- [ ] 登录 access_token 的 Bearer 等价（Bearer 分支补 sessions.Verify）
- [ ] 置信度公式校准（关联告警兜底过宽，0.5+0.15+0.15 即跳过 LLM）
- [ ] token 预算控制（contextWindow 配置从未使用）；prompt 注入过滤补中文模式
- [ ] MTTD 真实计算；因果链推断引入时间先后/拓扑约束
- [ ] 抑制状态外置（PG/Redis）——多副本 HA 前置，需独立架构方案
- [ ] 版本化数据库迁移（替代 AutoMigrate）

---

## 未形成功能闭环（有后端基础但链条不完整）

> 以下功能已具备部分后端能力，但缺少前端、API 参数或配置页面，用户无法端到端使用。

### 1. 多集群管理
- **后端**：`config.core.yaml` 支持 `clusters[]` 数组声明多集群
- **现状**：无集群选择能力——采集取第一个成功连接的集群（`cluster.Context`）；终端/执行器/诊断各自 `for...break` 取 map 随机一项（map 无序，非「最后一个」）；`CollectAllClusters` 为死代码；`ClusterEntry.Enable` 字段无消费
- **缺口**：
  - K8s 资源 API 无 `cluster` 查询参数
  - `RequestContext` 无 cluster 字段
  - 前端无集群选择器，仅集群管理页展示列表（无切换能力）
  - 拓扑图、告警、诊断页面均未支持按集群过滤
- *估时：16h*

### 2. RBAC 用户 / 角色管理
- **后端**：三种角色（admin / operator / viewer）已注册，Casbin 中间件已挂载并按 `auth.rbac_mode`（enforce/shadow/off）生效
- **现状**：用户 API 仅 `GET /api/v1/users`（⚠️ 硬编码返回 ID=1 用户，非当前用户，见评估报告 P2），角色 API 仅 `GET /api/v1/roles`（RoleService 硬编码假角色）；旧路径 `/users`、`/roles` 已 308 重定向到新路径（保留 query string）
- **缺口**：
  - 缺少 POST/PUT/DELETE 端点
  - `UserService` 仅有 `CreateUserFromZitadel` 自动创建
  - 前端无用户管理页面
- *涉及：`controllers/user_controller.go`、`controllers/role_controller.go`、`services/user_service.go`*

### 3. 用户设置与 Token 管理
- **后端**：`/api/auth/tokens` 支持列出 / 创建 / 撤销 Token
- **现状**：无前端入口
- **缺口**：用户无 Web UI 可管理个人 Token（只能 CLI `mutongctl auth login` 获取）

### 4. 巡检自定义规则
- **后端**：`/api/v1/inspection/rules` 已实现 POST/PUT/DELETE/toggle 完整 CRUD；`configs/rules/inspection/*.yml` YAML 文件加载（YAML > Go 内置 > DB 优先级）
- **现状**：前端巡检页面以表格展示 6 类内置规则结果（证书/cert_expiry 仍由 Go 规则处理）
- **缺口**：无规则创建 / 编辑 / 删除 / 启停的 UI

### 5. 外部告警源管理
- **后端**：支持 4 种富化策略（node_affinity / service_graph / direct_business_app / business_labels），配置在 `config.alert.yaml`
- **现状**：API 仅 `GET /api/v1/alerts/sources` 列出已注册源
- **缺口**：
  - 无注册 / 修改 / 删除告警源的 API
  - 无前端告警源配置页面
  - 新增告警源需修改 YAML 配置文件并重启

### 6. 第三方认证（Zitadel OIDC） — 已修复
- **修复内容**：
  1. OIDCController 已在 main.go 注册 ✅
  2. 白名单已补充 `/api/auth/oidc/login` 和 `/api/auth/oidc/callback` ✅
  3. 前端 SSO 按钮改为条件渲染（authMode === 'hybrid'） ✅
  4. `/api/auth/login-status` 端点已实现 ✅
  5. `LoginStatus` 以 YAML 配置 `cfg.Auth.Mode` 为权威来源 ✅
  6. 无论 OIDC 初始化成功与否，都会注册路由（失败时返回 503 而非 404） ✅
- **仍需改进**：
  - 用户/角色 CRUD（见 P2 待办项）
  - Zitadel/OIDC 文档需更完善
  - Zitadel 实际配置项（issuer, client_id 等）需在生产部署时填完

### 7. 链路追踪 — 后端未接通（已修正描述，2026-09-04）
- **代码现状**：`cmd/main.go:817-824` 已按配置条件注册 `TraceController`（`/api/v1/trace/query|spans|services`），此前"从未注册"的说法已过时
- **实际缺口**：注册前提是 `opentelemetry.enabled && collectorURL != ""`，而 `configs/config.infra.yaml` 默认 `enabled: false`
- **tf001 实测**：启动日志 `OpenTelemetry not configured, tracing API disabled`；`http://localhost:4318` 无监听 → 追踪页确无后端可用
- **待办**：接入真实 OTel Collector / Tempo，确认 `OTelQueryService` 查询协议与后端匹配（现有实现走 collectorURL，需验证是否支持 trace 读取），再恢复菜单入口
- *涉及：`controllers/trace_controller.go`、`services/trace/otel_query.go`、`configs/config.infra.yaml`*
- **临时处置**：菜单入口已隐藏（见"前端菜单收敛"章节）

### 8. K8s 资源查询未区分集群
- **后端**：`K8sResoureService` 持有 cluster 配置
- **现状**：`Get()` 方法不区分集群，返回所有 Informer 缓存数据
- **缺口**：API 不支持按 cluster 参数过滤资源

---

## 前端菜单收敛与监控重建（2026-09-04）

### 已落地：三个菜单入口暂时隐藏（实现方式已改为数据驱动）

**当前实现**：导航单一真源是 `view/src/components/nav.config.js`，导出 `NAV_ITEMS`（13 个可见入口：8 个 `group: 'primary'` + 5 个 `group: 'more'`）与 `NAV_HIDDEN`（日志 / 追踪 2 项，每项带 `href`/`label`/`source`/`reason`）。**页面代码全部保留**（`src/logs/`、`src/trace/`），只收菜单入口。恢复方式：把该项移回 `NAV_ITEMS` 并指定 `group`，无需改任何模板。监控已于 2026-12-10 重建为 Grafana 内嵌并恢复入口（见下）。

**导航形态（2026-12-09 B 风格迁移、2026-12-10 增补）**：左侧边栏，13 个入口按 `group` 分两组直显（主入口 + 「更多」次级组），原顶部横栏的「更多」下拉已删除。**「更多」组可折叠**：组标题是开关按钮（chevron 随状态旋转），偏好存 `localStorage: mutong.nav.moreCollapsed` 跨页保持；组内有当前页时渲染强制展开（偏好不变），rail 图标轨与窄屏顶栏形态忽略折叠偏好恒显入口。窄屏 ≤900px 由 CSS 退回顶部横栏。侧栏可整体收起为 56px 图标轨（`--nav-w-rail`，顶部开关切换，状态存 `localStorage: mutong.nav.collapsed` 跨页保持；窄屏顶栏形态不启用）。隐藏项机制与数据驱动方式不变。

> **历史实现已废弃**：早期靠在 `SharedComponents.js` 的 NavBar 模板里把三个 `<a>` 包进跨三行注释块、标记 `[暂时隐藏-勿删]` 来隐藏。该标记现已不存在（`grep -rn "\[暂时隐藏-勿删\]" view/` 无结果）。废弃原因：注释在开发模式保留、生产构建 `comments:false` 丢弃，隐藏行为在两种模式下不一致。

- 历史验证记录（2026-09-04，注释块方案）：已构建并部署 tf001（`/root/code/mutong/artifacts/view`，备份 `view.bak.20260904-134620-pre3`）；用产物自身的模板跑 `@vue/compiler-dom` → logs / monitoring / trace 三项 0 refs，其余菜单项各 2 refs。**未在浏览器目视确认**
- 数据驱动改造后需重新验证：`NAV_HIDDEN` 三项在生产构建中确实不渲染，「更多」菜单在 1280px 下不溢出

### tf001 后端可用性实测（2026-09-04，pid 307048，:8888）

| 页面 | 后端状况 | 证据 |
|---|---|---|
| 监控 | **后端可用**，Prometheus 已配 | 启动日志 `Prometheus metrics API configured`（`cmd/main.go:619-625`）；`/api/v1/monitoring/*` 已注册（瞬时值 + `/timeseries`） |
| 日志 | **路由已注册但数据源不可达** | `configs/config.infra.yaml` 配 `elasticsearch.addresses: [http://localhost:9200]`；`logsearch.NewESQueryService`（`services/logsearch/es_query.go:25-59`）只构造 client、**不做连通性探测**，故 `LogController` 正常注册；而 tf001 本机 `curl http://localhost:9200` 返回 000（无监听）→ 日志查询必然报错 |
| 追踪 | **路由未挂载** | 启动日志 `OpenTelemetry not configured, tracing API disabled`；`curl http://localhost:4318` 返回 000 |

> 注：以上三端 curl 均需鉴权（直接访问返回 401），故路由结论取自启动日志与配置，而非 HTTP 状态码。

### 待办

- [x] **监控页重建为 Grafana 内嵌**（2026-12-10 落地，口径见下节）
- [ ] **日志页**：为测试/生产环境配置真实可用的 Elasticsearch 地址（`config.infra.yaml`），或让 `initializeElasticsearch` 在探测失败时返回 nil 以彻底关闭路由，避免"页面能开、查询全错"
- [x] **修复 `view/src/monitoring/index.html` 的悬空 preload**：已改为引用 `./monitoring.js` / `./monitoring.css`，不再硬编码 4 个已失效的构建产物名（`modulepreload-polyfill-*.js`、`common-*.js`、`api-*.js`、`common-*.css`）
- [x] **去掉监控页 `pageSize=5000` 全量扫**：2026-12-10 监控页重写时随自绘资源选择器整体删除（`view/src/monitoring/` 不再请求 `/api/v1/k8s/resources/graph/nodes`）
- [ ] **Nebula 清理做成可选功能**（需求未闭合）：现有 `StartPeriodicCleanup`（`services/k8sresource_nebula.go:443`）用 `time.NewTicker`，首次触发在"启动 + interval"，代码中**没有"启动即清理"路径**；用户描述的"每次运行之后会清掉已删除资源"与代码不符，需先澄清观察来源。注意 `CleanupInterval` 为 int（小时），配 0.5 会被解析成 0 并回落 24h；调成 1h 会让每 tick 的 `ForceSyncResources` 全量扫变成 24 次/天

### Grafana 内嵌 — 已落地口径（2026-12-10）与调研存档

**落地口径（2026-12-10 用户裁定：同源反代 + mutong 登录把门 + 反代注入凭据免二次登录，不改 Grafana 配置）**：
- 后端 `cmd/grafana_proxy.go`：`server.grafanaURL` 配置后注册 `Any /grafana` + `/grafana/*path` 同源反代（`httputil.ReverseProxy`，重写 Host 对齐上游）；全局 `RequireAuthMiddleware` 对未登录返回 401 JSON，handler 内再校验 `user_id` 兜底（同口径 401）；裸 `/grafana` 301 补尾斜杠；上游失败 502；未配置/非法 URL 不注册路由。RBAC 三角色对 `/*` 的 read 策略天然覆盖。
- 前端 `view/src/monitoring/`：**页内 iframe 内嵌（2026-12-10 用户最终要求内嵌）**。iframe `src=/grafana/d/<uid>?kiosk&theme=<dark|light>`（kiosk 去 Grafana 自有外壳）；看板下拉经 `API.grafana.dashboards` → `/api/v1/monitoring/grafana/dashboards`（服务端代拉，见下条），默认 `mutong-self`、偏好存 `localStorage: mutong.monitoring.dash`；刷新（重载 iframe）/新窗口打开；加载/错误态占位。导航「监控」在「更多」组。免二次登录：凭据由反代注入，框内不见 Grafana 登录页。
- **看板列表服务端代拉（2026-12-10 二次修复）**：浏览器直连 `/grafana/api/search` 会被 Grafana 自身登录态 302 到 `/login`（HTML），前端 JSON 解析炸（线上实测 "The string did not match the expected pattern"）。改 `GET /api/v1/monitoring/grafana/dashboards`（`controllers/monitoring_grafana.go`）由 mutong 服务端 Basic Auth 代拉；凭据 `server.grafanaUser/grafanaPassword`（用户裁定用现有 admin），未配置 503、上游非 200 转 502 不透传 HTML。
- **反代子路径适配（2026-12-10 三/四次修复）**：Grafana `appSubUrl` 空、路由挂根，直接转发 `/grafana/d/<uid>` 上游 404；未登录 302 `Location: /login?redirectTo=…` 经反代落到 mutong 自己的 `/login` → 误跳 mutong 登录页（均线上实测）。`cmd/grafana_proxy.go` 三件套：① Director 剥 `/grafana` 前缀再转发（浏览器侧保持子路径）；② ModifyResponse 把上游重定向的根路径 Location 统一加 `/grafana` 前缀（已带前缀者除外）；③ HTML 响应改写 `<base href="/">`→`/grafana/`、根相对 `href="/`/`src="/` 加前缀（跳过 `//` 与已带前缀）、bootData `"appSubUrl":""`→`"/grafana"`，使资产/JS 路由/登录回跳留在子路径。
- **X-Frame-Options 剥离（2026-12-10 五次修复，内嵌成立的关键）**：Grafana 默认 `X-Frame-Options: deny` 禁任何 iframe（与登录态无关）。改 Grafana 配置（`allow_embedding`）被用户否决；改由 mutong 反代 `ModifyResponse` 剥掉该头（及含 `frame-ancestors` 的 CSP）——iframe 与 mutong 同源，准入仍 mutong 登录把门，Grafana 零改动。`deploy/grafana/embed-values.yaml` 留档不再需要执行。
- **免 Grafana 二次登录（2026-12-10 六次修复）**：用户要求 mutong 登录后不再登 Grafana。反代 Director 对已登录请求统一注入配置凭据 Basic Auth（先删浏览器自带 Authorization 防伪造），浏览器永不见 Grafana 登录页；看板数据查询（`/api/ds/query`）随之带凭据直达上游（实测 NodePort 路径 200、10 frames）。代价：经反代的 Grafana 操作均以配置账号（admin）身份执行，mutong 侧 RBAC 不区分 Grafana 内权限——用户已知悉裁定。
- **看板"无数据"根因（2026-12-10 七次修复）**：mutong 访问日志实证 `POST /grafana/api/ds/query` 全部 **403**——Casbin `actionForRequest` 按方法把 POST 判 `write`，viewer 角色被拒 → Grafana 面板无数据。`controllers/casbin_middleware.go` 把 `/grafana/api/ds/query` 与 `/grafana/api/datasources/proxy/` 前缀判 `read`（取数语义只读）；看板保存等其余 POST 仍判 `write`。`casbin_action_test.go` 补 3 用例。
- **内嵌控件照 Grafana 原样（2026-12-10 九次修复，推翻八次的裁剪）**：八次修复曾注入 CSS 隐藏刷新/前后移/缩放（先 aria-label 选择器因 i18n 不生效，后改 data-testid 容器级选择器生效），用户最终裁定「照 grafana 原样改」——内嵌工具栏保留完整原生控件（‹ 时间选择 › 缩放 + Refresh 间隔），`embedControlsStyle` 常量与 kiosk 注入分支整体删除，反代不再改写控件可见性。监控页「复制地址」「刷新列表」按钮与 `copySrc`/`copied`/`reload` 的删除保留（地址仍在 embed-bar 展示）。
- 测试：`cmd/grafana_proxy_test.go` 8 子测试（把门/透传剥前缀/补斜杠/未配置/非法 URL/502/登录 302 改写/HTML 基址改写）；`controllers/monitoring_grafana_test.go` 3 子测试；`nav.test.ts` 折叠用例；`theme.test.ts` 13 入口；`style-contract.test.ts` monitoring 移出隐藏豁免。

**以下为 2026-09 调研存档（auth.proxy 等备选路线未采用）**：

**目标效果**：添加一个 Grafana 实例地址后，可直接在 Mutong 页面内看到面板；分"可修改面板"与"只读面板"两种形态。

**硬约束（官方文档 + 社区实践核实，非推测）**：
1. `allow_embedding` 默认 false → Grafana 响应带 `X-Frame-Options: deny`；该头由**浏览器**执行，与是否登录无关 → 跨域直接 iframe 不可行，**必须同源反向代理**
2. `cookie_samesite` 默认 `lax`，官方明确仅同 site 可用；跨站嵌入需 `None` + `cookie_secure=true`（即 Grafana 侧必须 HTTPS）
3. **Service Account token（`glsa_`）只认证 API，不认证 UI**——带 SA token 的 iframe 页面仍会 302 到登录页（官方论坛原话）
4. 页面不认 basic auth，不能靠 URL 里的 `user:pass@` 登录
5. Grafana 11+ 存在 kiosk 模式回归反馈（社区报告），版本需实测

**设计草案**：
- mutong 增加 `/grafana/*` 反向代理，挂在 `RequireAuthMiddleware` 之后 → 复用 Mutong 自身登录态做准入
- 登录态注入二选一：
  - **首选 `auth.proxy`**：反代注入 `X-WEBAUTH-USER`，Grafana 侧配 `auto_sign_up` + `whitelist`（**必须配 whitelist，否则任何人伪造头即可登录**）；不改密码、不需 Grafana 存凭证，但**需要能改 grafana.ini**
  - **退化方案**：mutong 服务端 `POST /login` 换 `grafana_session` cookie 转发；不改 grafana.ini，但需在配置里存一个 Viewer 密码
- SA token 仅用于后端侧 API 调用（列 dashboard、自检数据源连通性），不参与 UI 鉴权
- 只读形态：`/d-solo/<uid>?panelId=N&kiosk`；可修改形态：`/d/<uid>?kiosk`。读写区分靠 Grafana 侧 Viewer / Editor 角色（两个不同身份的 proxy user），而非 URL 参数
- 无 `grafana-image-renderer`（已在全集群查证不存在）→ 不能走"服务端渲染 PNG"路线

**流量控制约束（回应"反代是否流量过高"）**：
- 带宽可控：Grafana 静态资源首次约 1MB 后走浏览器缓存；持续流量 = 面板数 × 查询响应大小 ÷ 刷新间隔
- 真正的风险不是带宽，是 **vmselect 的 PromQL 压力**与反代与 mutong 主业务争抢同一进程
- 约束：单页 ≤10 面板、刷新间隔 ≥1min、面板进入视口才加载（懒加载）、**不代理 `/api/live/push`**（长连接会占满连接）
- 顺带收益：删掉 `pageSize=5000` 的 Nebula 全量扫后，mutong 自身负载下降

**待用户确认的三个问题（阻塞实现）**：
1. `dg-one/grafana` 的 `grafana.ini` 能否修改？→ 决定走 `auth.proxy` 还是"密码换 session cookie"
2. 提供 Grafana SA token 以核实：里面是否有现成可嵌入的 dashboard、数据源是否已指向 vmselect（`dg-one/vm-victoria-metrics-cluster-vmselect`，集群内 LB `10.225.14.191:8481`）——**这是当前最大未知数**，若里面是空的，"填地址就能看"不成立
3. 嵌入粒度：整盘（`/d/<uid>?kiosk`）还是按面板拼装（`d-solo` + 自建布局）？以及是否接受 Mutong 页面内的 Editor 角色可直接修改面板（RBAC 粒度问题）

---

## 待完成

### P1（高优先级）

- [ ] **初始版本标签**：`git tag v0.1.0` + Release 说明（发布工程已就绪：`release.yml` 由 tag `v*` 触发并推送镜像到 `ghcr.io`，`CHANGELOG.md` 的 `[Unreleased]` 待收敛为 `0.1.0`）
  *估时：10min*

### P2（中等优先级）

- [ ] **前端页面交互优化**：15 个页面均为基础功能实现，缺乏交互体验优化。包括：加载状态/骨架屏、空状态占位、错误边界处理、表格分页/排序/筛选增强、表单验证反馈、动画过渡效果、响应式布局适配（平板/手机）、深色模式支持、键盘快捷键、无障碍访问（alt/aria 标签）
  *涉及：`view/src/` 下全部页面及共享组件*
  *估时：8h*
  *2026-12-09 边界更新：B 风格迁移（`ui-style-b-migration-plan.md`）已完成「深色模式」（默认暗色 + 双主题切换）、「响应式布局」（侧栏窄屏退回顶栏、宽度无级伸缩）与组件层三态样式统一；**剩余**逐页三态铺设、表格分页/排序/筛选增强、表单验证反馈、键盘快捷键、无障碍增强仍在本项内。*
  *2026-12-10 P1 完成：①三态铺设——告警/巡检/集群/状态/资源表格接入骨架屏、场景化空态（带「清除筛选」/「重试」/「发起巡检」出口）、错误态重试；②告警筛选条重构——搜索框（告警名/摘要/指纹）、严重级别下拉、业务应用/团队/重要等级、chip（显示已恢复/近24h），筛选组合 localStorage 跨页保持；③拓扑图例——按画布实际节点统计 kind 与数量，取色与画布同源 `getKindColor`，切视图/主题同步；④终端状态栏——连接态/实时 cols×rows/当前 shell/UTF-8；⑤复盘改进项标题加「N 条已指派」（owner 非空口径）。**剩余**表格分页/排序/筛选按页接入（DataTable 已具备基础能力）、表单验证反馈、键盘快捷键、无障碍增强。*
  *2026-12-10 P2 首批：①`Pager` 受控分页条抽为共享组件（DataTable 内部复用去重）；②告警页接入排序（名称/严重级别/数量/开始时间/业务应用，默认开始时间倒序，aria-sort 与 DataTable 同口径）与分页（每页 50，行号跨页连续，筛选/排序变化回第一页）；整页挂载测试 5 用例入闸（alerts.paging.test.ts）。**剩余**巡检历史/资源表格换用 DataTable+Pager 统一口径、表单验证反馈、键盘快捷键、无障碍增强。*
  *2026-12-10 P2 二批（1+2+3 一次完成）：①巡检历史/资源表格页码条统一换共享 `Pager`（资源表格删自绘页码 52 行，排序头补 aria-sort）；②复盘历史编辑表单即时校验——诊断结论/解决措施/经验教训/改进项描述非空、截止日期 YYYY-MM-DD 且真实存在，输入即红框（.is-invalid）+行内小字（.field-error，danger 语义档），保存前拦截；③快捷键最小集——告警页与资源表格 `/` 聚焦搜索（输入态不劫持，placeholder 提示），告警页 `Esc` 关详情抽屉；测试 4 用例入闸（p2-interactions.test.ts）。**无障碍专项经用户裁定不做**（内部运维台无读屏用户），新代码顺手带 aria；⌘K 命令面板维持 §9 搁置。本项剩余：动画过渡、平板/手机断点细调。*
  *已知偏差（2026-12-10 目视）：状态页四接口均返回空对象 `{}` 时仍渲染五面板（字段为「—」），未进空态；空态仅在接口失败或无任何字段时触发，属可接受降级。*
  *2026-12-10 复盘分析页重建（用户批准「开工，复盘分析一次搞定」）：按效果图 `artifacts/ui-samples/retrospective.html` 落地五面板叙事——元信息条（等级/时长/检测方式/MTTD/状态）+ 事件时间线 / 根因分析 / 影响面（左 2）+ 行动项 / 经验教训（右 1），窄屏退单列。数据全接现有 API（timeline/causal-chain/postmortem/history），根因取 EditableField.final 优先；行动项换共享 DataTable（事项含负责人副行/期限/状态徽标），「N 条已指派」口径保留；`?alert_fingerprint=` 直达自动分析；三态（骨架/EmptyState 带出口/error-banner 重试按来源分流）。旧版 2722 行 h() 长卷（G6 业务拓扑/因果图、日志、看板）删除，编辑与版本对照留在历史复盘页（「去编辑」跳转）。新增 `retrospective.css`（全语义 token）；挂载测试重写 11 用例（retrospective.smoke.test.ts）。*

- [ ] **用户/角色 CRUD**：当前仅 `GET /api/v1/users` 和 `GET /api/v1/roles`，需补充 POST/PUT/DELETE + DB 表操作
  *涉及文件：`controllers/user_controller.go`、`controllers/role_controller.go`、`services/user_service.go`、`services/role_service.go`、`models/`*

- [ ] **ServiceAccount 管理 API**：当前 `models/service_account.go` 数据模型已定义且通过 GORM AutoMigrate，但缺少 CRUD 端点（`/api/auth/service-accounts`）。OAuth2 认证（fosite Provider、Zitadel OIDC、PAT/SAT Token）已完整实现
  *涉及文件：`controllers/auth_controller.go`（新增端点）、`services/auth/token.go`（已有 SAT 创建能力，需对接 API）*

- [ ] ~~**模块路径迁移**~~（暂缓）：`gitee.com/tddh/mutong` → 目标平台路径
  *涉及：`go.mod` 第 1 行 + 120+ 个 .go 文件的 import 语句 + README/CONTRIBUTING 中的 clone URL*

### P3（低优先级）

- [ ] **诊断模块单元测试 Phase 2-4**：engine.go / context_collector.go / eino_agent.go 补测
  *涉及文件：`services/diagnosis/*_test.go`*

- [ ] **API 文档全量注解**：当前仅完成项目级配置和 Swagger UI，handler 注解待全面推进

- [x] **前端测试框架搭建**：vitest 4 + jsdom 已配置（`view/vitest.setup.ts` 注入 Storage，`.nvmrc` 固定 Node 24），`view/src/__tests__/` 下 14 个测试文件覆盖核心页面冒烟 + 组件/布局/导航/主题；CI `frontend` job 跑 `bun run lint && bun run test && bun run build`
  *剩余：提高断言深度，从冒烟走向交互与边界用例*

- [ ] **替换废弃依赖 gogo/protobuf**：→ `google.golang.org/protobuf`
  *涉及：`go.mod` + 依赖该库的源文件*
  *估时：1h*

---

## 代码审计发现（2026-06-04）

### 废弃代码待清理

- [ ] **清除 6 个 `//nolint:unused` 废弃函数/类型** — `controllers/diagnosis_controller.go` 中 `startChat`、`streamChat`、`sendChatMessage`、`streamLLMResponse` 及 2 个响应结构体（复核仍存在，6 处 `nolint:unused`）
  *估时：5min*

- [x] **清除 2 个 `// 未调用` 遗留方法** — `controllers/controller.go` 中 `K8sResourceCollect()` 和 `K8sResourceRelationship()` 已删除

- [ ] **清除 1 个空函数** — `RegisterControllersRoutes()` 方法体仍为空，且仍被 `RegisterRoutes()` 调用（`controllers/controller.go:29,32`），需连同调用点一起删除
  *估时：1min*

### 零测试的关键模块

- [ ] **巡检服务测试** — `services/inspection/` 已有 `inspection_test.go`，但 7 个服务文件中的 `yaml_engine.go` / `rule_store.go` / `db_backed_rule.go` 与 `rules/` 下 6 个规则文件仍无专测
  *风险：🔴 高。巡检引擎为核心业务功能*
  *估时：2h*

- [ ] **MCP Server 测试** — `services/mcp/exec_tools_test.go` 已覆盖执行类工具，但 `server.go`（25 个诊断工具处理函数）与 `search_tools.go` 仍无测试（全仓覆盖率 8.3%）
  *风险：🟡 中*
  *估时：1h*

- [ ] **核心服务层测试** — `k8sresource_service.go`、`business_topology_service.go`、`role_service.go`、`user_service.go`；`query_builder.go` 为全仓零调用死代码，建议直接删除而非补测
  *估时：2h*

- [ ] **其他无测试模块** — `services/audit/`、`services/trace/`、`services/logsearch/`、`services/search/`、`services/prompt/` 仍为 0 测试；`services/terminal/` 已有 `session_test.go`，需补 WebSocket 生命周期与 namespace 白名单用例
  *估时：1.5h*

### 安全债（认证 / 告警接入，2026-09-02 排查发现；2026-11 复核）

- [x] **告警 webhook 实际公开无鉴权** — 已修复。`AuthMiddleware`（IP 白名单 `MUTONG_WEBHOOK_TRUSTED_IPS`）与 `WebhookSignatureMiddleware`（HMAC 签名 `MUTONG_WEBHOOK_SECRET`）均已在 `cmd/main.go` 的 `setupMiddleware` 中 `.Use()` 挂载，路径为 `/api/v1/alerts/webhook` 与 `/api/v1/alerts/external/`。签名升级为 `HMAC-SHA256(secret, 时间戳头值 + "\n" + 原始 body)`，头名 `X-Alertmanager-Signature` / `X-Alertmanager-Timestamp`，±300s 时间窗 + 重放拒绝 + 1MB body 上限；未配置 secret 时默认拒绝（`MUTONG_WEBHOOK_ALLOW_UNSIGNED=true` 可显式放行）。外部源需 `X-Alert-Token` 或受信 IP，两者都未配置时拒绝。
  *剩余：Alertmanager 原生 webhook 不支持自定义签名头，需在中间加签名代理；重放缓存为进程内存，多副本各自去重*

- [x] **`X-Admin-Key` 未设置即放行** — 已修复。`controllers/executor_controller.go` 的 `requireAdminKey()` 在 `MUTONG_ADMIN_KEY` 未配置时回退为要求 `admin` 角色（不再无条件 `return true`），配置了密钥则用 `subtle.ConstantTimeCompare` 比较。
  *~~剩余：注释仍声称 "same as MUTONG_API_KEY"~~ 已解决：该注释已删除，`MUTONG_API_KEY` 全仓零引用（2026-12-09 评估核实）*

- [ ] **登录 access_token 作为 Bearer 不可用（认证"双轨"表象）** — 复核仍未修复。`/api/auth/login` 返回的 `access_token` 与 `mutong_session` cookie 是同一个 HMAC session token，但 `BearerTokenMiddleware`（`controllers/auth_middleware.go`）的 Bearer 分支只校验 PAT/SAT、OIDC、OAuth2，从不对 Bearer 调 `sessions.Verify()`（该方法只出现在 cookie 分支），导致同一 token 放 cookie 能用、放 Bearer 报 `invalid token`。前端全程靠 cookie，故不影响使用，但 access_token 名义签发实际不可用。
  *修复方向（方案 B，最小改动）：Bearer 分支末尾对 token 也调 `sessions.Verify()` + `SessionGuard.Validate()` 注入用户上下文，使 cookie/Bearer 等价*
  *风险：🟢 低（现状前端不受影响，属能力缺失而非漏洞）*

- [x] **PAT/SAT 不校验用户状态** — 已修复。Bearer 分支查库后校验 `user.Status != "active"` / `sa.Status != "active"` 即拒绝，OIDC 与 OAuth2 路径同样校验；只读 scope 的 token 调用写操作返回 403。cookie 路径由 `SessionGuard`（30s TTL 快照）在禁用用户/改角色/改密码后失效会话。

---

## 业界竞品差距 — 待补齐的能力（对标 14 个 AIOps 竞品）

> 对标平台：OpenCost/Kubecost/Kubescape/Coroot/K8sGPT/Datadog/Dynatrace/Grafana/BigPanda/PagerDuty/NewRelic/Splunk/Netdata/Keptn

### P0 — 商业竞标必备缺失（所有竞品标配但 Mutong 没有）

- [ ] **成本管理模块** — 集成 OpenCost（Apache 2.0 / CNCF Incubating），实现按 Namespace/Label/Deployment 粒度的实时成本分配 + Right-Sizing 推荐 + 闲置资源检测
  *涉及：新增 `services/cost/` 模块 + OpenCost API 网关 + 前端成本仪表板页*
  *涉及配置：`config.cost.yaml.example`*
  *参考：Kubecost Helm Chart → Prometheus → 自定义 UI*
  *估时：12h*

- [ ] **安全合规扫描** — 集成 Kubescape（CNCF），实现 K8s 安全态势扫描（CIS/NSA Benchmark）、容器镜像漏洞扫描（CVE）、RBAC 风险分析。利用 NebulaGraph 做 RBAC 关系图谱
  *涉及：新增 `services/security/` 模块 + Kubescape Operator 集成 + 前端安全扫描页*
  *参考：Kubescape Operator + MCP Server*
  *估时：12h*

- [ ] **SLO/SLI 管理** — 新增 SLO 定义（CRD/YAML）、错误预算计算引擎、燃烧率告警（burn rate）、部署前 SLO 评估门禁
  *涉及：新增 `services/slo/` 模块 + `config.slo.yaml.example` + 前端 SLO 管理页*
  *参考：Grafana SLO API + Keptn EvaluationDefinition*
  *估时：12h*

### P1 — 显著差异化能力

- [ ] **ML 无监督异常检测** — 对每个关键指标训练轻量异常模型（参考 Netdata 18 模型共识机制），实现零配置即开即用的异常识别。作为 LLM 诊断引擎的额外信号源
  *涉及：新增 `services/anomaly/` 模块 + 时序特征提取 + 多模型投票引擎*
  *参考：Netdata anomaly detection / Datadog Watchdog*
  *估时：16h*

- [ ] **变更关联根因** — 接入 Git/CI 变更事件（Webhook），自动关联部署/配置变更与异常指标，识别"什么变更导致了故障"
  *涉及：新增 `/api/v1/change-tracking` 端点 + Git Webhook 接收 + 指标变更相关性分析*
  *参考：Datadog Faulty Deployment Detection / PagerDuty Change Correlation*
  *估时：10h*

- [ ] **自动化 Runbook 引擎** — 低代码工作流：告警触发 → 自动执行诊断步骤 → 附带上下文 → 必要时升级人工审批
  *涉及：新增 `services/runbook/` 模块 + Runbook 定义模板 + 执行引擎*
  *参考：PagerDuty Runbook Automation / Dynatrace Workflow*
  *估时：16h*

- [ ] **多集群统一管理** — 跨集群拓扑聚合、多集群健康仪表板、全局成本对比视图、配置策略同步
  *依赖：先完成"多集群管理"基础能力（见未完成功能 #1）*
  *涉及：聚合层 `services/federator/` + 跨集群 Nebula 查询 + 全局仪表板*
  *参考：Grafana Cloud / Datadog Kubernetes Federation*
  *估时：20h*

- [ ] **自动复盘调度器** — `auto_retrospective.go` 模型已定义但无消费逻辑。新增后台调度器：根据规则（如 P0 告警/MTTD 超阈值）自动触发复盘，生成并归档报告
  *涉及：`services/retrospective/auto_scheduler.go` + Cron 调度 + Webhook 触发*
  *估时：8h*

### P2 — 长期差异化

- [ ] **预测性告警** — 基于时序预测（Prophet/ARIMA）提前 N 小时预警资源瓶颈（CPU/内存/磁盘）
  *参考：Datadog Watchdog Forecast / Dynatrace*
  *估时：12h*

- [x] **AI Agent 自治运维** — 检测 → 诊断 → 建议修复 → 审批执行闭环已落地：执行类 MCP 工具（安全组走自动门禁，危险动作提案式强制人工审批，含删除 Pod / rollout undo 回滚），执行后后台自动验证就绪状态、可回滚动作验证失败自动恢复变更，见 `services/mcp/exec_tools.go`、`services/executor/verify.go`
  *涉及：增强现有 MCP 工具 + Agent 回路编排（Eino Agent 框架）*
  *估时：20h*

- [ ] **On-Call 集成** — 不自建排班系统，通过 API 集成 PagerDuty 或 Opsgenie 作为值班管理后端
  *涉及：`services/oncall/` 适配器层（PagerDuty API + Opsgenie API）*
  *参考：PagerDuty Events API v2*
  *估时：6h*

- [ ] **智能工作负载 (Business-centric)** — 参考 New Relic Intelligent Workloads，将 K8s 技术指标映射到业务 KPI（订单量、用户转化率），AI 优先展示影响业务的关键信号
  *涉及：增强 `services/prometheus/` 业务指标定义 + BusinessApp 关联*
  *估时：10h*

- [ ] **GitOps 漂移修复** — 集成 ArgoCD/Flux，自动检测 YAML 漂移并触发自愈回滚
  *涉及：`services/gitops/` 适配器 + 定期对比声明态 vs 实际态*
  *参考：ArgoCD selfHeal / Flux reconcile*
  *估时：12h*

- [ ] **碳成本追踪** — 按云区域/资源类型追踪碳排放成本（响应 ESG/碳中和合规需求）
  *参考：OpenCost 碳成本功能*
  *估时：6h*

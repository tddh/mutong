# mutongctl CLI 使用手册

> 版本: v1.0 | 适用于 Mutong AIOps 平台

## 一、安装与配置

### 安装

```bash
# 从源码编译
just build-cli
# 二进制位于 artifacts/mutongctl-{linux-amd64,darwin-arm64}

# 直接运行
go run ./cmd/mutongctl/
```

### 配置

```bash
# 设置 server 地址（config set 仅支持 --server/--namespace 两个 flag）
# ⚠️ 已知缺陷：config set/use-context 全量写回会丢失手写 admin_key 等未建模字段（评估报告 P1）
mutongctl config set --server https://mutong.example.com

# 查看当前配置
mutongctl config get

# 列出所有可用 context
mutongctl config contexts

# 多环境切换
mutongctl config set --server https://mutong-staging.example.com
mutongctl config use-context staging
```

配置文件位置：`~/.mutong/config.yaml`

```yaml
current-context: production
contexts:
  production:
    server: https://mutong.example.com
    namespace: default
  staging:
    server: https://mutong-staging.example.com
```

认证优先级：`auth login` (OAuth2, ~/.mutong/tokens.json) → `--token` flag → `MUTONG_TOKEN` 环境变量。⚠️ 已知缺陷：`--token`/`--server` 全局 flag 当前无效（评估报告 P1-5），请用 `MUTONG_TOKEN`/`MUTONG_SERVER` 环境变量或配置文件。

### 认证登录

```bash
# 浏览器设备授权登录（推荐）
mutongctl auth login [-s <server-url>]   # ⚠️ -s 当前未绑定，恒连 localhost（评估报告 P1-6）

# 手动 PAT
mutongctl --token mtp_xxx alert list
```
启动 OAuth2 设备授权流程（RFC 8628）：CLI 显示 8 位设备码并打开浏览器批准页，登录后确认客户端与权限并批准，CLI 自动轮询获取 PAT 保存到 `~/.mutong/tokens.json`（有效期 1 天，过期后重新 `auth login`）。`--no-browser` 只打印 URL 不开浏览器。⚠️ 远程服务器设备流登录当前不可用（`-s` 未绑定）；远程场景请在 Web 端创建 PAT 后以 `MUTONG_TOKEN` 注入。

也可通过 `--token` flag 或 `MUTONG_TOKEN` 环境变量手动提供 PAT（Personal Access Token，可经 `/api/auth/tokens` API 创建）。`auth logout --revoke` 会按 token 类型走服务端撤销（PAT 走 `/api/auth/tokens`，旧 refresh token 走 `/oauth2/revoke`）。

### 全局标志

| 标志 | 简写 | 说明 | 默认值 |
|------|------|------|--------|
| `--server` | `-s` | Mutong 服务地址（⚠️ 当前无效，用 `MUTONG_SERVER` 或配置文件） | `http://localhost:8888` |
| `--token` | `-t` | 认证 Token（⚠️ 当前无效，用 `MUTONG_TOKEN` 或 tokens.json） | 配置文件或环境变量 |
| `--output` | `-o` | 输出格式: json/table/md/yaml | json（所有命令默认） |
| `--verbose` | `-v` | 详细输出 (-v 环境信息, -vv 请求详情) | false |
| `--no-color` | — | 禁用颜色输出 | 管道自动 true |
| `--confirm` | — | 确认危险操作 | false |
| `--admin-key` | — | 管理员密钥（executor 等危险操作需要） | 环境变量 `MUTONG_ADMIN_KEY` 或配置文件 |

### 环境诊断

```bash
# 版本信息
mutongctl --version

# 环境诊断（本地构建/配置信息，不联网，无 -o 参数）
mutongctl debug-info
# 连通性验证用：mutongctl system status -o json 或 mutongctl auth me
```

---

## 二、命令速查

### 资源查询

```bash
# 列出资源
mutongctl list pods [-n namespace] [--page 1] [--page-size 500] [-o json]
mutongctl list nodes
mutongctl list deployments [-n namespace]
mutongctl list statefulsets [-n namespace]
mutongctl list daemonsets [-n namespace]
mutongctl list services [-n namespace]

# 获取资源详情
mutongctl get pod <name> -n namespace
mutongctl get node <name>

# 实时读取任意 Kind（live 端点，非图快照；cm/secret/pvc/pv/ingress/job/cronjob/sa/ns/rs）
mutongctl list configmaps -n runai-backend            # 别名 cm
mutongctl list pvc -n runai-backend [--limit 200]
mutongctl get configmap <name> -n namespace -o yaml   # 完整内容（如 nats routes 文本）
mutongctl get secret <name> -n namespace              # 默认只返回 data_keys
mutongctl get secret <name> -n namespace --reveal     # 明文：需 admin + 服务端 kubernetes.allowSecretReveal=true，审计留痕

# 拓扑查询
mutongctl topo get <uid> --depth 2 [-o json]
mutongctl topo search --name "nginx" [--namespace ns]   # 服务端模糊匹配（前 10 条；-n 是 --name 短标志）
mutongctl topo suggest -q <keyword> [-n ns]
mutongctl topo edges|metadata|define
```

### 告警

```bash
mutongctl alert list [-S severity] [--namespace ns] [--resource-type Pod] [--node-name n1] [--status firing] -o json
mutongctl alert get <fingerprint> -o json         # 含富化字段与 routing/suppression

# 查看抑制状态
mutongctl alert suppression -o json

# 告警源与健康
mutongctl alert sources                           # 已注册外部告警源
mutongctl alert health
```

### AI 诊断

```bash
mutongctl diagnose run --fingerprint <fp> -o json
mutongctl diagnose run --fingerprint <fp> --namespace ns --resource-kind Pod --resource-name nginx --alert-name KubePodNotReady   # -f 必填，其余为可选上下文
mutongctl diagnose rerun --fingerprint <fp>       # 强制重新诊断（跳过缓存）
mutongctl diagnose status
mutongctl diagnose tools                          # MCP 工具清单
mutongctl diagnose mcp <tool> -a key=value        # 直接调用 MCP 工具（exec 类需 admin，只产提案）
mutongctl diagnose chat context -f <fp>          # flag 名为 --alert-fingerprint（短标志 -f），非 --fingerprint
mutongctl diagnose chat ask --session-id <id> --message "为什么 OOM"
mutongctl diagnose chat sessions|session-get <id>|by-alert <fp>|session-delete <id>|close <id>
```

> ⚠️ chat/run/rerun 为单一 5 分钟客户端硬超时（不可配置），NDJSON 事件聚合完成后一次性输出（非流式打印）；超过 5 分钟的深度诊断会被客户端掐断（评估报告 P2）。

**说明**：`diagnose run` 后端自动并行采集拓扑快照、指标、日志、历史案例，LLM 综合分析后返回结构化结果（根因 + 影响 + 建议）。

### 巡检

```bash
mutongctl inspect run                     # 触发巡检
mutongctl inspect list [--start RFC3339] [--end RFC3339] [--limit 20] [--offset 0]  # 缺省近 7 天
mutongctl inspect report                  # 最新报告
mutongctl inspect get <report-id>
mutongctl inspect compare <id1> <id2>
mutongctl inspect trend --days 30                 # 每日问题数 {date,count}
mutongctl inspect rules list|create|update <id>|delete <id> --confirm|toggle <id> --enabled=true
```

> `rules create/update` 的 command 类型规则需 admin（`--admin-key`）。

### 复盘

```bash
mutongctl retro generate <fingerprint>        # 生成复盘报告（LLM，长任务）
mutongctl retro list [-S critical] [--page 1] [--page-size 20] [--namespace ns] [--resource-kind Pod] [--keyword OOM] [--start-time RFC3339] [--end-time RFC3339] [--fault-type xxx]
mutongctl retro get <fingerprint>             # 最新存档报告（含人工修正）
mutongctl retro export <fingerprint> > report.md
mutongctl retro search "Pod OOMKilled" [--fault-type xxx] [--resource-kind Pod] [--namespace ns] [--limit 20]
mutongctl retro timeline <fingerprint>        # 事件时间线
mutongctl retro causal-chain <fingerprint>    # 因果链分析
mutongctl retro update <fingerprint> --root-cause "..." --resolution "..." --updated-by me --reason "修正依据" --confirm   # 人工修订（留痕）
mutongctl retro revisions <fingerprint>       # 修正历史（谁/何时/改了什么/为什么）
mutongctl retro resource <resource-uid> [--limit 10]   # 按资源查复盘
```

### 日志

```bash
mutongctl logs pod <name> -n <namespace> [--container c] [--tail 100] [--since 15m]
mutongctl logs search "关键词" [-n ns] [--since 1h] [--max 50]
mutongctl logs errors|warn|info [-n ns] [--since 1h]
```

> `--since` 接受分钟数或 `15m/1h/2d`，CLI 自动换算为服务端要求的整数分钟。`logs pod` 的 `-n` 必填。

### 指标

```bash
mutongctl metrics resource <Pod|Node|Deployment|StatefulSet|DaemonSet|Service> --name <name> [-n ns] -o json
mutongctl metrics timeseries --expr "PromQL" --start <unix-ts> --end <unix-ts> --step 60   # 仅 admin
mutongctl metrics catalog                         # 指标目录
mutongctl metrics health                          # Prometheus 健康
```

> kind 大小写不敏感（CLI 自动规范化）；Node 无需 `-n`，其余 kind `-n` 必填。

### 集群与系统

```bash
mutongctl cluster list
mutongctl cluster health <name>
mutongctl cluster stats <name>
mutongctl system status [-o md]
```

### 链路追踪

```bash
mutongctl trace query [--service svc] [--operation op] [--trace-id id] [--limit 100]
mutongctl trace spans <trace-id>
mutongctl trace services
```

### 身份

```bash
mutongctl auth me                             # 当前登录身份
```

### 业务拓扑

```bash
mutongctl biz apps [--team "交易平台组"] [--business-unit xxx] [-n ns]   # --team 短标志 -T，--business-unit 短标志 -b
mutongctl biz graph [--business-unit xxx] [--team xxx]
mutongctl biz calls                               # 业务调用边
mutongctl biz app <app-uid>                       # 单应用详情（位置参数）
```

### 外部搜索

```bash
# GitHub Issues 搜索
mutongctl search github -q "OOMKilled" -r "kubernetes/kubernetes"
mutongctl search github -q "CrashLoopBackOff" -r "prometheus/prometheus" --state closed

# Tavily 知识库搜索
mutongctl search tavily -q "Pod CrashLoopBackOff 排查方法"
mutongctl search tavily -q "Prometheus 高基数优化" --topic general   # 无 -t 短标志
```

### 执行器（危险操作需 --confirm；execute/approve/toggle/diagnose-and-execute 需 admin 角色或 --admin-key）

```bash
mutongctl exec status
mutongctl exec audit [--action xxx] [--fingerprint fp] [--namespace ns] [--auto-executed true]

# 14 种操作类型（与 models/executor 常量一致）
mutongctl exec execute --action restart_pod --target <pod> -n default --confirm
mutongctl exec execute --action delete_pod --target <pod> -n default --confirm
mutongctl exec execute --action scale_deployment --target <deploy> -n default --replicas 3 --confirm
mutongctl exec execute --action scale_workload --target <sts> -n default --kind StatefulSet --replicas 3 --confirm
mutongctl exec execute --action rollout_restart --target <deploy> -n default --confirm
mutongctl exec execute --action rollout_undo --target <deploy|sts> -n default [--revision 3] --confirm   # Deployment/StatefulSet；DaemonSet 拒绝
mutongctl exec execute --action create_hpa --target <deploy> -n default --confirm
mutongctl exec execute --action update_hpa --target <deploy> -n default --confirm
mutongctl exec execute --action update_deployment_image --target <deploy> -n default --image nginx:1.25 --container-name nginx --confirm
mutongctl exec execute --action update_resource_limits --target <deploy> -n default --target-cpu 500 --target-memory 512 --confirm
mutongctl exec execute --action update_configmap|update_secret|update_annotations|update_labels --target <name> -n default --confirm

# 审批与自动模式（批准即执行；toggle on 后后续告警自动执行修复）
mutongctl exec approve <audit-id> --confirm
mutongctl exec toggle --auto-mode on|off --confirm
mutongctl exec diagnose-and-execute --fingerprint <fp> --confirm   # autoMode 开启时可能直接执行
```

> `exec approve` 的 409 三种语义：已执行成功 / 已作废（告警已恢复）/ 已被他人审批。
> execute 可选 `--kind/--fingerprint/--expected-generation/--min-replicas/--max-replicas` 等完整计划字段。
> `create_hpa`/`update_hpa` 未传 `--min-replicas/--max-replicas/--target-cpu` 时执行器回落默认值（min 1 / max 5 / CPU 50%）；ConfigMap/Secret 的 data、注解/标签明细经 `--config-data`/`--annotations`/`--labels`（k=v 对）提交。

### 终端（⚠️ 仅人类交互）

```bash
mutongctl terminal --pod <name> -n default [-c container] [--cluster default-cluster] [--shell /bin/sh]
mutongctl terminal namespaces                     # 可进入的命名空间（白名单）
mutongctl terminal pods -n <ns>
mutongctl terminal containers -n <ns> --pod <name>
```

> WebSocket 携带登录 token；命名空间受服务端白名单限制。⚠️ 已知缺陷：交互终端数据平面绕过 WebSocket 帧协议，当前不可用（评估报告 P1-7），请用 Web 终端；namespaces/pods/containers 发现子命令正常。`--cluster` 参数服务端不消费（仅审计记录）。

### 统计

```bash
mutongctl stats overview                          # {resources,alerts,inspection}
mutongctl stats sync
mutongctl stats total                             # 资源总数
mutongctl stats backfill                          # 触发关系回填（后台任务）
```

### Shell 补全

```bash
source <(mutongctl completion bash)
source <(mutongctl completion zsh)
source <(mutongctl completion powershell)
mutongctl completion fish | source
```

---

## 三、输出格式

### 四种输出模式

| 模式 | 触发 | 适用场景 |
|------|------|---------|
| **JSON** | 默认 / `-o json` | 程序解析、管道 jq、Agent 调用 |
| **Table** | `-o table` | 人类终端查看（真实对齐表格） |
| **Markdown** | `-o md` | Agent 对话渲染、文档嵌入 |
| **YAML** | `-o yaml` | 配置导出 |

### 示例

```bash
# 表格（终端，需显式 -o table）
mutongctl alert list --severity critical -o table

# Markdown（Agent 推荐）
mutongctl system status -o md

# JSON + jq 管道
mutongctl list pods -o json | jq '.[] | .label'

# 默认 JSON（无需 -o）
mutongctl alert list | jq '.[].fingerprint'
```

---

## 四、Agent 使用指南

### Skill 调用

Agent 可通过 OpenCode Skill `mutongctl` 自动调用平台全功能：

```yaml
# 单一 skill 覆盖所有操作，AI Agent 通过 mutongctl 子命令完成:

# 数据获取: mutongctl list|get|alert list|diagnose run|logs|metrics -o json
# 诊断分析: mutongctl diagnose run|retro timeline|retro causal-chain -o json
# 拓扑查询: mutongctl topo get|search|biz apps|biz graph -o json
# 系统状态: mutongctl system status|cluster health -o json（debug-info 仅本地信息，不联网）
```

### 典型排查流程

```bash
# 1. 连通性验证（debug-info 仅本地信息，不联网）
mutongctl system status -o json

# 2. 发现告警
mutongctl alert list -n production -o json

# 3. 一键诊断（自动编排上下文）
mutongctl diagnose run --fingerprint <fp> -o json

# 4. 验证指标
mutongctl metrics resource Pod --name nginx -n production -o json

# 5. 查看日志
mutongctl logs pod nginx -n production --tail 50

# 6. 展示历史案例
mutongctl retro search "OOMKilled" -o md

# 7. 搜索外部知识库（社区经验/已知 Bug）
mutongctl search github -q "OOMKilled" -r "kubernetes/kubernetes"
mutongctl search tavily -q "Kubernetes OOMKilled 排查"
```

### 错误处理

所有错误使用 `[ERROR]/[CONTEXT]/[HINT]` 格式，Agent 可据此自动修复：

```
[ERROR] 认证失败 (exit_code=3)
[CONTEXT] server=http://localhost:8888, auth_source=env:MUTONG_TOKEN
[HINT] 运行 'mutongctl auth login' 重新登录，或设置 MUTONG_TOKEN / --token
```

---

## 五、退出码

| 退出码 | 含义 |
|--------|------|
| 0 | 成功 |
| 1 | API 错误 |
| 2 | 参数错误 |
| 3 | 认证失败 |
| 4 | 网络错误 |
| 5 | 资源不存在 |

---

## 六、构建

```bash
just build-cli-mac    # macOS 本地构建
just build-cli        # 跨平台构建（linux+darwin）
just test-cli         # 运行全部 CLI 测试
just all-cli          # 测试 + 构建
```

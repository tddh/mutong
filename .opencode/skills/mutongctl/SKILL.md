---
name: mutongctl
description: 通过 mutongctl CLI 操作重明（Mutong）AIOps 平台，覆盖 K8s 资源查询、告警管理、AI 诊断、巡检复盘、日志指标等运维任务。
---

# mutongctl — 重明 AIOps 平台 CLI

`mutongctl` 是重明（Mutong / 牧童）AIOps 平台的命令行工具，通过 HTTP 调用后端 API。

**使用方式**：直接在终端执行 `mutongctl <command>`。Agent 调用时自动使用 `-o json` 获取结构化数据，链式组合多个命令完成复杂排查。

**配置**：`mutongctl auth login` 启动浏览器 OAuth2 设备授权流程（RFC 8628）：显示 8 位设备码并打开批准页，登录后批准即自动获取 PAT 保存到 `~/.mutong/tokens.json`（有效期 1 天，过期重新登录）。也可通过 `--token` 或 `MUTONG_TOKEN` 环境变量手动提供 PAT。

## 命令速查

### 认证登录
```bash
mutongctl auth login [-s <server-url>]
```
启动浏览器 OAuth2 设备授权流程，批准后自动保存 PAT（1 天有效期）。

### 资源查询
```bash
mutongctl list pods [-n namespace] [--page 1] [--page-size 500] [-o json]
mutongctl list nodes|deployments|statefulsets|daemonsets|services [-n ns]
mutongctl get pod <name> -n namespace
mutongctl get node <name>
```

### 拓扑查询
```bash
mutongctl topo get <uid> --depth 2 [-o json]
mutongctl topo search --name "nginx" [--namespace ns]   # 服务端模糊匹配前 10 条；-n 是 --name 短标志
mutongctl topo suggest -q <keyword> [-n ns]
mutongctl topo edges|metadata|define
```

### 告警管理
```bash
mutongctl alert list [-S severity] [--namespace ns] [--resource-type Pod] [--node-name n1] [--status firing] -o json
mutongctl alert get <fingerprint> -o json
mutongctl alert suppression -o json
mutongctl alert sources|health
```

### AI 诊断
```bash
mutongctl diagnose run --fingerprint <fp> -o json
mutongctl diagnose run -f <fp> --namespace ns --resource-kind Pod --resource-name nginx   # -f 必填
mutongctl diagnose rerun --fingerprint <fp>
mutongctl diagnose status
mutongctl diagnose tools
mutongctl diagnose mcp <tool> -a key=value     # exec 类工具需 admin，只产提案
mutongctl diagnose chat context -f <fp>       # flag 名为 --alert-fingerprint（-f）
mutongctl diagnose chat ask --session-id <id> --message "问题"
mutongctl diagnose chat sessions|session-get <id>|by-alert <fp>|session-delete <id>|close <id>
```

### 巡检
```bash
mutongctl inspect run -o json
mutongctl inspect report -o json
mutongctl inspect list [--start RFC3339] [--end RFC3339] [--limit 20] [--offset 0]   # 缺省近 7 天
mutongctl inspect get <id>|compare <id1> <id2>|trend --days 30
mutongctl inspect rules list|create|update <id>|delete <id> --confirm|toggle <id> --enabled=true
```

### 复盘
```bash
mutongctl retro generate <fingerprint>
mutongctl retro list [-S severity] [--page 1] [--page-size 20] [--namespace ns] [--keyword kw]
mutongctl retro get <fingerprint>
mutongctl retro export <fingerprint>
mutongctl retro search "关键词" [--fault-type xxx] [--resource-kind Pod] [--limit 20] -o json
mutongctl retro timeline <fingerprint> -o json
mutongctl retro causal-chain <fingerprint> -o json
mutongctl retro update <fingerprint> --root-cause "..." --resolution "..." --confirm
mutongctl retro resource <resource-uid> [--limit 10]
```

### 日志
```bash
mutongctl logs pod <name> -n <ns> [--container c] [--tail 100] [--since 15m]   # -n 必填
mutongctl logs search "关键词" [-n ns] [--since 1h] [--max 50]
mutongctl logs errors|warn|info [-n ns] [--since 1h]
```

> `--since` 接受分钟数或 15m/1h/2d，CLI 换算为服务端整数分钟。

### 指标
```bash
mutongctl metrics resource <Pod|Node|Deployment|...> --name <name> [-n ns] -o json   # kind 大小写不敏感；Node 免 -n
mutongctl metrics timeseries --expr "PromQL" --start <ts> --end <ts> --step 60   # 仅 admin
mutongctl metrics catalog|health
```

### 集群与系统
```bash
mutongctl cluster list|health <name>|stats <name>
mutongctl system status -o json
```

### 业务拓扑
```bash
mutongctl biz apps [--business-unit xxx] [--team xxx] [-n ns]   # -b/--business-unit，-T/--team
mutongctl biz graph [--business-unit xxx] [--team xxx]
mutongctl biz calls
mutongctl biz app <app-uid>                 # 位置参数
```

### 执行器（危险操作需 --confirm；execute/approve/toggle/diagnose-and-execute 需 admin 或 --admin-key）
```bash
mutongctl exec execute --action restart_pod|scale_deployment|... --target <name> --confirm   # 13 种动作
mutongctl exec audit [--action xxx] [--fingerprint fp]
mutongctl exec status
mutongctl exec approve <audit-id> --confirm      # 批准即执行
mutongctl exec toggle --auto-mode on|off --confirm
mutongctl exec diagnose-and-execute --fingerprint <fp> --confirm
```

### 统计
```bash
mutongctl stats overview
mutongctl stats sync
mutongctl stats total|backfill
```

### 链路追踪
```bash
mutongctl trace query [--service svc] [--operation op] [--trace-id id] [--limit 100]
mutongctl trace spans <trace-id>
mutongctl trace services
```

### 终端
```bash
mutongctl terminal --pod <name> -n <ns> [-c container] [--shell /bin/sh]   # 仅人类交互，携带登录 token
mutongctl terminal namespaces|pods -n <ns>|containers -n <ns> --pod <name>
```

### 身份
```bash
mutongctl auth me
```

### 环境诊断
```bash
mutongctl --version
mutongctl debug-info            # 本地构建/配置信息（不联网，无 -o）
```

### 配置管理
```bash
mutongctl config set --server <url> --namespace <ns>
mutongctl config get
mutongctl config contexts
mutongctl config use-context <name>
```

### Shell 补全
```bash
source <(mutongctl completion bash|zsh|fish)
```

## Agent 典型排查流程

```
1. mutongctl system status -o json               # 确认连通性（debug-info 仅本地信息，不联网）
2. mutongctl alert list -o json                   # 发现告警
3. mutongctl diagnose run --fingerprint <fp> -o json  # 一键诊断
4. mutongctl retro timeline <fp> -o json           # 事件时间线
5. mutongctl retro causal-chain <fp> -o json       # 因果链分析
6. mutongctl metrics resource Pod --name xxx -n ns -o json  # 验证指标
7. mutongctl retro search "关键词" -o json          # 历史案例
```

## 错误处理

所有错误使用 `[ERROR]/[CONTEXT]/[HINT]` 格式：

| 退出码 | 含义 |
|--------|------|
| 0 | 成功 |
| 1 | API 错误 |
| 2 | 参数错误 |
| 3 | 认证失败 |
| 4 | 网络错误 |
| 5 | 资源不存在 |

## 输出格式

| 模式 | 触发 | 适用场景 |
|------|------|---------|
| JSON  | 默认 / `-o json` | Agent 调用、程序解析 |
| Table | `-o table` | 人类终端（真实对齐表格） |
| Markdown | `-o md` | 文档嵌入 |
| YAML | `-o yaml` | 配置导出 |

Agent 调用始终使用 `-o json` 获取结构化数据，链式提取字段后继续调用。

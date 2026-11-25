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
# 设置 server 地址和 token
mutongctl config set server https://mutong.example.com

# 查看当前配置
mutongctl config get

# 列出所有可用 context
mutongctl config contexts

# 多环境切换
mutongctl config set server https://mutong-staging.example.com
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

认证优先级：`auth login` (OAuth2, ~/.mutong/tokens.json) → `--token` flag → `MUTONG_TOKEN` 环境变量

### 认证登录

```bash
# 浏览器设备授权登录（推荐）
mutongctl auth login [-s <server-url>]

# 手动 PAT
mutongctl --token mtp_xxx alert list
```
启动 OAuth2 设备授权流程（RFC 8628）：CLI 显示 8 位设备码并打开浏览器批准页，登录后确认客户端与权限并批准，CLI 自动轮询获取 PAT 保存到 `~/.mutong/tokens.json`（有效期 1 天，过期后重新 `auth login`）。`--no-browser` 只打印 URL 不开浏览器。

也可通过 `--token` flag 或 `MUTONG_TOKEN` 环境变量手动提供 PAT（Personal Access Token，可经 `/api/auth/tokens` API 创建）。`auth logout --revoke` 会按 token 类型走服务端撤销（PAT 走 `/api/auth/tokens`，旧 refresh token 走 `/oauth2/revoke`）。

### 全局标志

| 标志 | 简写 | 说明 | 默认值 |
|------|------|------|--------|
| `--server` | `-s` | Mutong 服务地址 | `http://localhost:8888` |
| `--token` | `-t` | 认证 Token | 配置文件或环境变量 |
| `--output` | `-o` | 输出格式: json/table/md/yaml | TTY=table, 管道=json |
| `--verbose` | `-v` | 详细输出 (-v 环境信息, -vv 请求详情) | false |
| `--no-color` | — | 禁用颜色输出 | 管道自动 true |
| `--confirm` | — | 确认危险操作 | false |
| `--admin-key` | — | 管理员密钥（executor 等危险操作需要） | 环境变量 `MUTONG_ADMIN_KEY` 或配置文件 |

### 环境诊断

```bash
# 版本信息
mutongctl --version

# 环境诊断（Agent 排查第一步）
mutongctl debug-info [-o json]    # server / token来源 / 连通性
```

---

## 二、命令速查

### 资源查询

```bash
# 列出资源
mutongctl list pods [-n namespace]
mutongctl list nodes
mutongctl list deployments [-n namespace]
mutongctl list statefulsets [-n namespace]
mutongctl list daemonsets [-n namespace]
mutongctl list services [-n namespace]

# 获取资源详情
mutongctl get pod <name> -n namespace
mutongctl get node <name>

# 拓扑查询
mutongctl topo get <uid> --depth 2
mutongctl topo search --kind Pod --name "nginx-*"
```

### 告警

```bash
# 列出活跃告警
mutongctl alert list [--severity critical] [--namespace production] [-o json]
mutongctl alert list -o md | less    # Markdown 表格

# 获取告警详情
mutongctl alert get <fingerprint> [-o json]

# 查看抑制状态
mutongctl alert suppression
```

### AI 诊断

```bash
# 一键诊断（后端自动编排上下文采集 + LLM 分析）
mutongctl diagnose run --fingerprint <fp> [-o json]

# 查看诊断引擎状态
mutongctl diagnose status
```

**说明**：`diagnose run` 后端自动并行采集拓扑快照、指标、日志、历史案例，LLM 综合分析后返回结构化结果（根因 + 影响 + 建议）。

### 巡检

```bash
mutongctl inspect run                     # 触发巡检
mutongctl inspect report                  # 最新报告
mutongctl inspect list
mutongctl inspect get <report-id>
mutongctl inspect compare <id1> <id2>
mutongctl inspect trend --days 30
```

### 复盘

```bash
mutongctl retro generate <fingerprint>        # 生成复盘报告
mutongctl retro list --severity critical --page 1
mutongctl retro get <fingerprint>
mutongctl retro export <fingerprint> > report.md
mutongctl retro search "Pod OOMKilled"        # 混合检索历史案例
mutongctl retro timeline <fingerprint>        # 事件时间线
mutongctl retro causal-chain <fingerprint>    # 因果链分析
```

### 日志

```bash
mutongctl logs pod <name> -n default --tail 100
mutongctl logs search "OOMKilled" -n production --since 1h
mutongctl logs errors -n default --since 30m
```

### 指标

```bash
mutongctl metrics resource Pod --name nginx -n production [-o md]
mutongctl metrics resource Node --name node-1
mutongctl metrics timeseries --expr "rate(cpu[5m])" --start 1700000000 --end 1700003600 --step 60
```

### 集群与系统

```bash
mutongctl cluster list
mutongctl cluster health <name>
mutongctl cluster stats <name>
mutongctl system status [-o md]
```

### 业务拓扑

```bash
mutongctl biz apps [--team "交易平台组"]
mutongctl biz graph [--businessUnit "core"]
```

### 外部搜索

```bash
# GitHub Issues 搜索
mutongctl search github -q "OOMKilled" -r "kubernetes/kubernetes"
mutongctl search github -q "CrashLoopBackOff" -r "prometheus/prometheus" --state closed

# Tavily 知识库搜索
mutongctl search tavily -q "Pod CrashLoopBackOff 排查方法"
mutongctl search tavily -q "Prometheus 高基数优化" -t general
```

### 执行器（危险操作需 --confirm，支持 13 种操作类型）

```bash
mutongctl exec status
mutongctl exec audit --action restart_pod

# 13 种操作类型
# execute 实际 flag 仅：--action/-a、--target、--namespace/-n、--reason/-r、--risk、--replicas、--output/-o（另需全局 --confirm）
mutongctl exec execute --action restart_pod --target <pod> -n default --confirm
mutongctl exec execute --action delete_pod --target <pod> -n default --confirm
mutongctl exec execute --action scale_deployment --target <deploy> -n default --replicas 3 --confirm
mutongctl exec execute --action rollout_restart --target <deploy> -n default --confirm  # 滚动重启 Deployment
mutongctl exec execute --action rollout_undo --target <deploy> -n default --confirm  # 回滚到上一版本（CLI 暂不支持指定 revision）
mutongctl exec execute --action create_hpa --target <deploy> -n default --confirm  # 未传明细时用默认 min 1 / max 5 / CPU 50%
mutongctl exec execute --action update_hpa --target <deploy> -n default --confirm
mutongctl exec execute --action update_configmap --target <cm> -n default --confirm  # data 明细需走 API
mutongctl exec execute --action update_secret --target <secret> -n default --confirm  # data 明细需走 API
mutongctl exec execute --action update_resource_limits --target <deploy> -n default --confirm  # limits/requests 明细需走 API
mutongctl exec execute --action update_deployment_image --target <deploy> -n default --confirm  # image 明细需走 API
mutongctl exec execute --action update_annotations --target <deploy> -n default --confirm  # 注解明细需走 API
mutongctl exec execute --action update_labels --target <deploy> -n default --confirm  # 标签明细需走 API
```

> **参数限制**：`execute` 只暴露 `--action`/`--target`/`--namespace`/`--reason`/`--risk`/`--replicas`/`--output`（见 `cmd/mutongctl/exec/execute.go`），**没有** `--min`/`--max`/`--cpu`/`--data`/`--cpu-limit`/`--mem-limit`/`--image`/`--ann`/`--label` 等 flag。HPA 的 min/max/CPU、ConfigMap/Secret 的 data、容器镜像、资源 limits/requests、注解/标签、rollout revision 等明细参数需通过 API `POST /api/v1/executor/execute` 提交完整 ExecutionPlan；`create_hpa`/`update_hpa` 未传明细时执行器回落默认值（min 1 / max 5 / CPU 50%）。

### 终端（⚠️ 仅人类交互）

```bash
mutongctl terminal --pod <name> -n default [-c container]
```

### 统计

```bash
mutongctl stats overview
mutongctl stats sync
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
| **Table** | TTY 默认 | 人类终端查看 |
| **Markdown** | `-o md` | Agent 对话渲染、文档嵌入 |
| **JSON** | 管道 / `-o json` | 程序解析、管道 jq |
| **YAML** | `-o yaml` | 配置导出 |

### 示例

```bash
# 表格（终端）
mutongctl alert list --severity critical

# Markdown（Agent 推荐）
mutongctl system status -o md

# JSON + jq 管道
mutongctl list pods -o json | jq '.[] | select(.status=="Running") | .name'

# 管道自动 JSON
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
# 系统状态: mutongctl debug-info|system status|cluster health -o json
```

### 典型排查流程

```bash
# 1. 环境诊断
mutongctl debug-info -o json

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
[HINT] 运行 'mutongctl config set token <your-token>' 重新设置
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

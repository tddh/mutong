# 日志接入方案：Elasticsearch 8 + fluent-bit

> 状态：**路线已确认（2026-12-01 用户选定 ES 8），部署未执行**
> 编写日期：2026-12-01（同日由 OpenSearch 版改回 ES 8）
> 适用范围：tddh 测试集群（7 节点）容器日志 → mutong 日志查询 / 诊断上下文
> 前置阅读：`docs/PROJECT_ARCHITECTURE.md`、`docs/remediation-plan.md`

## 1. 结论先行

选定 **Elasticsearch 8.19.26 单节点（tf001）+ fluent-bit 5.2.1 DaemonSet（测试集群）**，**零 Go 代码改动**。

### 1.1 路线演变记录（防止再走弯路）

| 日期 | 决策 | 依据 |
|---|---|---|
| 11-25 | 初版：ES 8 单节点（heap 512m / mem_limit 1g） | 用户要求最小资源 |
| 11-25 | 用户改选 OpenSearch，理由是「零代码改动 + 省资源」 | 当时判断 `compatibility.override_main_response_version` 可过 v8 客户端握手 |
| 12-01 | 源码核实：**该判断不成立**。`go-elasticsearch/v8@v8.19.4/elasticsearch.go:583` 的 `genuineCheckHeader` 硬校验 `X-Elastic-Product: Elasticsearch` 响应头；OpenSearch 全仓库 0 命中该头，兼容开关只改 `version.number`。OpenSearch 路线需 ~25 行 interceptor shim 或 ~200 行换客户端 | 实测源码 + GitHub 检索 + OpenSearch PR #814/#898 |
| 12-01 | **改回 ES 8**（用户确认） | OpenSearch 两个卖点均失效：省资源仅 ~30%（同为 JVM）、零改动被证伪；ES 8 官方支持现有客户端，tf001 available 12G 下两者内存差异无实际意义 |

### 1.2 许可结论（ELv2，已核实官方 FAQ）

ES 8 默认发行版为 Elastic License 2.0（source-available，非 OSI 开源）。三条限制：不得作为托管服务提供给第三方、不得绕过 license key、不得移除版权声明。**公司内部使用（含测试/生产）免费允许，无需授权**；在 mutong 内嵌查询也允许（外部用户不直接访问 ES API）。边界场景：将来 mutong 作为产品外售且客户可大量直接使用 ES 查询能力时需重新评估。8.16+ 另有 AGPLv3 选项，因规避 AGPL 的一贯口径不采用。依据：elastic.co/licensing/elastic-license/faq。

## 2. 环境核查结果（2026-12-01 实测）

### 2.1 tf001（ES 宿主）

| 项 | 实测值 | 是否满足 |
|---|---|---|
| 主机名 / IP | `terraform01` / `10.225.14.82/24`（ens3） | ✅ 与方案一致 |
| OS / 架构 | Ubuntu 22.04.5 LTS / x86_64 | ✅ 镜像有 amd64 |
| CPU / 内存 | 8C / 15988 MB，available **12130 MB** | ✅ 需 ~1G |
| 磁盘 | `/dev/vda1` 291G，可用 **190G**（35%） | ✅ 日志封顶 ~7G |
| `/data` | 已存在（仅 `weixin_image.jpg`），**无 `/data/elasticsearch`** | ⚠️ 需新建目录 |
| Docker | 29.7.0；运行中容器仅 `searxng` | ✅ |
| 端口占用 | 9200 / 9300 / 4318 / 16686 **全空闲**；443 归 caddy | ✅ |
| `vm.max_map_count` | **65530** | ❌ ES 要求 ≥262144 |
| swap | 无（`swapon --show` 空） | ✅ 不需 `bootstrap.memory_lock` |
| 镜像通路 | `registry-1.docker.io` 直连 **000**（不可达）；dockerd drop-in 已配 `hproxy.it.zetyun.cn:1080`，经代理取 token 成功；`docker.1panel.live` 可匿名读 `library/elasticsearch:8.19.26` manifest（amd64 在列） | ✅ 两条通路，ES 镜像已验证 |
| mutong 运行态 | `mutong.service` **disabled + inactive**；无 mutong 进程；8888 未监听；日志末条 `2026-11-25T16:16:22` 正常关闭 | ❌ 服务当前**未运行** |
| unit 现状 | `WorkingDirectory=/root/code/mutong/artifacts/`、`EnvironmentFile=.envrc.local`、`ExecStart=/bin/bash -c './mutong-linux-amd64 -c configs ... > mutong.log 2>&1'` | ⚠️ bash 包装 + 相对路径 + 无日志轮转 |
| 现有配置文件 | `artifacts/configs/config.infra.yaml`：`elasticsearch.addresses: http://localhost:9200` | ⚠️ 需改地址 |
| root crontab | `/var/spool/cron/crontabs/root` 带 **immutable 锁**（用户本人加的防篡改措施），`crontab -` 写入被拒 | ⚠️ 定时任务一律走 `/etc/cron.d/`；未经用户同意不得 `chattr -i` |

### 2.2 测试集群（fluent-bit 宿主，经 k8s-m1 / master-01）

| 项 | 实测值 | 是否满足 |
|---|---|---|
| 节点 | master-01（SchedulingDisabled）+ master-02/03 + worker-01..04，共 7 台，**全 amd64** | ✅ DaemonSet 落 6 台（master-01 不调度） |
| 版本 | k8s v1.32.3，containerd 2.0.4，Cilium CNI | ✅ |
| worker-01 余量 | requests：CPU 2525m(31%)、内存 4557Mi(29%) | ✅ 每节点 +64Mi request 无压力 |
| 已有日志采集 | **无** fluent-bit / filebeat / promtail / vector | ✅ 无冲突 |
| 已有 OTel | ns `otel-collector`：beyla DaemonSet(7) + collector Deployment(1)，logs pipeline 仅 `otlp → debug`，exporters 只有 `debug`/`kafka` | ⚠️ 现有链路**不落任何存储**，与本方案不冲突 |
| NetworkPolicy | `kubectl get netpol,cnp,ccnp -A` 全部 **No resources** | ✅ 出向不受限 |
| 节点日志 | `/var/log/pods` CRI 格式：`<RFC3339Nano> stderr F <原始行>`；master-01 上 8 个 pod 目录、71M | ✅ tail + CRI parser 可用 |
| 节点镜像加速 | containerd `docker.io` mirrors：`docker.1ms.run`(401)、`docker.1panel.live`(**200**)、`hub1.nat.tf`(502) 等 | ✅ 至少一条可用 |
| RBAC | `logging` ns 与 fluent-bit SA **不存在**（`can-i list pods` → no） | ⚠️ 需新建 |
| helm | v3.19.0 可用 | ✅ |
| 跨机连通 | master-01 → tf001 的 22 / 9100 / 443 **均 open** | ✅ 同网段可达 |

### 2.3 tf001 入向防火墙：青藤（Titan）微隔离托管，**当前为放行态**

实测 `iptables-legacy`：

```
-P INPUT ACCEPT
-A INPUT -j TT_FIREWALL_I          # 唯一托管入口
TT_FIREWALL_I → TT_WORKLOAD_local_I → TT_WEIGHT_local_{15,13,12}_I → TT_BZ_*
放行规则形如：-p tcp -m set --match-set TT_local_IdsBlHAlv_15_I4_4 src -j ACCEPT
```

**命中计数实测（关键证据）**：

| 链/规则 | 命中包数 |
|---|---|
| `TT_BZ_..CT_13_I` ESTABLISHED tcp ACCEPT | 43916 |
| `TT_BZ_..Alv_15_I` 新建 tcp 白名单 ACCEPT | **0** |
| `TT_BZ_..DrS_12_I` 黑名单 DROP（tcp/udp） | **0 / 0** |
| `INPUT` policy ACCEPT | **344 包** |

新建 TCP 连接（含跨机实测 22/9100/443）全部落到 `INPUT policy ACCEPT` 放行，白名单/黑名单均未命中。**当前策略是放行态，不是默认拒绝**，9200 大概率直接可通——待 S2 起服务后从 worker `nc -z` 实测确认（推断，未验证）。

两点澄清：

- `iptables-nft` 视角那条吓人的 `-A INPUT -p tcp -j DROP` 是**误译**：nft 原生规则为 `tcp flags syn ip hdrlength != 5 drop`（防 IP options 攻击），命中 0。
- 规则由青藤 agent 进程维护（无 systemd unit，`systemctl is-active titanagent` 显示 inactive 是假象）。**不要手写 iptables/nft 规则**（会被 agent 覆盖）；若未来策略收紧为默认拒绝，需走青藤控制台加「6 台节点 → tcp/9200」，届时是硬前置。

另（12-01 已执行的独立变更）：青藤 `ave/scanmanager`（on-exec 病毒扫描，拖慢命令约 3s/文件）经用户授权 `chmod 000` 阻断，`/etc/cron.d/scanmanager-block` 每 5 分钟压制权限防自愈还原。与本方案无耦合，回滚=删该 cron 文件 + `chmod 700`。

### 2.4 mutong 侧代码契约（已读源码）

| 位置 | 事实 |
|---|---|
| `cmd/main.go:1149` `initializeElasticsearch` | `len(addresses)==0` → 日志查询 disable；非空则建客户端 |
| `services/logsearch/es_query.go` | 唯一实现，362 行；`esapi.SearchRequest` 一处调用（`searchLogs`），其余方法都构造 DSL 后走它 |
| 查询字段 | `kubernetes.{pod_name,namespace_name,container_name}` term filter + `@timestamp` range/sort |
| 响应解析 | `parseLogEntry` 读 `@timestamp`/`level`/`message`(fallback `log`)/`kubernetes.*`/`labels.*` |
| 索引路由 | `serviceToIndex`：default `k8s-logs-*`、kafka `kafka-logs-*`、redis `redis-logs-*` |
| 消费者 | MCP 工具 `get_pod_logs_es`/`search_logs`/`get_error_logs`；诊断 `context_collector.go:254`、`engine.go:959` 取错误日志 |
| 依赖 | `go-elasticsearch/v8 v8.19.4` + `elastic-transport-go/v8 v8.9.0`，**ES 8 为官方支持路径，product-check 天然通过** |
| 测试 | `services/logsearch/` **无测试文件** |

## 3. 风险与处置

OpenSearch 版方案的「product-check 握手闸门」在 ES 8 路线下**不存在**，已删除。剩余风险：

| 风险 | 处置 |
|---|---|
| `vm.max_map_count=65530` 导致 ES 启动失败 | 宿主 `sysctl -w vm.max_map_count=262144` + `/etc/sysctl.d/99-elasticsearch.conf` 持久化（**变更项，需批准**） |
| ES 8 默认开 security（TLS+认证） | `xpack.security.enabled=false` 显式关闭（单节点内网场景）；**仅绑 `10.225.14.82`**，不绑 0.0.0.0，不开公网 |
| 9200 入向 | 当前放行态（§2.3）；S2 后跨机实测；若被拦则走青藤控制台 |
| JVM OOM | `mem_limit=1g` + `-Xms/-Xmx512m` 兜底，只杀容器不拖垮宿主 |
| 磁盘涨满 | `/etc/cron.d/` 每日删 7 天前 `k8s-logs-*`；上线后按实际索引增速调整保留天数 |
| fluent-bit 丢日志 | `db` 位点持久化到 hostPath；`Retry_Limit`；缓冲落盘 |
| 集群侧新增负载 | 每节点 request 64Mi / limit 128Mi，Burstable；6 节点合计 request 384Mi |
| mutong 未运行 | 日志接入的验收依赖 mutong 在跑 → S1 服务化为前置 |

## 4. 部署位置与形态（定稿）

```mermaid
flowchart LR
  subgraph C["tddh 测试集群（6 台可调度节点）"]
    P["/var/log/pods CRI 日志"] --> FB["fluent-bit 5.2.1 DaemonSet<br/>ns=logging<br/>req 64Mi / lim 128Mi"]
  end
  FB -->|"tcp/9200 出向<br/>当前放行态，起服务后实测"| ES
  subgraph T["tf001 10.225.14.82"]
    ES["Elasticsearch 8.19.26 单节点<br/>heap 512m / mem_limit 1g<br/>数据卷 /data/elasticsearch"]
    M["mutong（nohup，mutong 会话）<br/>config.infra.yaml → :9200"] -->|"localhost:9200"| ES
    CR["/etc/cron.d 每日删 7 天前索引"] --> ES
  end
```

| 组件 | 位置 | 关键参数 |
|---|---|---|
| Elasticsearch | tf001 docker，容器名 `elasticsearch` | `elasticsearch:8.19.26`（amd64）；`-Xms512m -Xmx512m`（`ES_JAVA_OPTS`）；`discovery.type=single-node`；`xpack.security.enabled=false`；`mem_limit=1g`；`--restart unless-stopped`；`-p 10.225.14.82:9200:9200`；`-v /data/elasticsearch:/usr/share/elasticsearch/data`（属主 1000:1000） |
| fluent-bit | 集群 ns `logging`，DaemonSet | `fluent/fluent-bit:5.2.1`；input `tail` `/var/log/pods/*/*/*.log` + CRI parser；filter `kubernetes`（kube-apiserver + RBAC）；output **`es`**（`Host 10.225.14.82`、`Port 9200`、`Logstash_Format On`、`Logstash_Prefix k8s-logs`、`Suppress_Type_Name On`、`Write_Operation create`、`Generate_ID On`、`Trace_Error On`、`Retry_Limit`）；hostPath 挂 `/var/log`、位点 db |
| 索引模板 | 复用 `scripts/init_es_template.sh`（已更新） | `ES_URL=http://10.225.14.82:9200`；**`number_of_shards: 1`、`number_of_replicas: 0`、`refresh_interval: 5s`**（单节点：多分片无并行收益只增开销；副本无处安放，置 0 使 health=green）。模板必须在**首个索引创建前**下发（S3.1 先于 fluent-bit 启动），settings 对已存在索引不生效 |
| mutong 配置 | `artifacts/configs/config.infra.yaml` | `elasticsearch.addresses: ["http://10.225.14.82:9200"]`（同宿主也可用 `localhost`；跨机验收用内网 IP） |
| 保留策略 | tf001 `/etc/cron.d/es-index-retention` | 每日删 `k8s-logs-<7天前>`（root crontab 有 immutable 锁，不可用） |

**版本依据**（实测）：ES v8.19.26 发布 2026-11-23（8.x 线最新，GitHub releases）；镜像 `docker.1panel.live/v2/library/elasticsearch/manifests/8.19.26` 已验证含 amd64。fluent-bit v5.2.1 发布 2026-11-25，`out_es` 参数含 `logstash_format`/`suppress_type_name`/`generate_id`/`write_operation`（源码 config_map 核实）。

## 5. 执行步骤（每步验收后再进下一步）

### S0 前置（✅ 已执行，2026-12-01 14:06，用户已批准）

| # | 动作 | 结果 |
|---|---|---|
| S0.1 | `sysctl -w vm.max_map_count=262144` + `/etc/sysctl.d/99-elasticsearch.conf` 持久化 | ✅ 实测 `vm.max_map_count = 262144` |
| S0.2 | `mkdir -p /data/elasticsearch && chown 1000:1000` | ✅ 目录存在、属主 ubuntu(1000) |

### S1 mutong 重启（原方式，用户 12-01 指定）

> 12-01 核查：`mutong` clum 会话已不存在（rmux 仅剩 `clum`，Nov 26 00:56 重建）；11-26 00:43 宿主全局 OOM（rmux-daemon 下 rustc 编译触发，anon-rss 4.3G），mutong 收 SIGTERM 优雅退出（日志末条 `All resources closed successfully`）。当前二进制为 Nov 25 16:41 版（sha256 fad30bb4…），晚于 11-25 16:16 的替换记录，以磁盘现状为准。

1. `session_create(host=tf001, session_name="mutong")` 重建会话（用户已指定）
2. 在该 pane 内按原方式启动（env 值不回显）：
   `cd /root/code/mutong/artifacts && set -a && . /root/code/mutong/.envrc.local && set +a && nohup ./mutong-linux-amd64 -c configs --scope-server-addr "http://10.225.14.27:4040" >> mutong-final.log 2>&1 &`
3. **验收**：全机唯一 mutong 进程；`127.0.0.1:8888` LISTEN 归属新 PID；`curl 127.0.0.1:8888/` 返回 301 → `/view/index.html`；日志出现缓存预热/拓扑同步
4. 已知限制（如实告知）：nohup 方式宿主重启/再次 OOM 后无人拉起；服务化（systemd）仍是 P0 遗留项，本轮不做

### S2 ES 起服务（~30 分钟）

1. `docker pull elasticsearch:8.19.26`（走 dockerd 代理；失败则 `docker pull docker.1panel.live/library/elasticsearch:8.19.26` 后 retag）
2. `docker run -d --name elasticsearch --restart unless-stopped --mem_limit 1g -e ES_JAVA_OPTS="-Xms512m -Xmx512m" -e discovery.type=single-node -e xpack.security.enabled=false -p 10.225.14.82:9200:9200 -v /data/elasticsearch:/usr/share/elasticsearch/data elasticsearch:8.19.26`
3. **验收**：`curl 10.225.14.82:9200` 返回 `version.number=8.19.26`、响应头含 `X-Elastic-Product: Elasticsearch`；`_cluster/health`：replicas=0 的日志索引应为 **green**（若出现 yellow 说明有索引带了副本，需查模板是否生效）
4. **跨机实测**：worker 节点 `nc -z 10.225.14.82 9200` 通（验证 §2.3 放行态推断；不通则停下，走青藤控制台）
5. 观察 10 分钟 RSS ≤1G，无 OOM 重启

### S3 索引模板 + fluent-bit 灰度（~1 小时）

1. `ES_URL=http://10.225.14.82:9200 bash scripts/init_es_template.sh`
2. 建 ns `logging` + SA + ClusterRole（get/list/watch pods、namespaces、nodes）+ Binding；**采集范围排除噪声 ns**（`kube-system`、`cilium` 相关、`kube-public`、`kube-node-lease`、`node-problem-detector`、`metallb`、`juicefs`、`cert-manager`、`local-path-storage`，以 tail `Exclude_Path` + kubernetes filter `Namespace_Exclude` 双保险；具体清单执行时按 ns 列表再过目）
3. fluent-bit DaemonSet **先限定 1 个 worker**（nodeSelector）
4. **验收**：该节点 pod Running；`_cat/indices` 出现 `k8s-logs-YYYY.MM.DD`；`_search` 按 `kubernetes.pod_name` 命中真实日志；fluent-bit 日志无 retry/error
5. 铺满 6 台（去掉 nodeSelector），复验索引与内存

### S4 mutong 接入（~10 分钟，零代码改动）

1. 改 `artifacts/configs/config.infra.yaml` 的 `elasticsearch.addresses` → `http://10.225.14.82:9200`
2. 在 `mutong` 会话内 `kill -TERM` 旧进程 → 按 S1 同一命令重新拉起（nohup 方式，无 systemd）
3. **验收**：MCP `get_pod_logs_es` / `search_logs` / `get_error_logs` 三个工具各返回真实数据；诊断结果 `RecentLogs` 非空；日志页查出任一 Pod 日志

### S5 保留与观测（~20 分钟）

1. 建 `/etc/cron.d/es-index-retention`（每日 03:30）：调 `/usr/local/bin/es-index-retention.sh`，按索引名日期删除 `k8s-logs-`、`kafka-logs-`、`redis-logs-` 中 **7 天前**的索引（`_cat/indices` 列名 → 解析 `YYYY.MM.DD` → 与 `date -d '7 days ago'` 比较 → `DELETE /<index>`；只匹配这三种前缀+日期格式，不碰其他索引）
2. **验收**：手工跑一次脚本，确认只删目标前缀的过期索引；`_cat/indices` 索引数符合预期；连续两天观察索引数稳定在 ≤7

> 保留方式取舍：不用 ILM——fluent-bit `Logstash_Format` 产出的 `k8s-logs-YYYY.MM.DD` 非 rollover 别名形态，ILM 需改造写入端；按天索引+定时删整索引是最简可靠路径（删索引是元数据操作，秒级，无 delete_by_query 的段合并开销）。保留 7 天与 11-25 方案一致，磁盘封顶 ~7G。

## 6. 回滚

| 层 | 回滚动作 | 影响 |
|---|---|---|
| fluent-bit | `kubectl -n logging delete ds fluent-bit` | 停止采集，已入索引数据保留 |
| mutong 接入 | `config.infra.yaml` 的 `addresses` 清空 → restart | `initializeElasticsearch` 自动 disable 日志查询，其余功能不受影响 |
| Elasticsearch | `docker stop elasticsearch` | 数据留在 `/data/elasticsearch`，可再起 |
| 保留 cron | 删 `/etc/cron.d/es-index-retention` | 索引不再自动删除 |
| ES 网络访问限制 | 删 `/etc/cron.d/es-firewall` + `iptables-nft -F DOCKER-USER`（或按 `/root/es-docker-user.bak.20261201` 恢复） | 恢复全内网可访问 |

**不动**：生产集群、aliyun-teleport、现有 OTel/beyla 链路、VictoriaMetrics、JuiceFS、root crontab 的 immutable 锁。

> 网络加固（2026-12-01 已执行）：ES 9200 只允许测试集群 7 个节点（10.225.14.28/29/30/31/100/101/102）+ 本机 docker-proxy（172.17.0.1），其余源 DROP。落点 **DOCKER-USER**（Docker `-p` 流量走 FORWARD，加 INPUT 无效），用 `--ctorigdst 10.225.14.82 --ctorigdstport 9200 --ctstate NEW` 精确圈定，不影响 searxng 等其他端口。脚本 `/usr/local/bin/es-access-control.sh`（幂等），`/etc/cron.d/es-firewall` 负责 `@reboot` + 每 5 分钟补齐。实测：dns-backup(10.225.14.27) 被拦、master-01 200、本机 200、写入持续（20s +289 条）。

## 7. 决策记录（2026-12-01 用户批复）

1. ✅ S0 已批准并执行完毕
2. ✅ 采集范围：**排除噪声 ns**（清单见 S3.2）
3. ✅ mutong 启动方式：**原 clum `mutong` 会话 + nohup 原方式**，不做 systemd 服务化；11-26 OOM 崩溃原因已核实（宿主全局 OOM，rustc 编译触发，mutong 优雅退出）
4. 执行模式：每步操作先给详细命令，用户审批后执行

## 8. 执行结果（2026-12-01 15:10 终验）

| 步骤 | 结果 | 证据 |
|---|---|---|
| S0 | ✅ | `vm.max_map_count=262144`（含 `/etc/sysctl.d/99-elasticsearch.conf`）；`/data/elasticsearch` 属主 1000 |
| S1 | ✅ | `mutong` 会话重建（旧会话随 11-26 OOM 丢失）；nohup 原方式启动，8888 LISTEN，healthz 200 |
| S2 | ✅ | ES 8.19.26 容器，health **green**，`X-Elastic-Product` 头在；跨机 9200 实测通（放行态推断证实）；RSS 933M/1G，0 OOM |
| S3 | ✅ | 模板 shards=1/replicas=0/refresh=5s 回读确认；fluent-bit **7/7 Running 0 重启**（含 master-01，tolerations Exists）；索引 `k8s-logs-2026.12.01` 112 万+条；ns 分布含 dg-one/k8m/otel-collector 等，噪声 ns 已排除；fluent-bit 日志 0 error |
| S4 | ✅ 配置生效 | `config.infra.yaml` → `http://10.225.14.82:9200`（备份 `.bak-es-20261201`），重启后 ES 同款 DSL 直查命中真实日志；**mutong HTTP 层验收待有效凭据**（库内 api_tokens 0 条，admin 密码已改，需用户提供密码或 mtp_ PAT） |
| S5 | ✅ | `/etc/cron.d/es-index-retention`（每日 03:30）+ `/usr/local/bin/es-index-retention.sh`；造 `k8s-logs-2026.11.20` 过期索引实测被删、当天索引保留 |

### 8.1 踩坑记录（fluent-bit 配置，均已修复并固化在 `deploy/logging/fluent-bit.yaml`；配套脚本 `deploy/logging/es-index-retention.sh`、`es-access-control.sh`、`vmagent-mutong-scrape.yaml`，看板 `deploy/grafana/mutong-dashboard.json`）

1. `Namespace_Exclude` 不是 kubernetes filter 的合法属性（被当 boolean 解析报错）→ 排除只靠 tail `Exclude_Path`
2. es output `Buffer_Size 256k` 小于 bulk 响应 → `cannot increase buffer` 刷盘失败 → 调 2M
3. kubernetes filter 默认 `Kube_Tag_Prefix=kube.var.log.containers.`（docker 路径约定），CRI 路径必须自定义 `Tag_Regex` + `Regex_Parser` + `Kube_Tag_Prefix kube.` 三件套对齐；正则已本地验证含连字符 ns/pod 名
4. liveness `/api/v1/health` 404 → SERVICE 段必须 `Health_Check On` 才注册该端点，否则探针反复杀进程
5. master-01 mirror 拉镜像 ~90KB/s 极慢 → 按用户指示从 worker-01 `ctr images export` → RGW（juicefs-sc-secret 凭据 SigV4 PUT/GET）→ m1 `ctr images import`，sha256 两端一致（d519f613…）；中转对象与两端凭据临时文件用毕已删
6. master-01 SchedulingDisabled 但 DS tolerations Exists 仍会调度；卡 Terminating 的 pod 需 force delete 让 DS 重建
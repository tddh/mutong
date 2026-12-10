# Mutong 前端 B 风格全量迁移方案

- 日期：2026-12-09
- 状态：**待审批**（用户确认「开工」后实施；git 操作另行报批）
- 范围：仅 `view/` 前端；后端 API 零改动
- 风格基准：`artifacts/ui-samples/` 各页 B 风格（暗色运维台，Linear/Better Stack 取向）
- 口径：**B2 完全体**——B 色板 + 高密度 + 左侧边栏导航，一次做完，不分试点期

---

## 1. 背景与目标

现控制台为 AntD v4 血统的浅色管理台 + GitHub 风暗色主题（#0d1117/#161b22），顶部横向导航。
用户已评审 9 个静态样例，选定 B 风格完全体。目标：

1. 暗色成为默认主题，色板换为 B（中性灰底 #08090a + 低饱和靛蓝强调 #6e79d6）
2. 导航从顶部横栏改为左侧边栏（220px），12 个入口分组直显
3. 表格/徽标/面板高密度化（行高 44→36px、卡片圆角 8px、无投影靠边框分层）
4. 清偿业务代码硬编码色值债务（可见页面约 340 处 #hex，违反本仓「模式 C」约定）
5. 浅色主题原样保留为回退，双主题切换/跨标签同步机制不变

## 2. 已核实现状（方案依据）

| 事实 | 位置 | 对方案的影响 |
|---|---|---|
| 三层 token 体系：原始层 `--pal-*`/scale → 语义层 `theme.light/dark.css` → 组件层 `components.css`（424 处 var 引用，`:where()`+`@layer`） | `view/src/styles/` | 换肤主路径是改语义层值，组件层大部分自动跟随 |
| 旧变量名转发层（`--primary-color`/`--card-radius` 等别名），16 个页面仍在引用 | `common.css:6-18` | 别名保留，B 值经语义层自动穿透，本轮不清别名 |
| 主题引导脚本由 vite 插件 head-prepend 注入，17 个入口共用；现逻辑「localStorage=dark 才设暗色」 | `vite.config.js:8-15` | 默认暗色只改这一处 + `useTheme.readAttr` 回退值 |
| 全站 19 个独立 createApp 挂载点，模块级单例 ref + MutationObserver 收敛主题 | `composables/useTheme.js` | 机制不动，只改默认值 |
| canvas/G6/force-graph 经 `readTheme()` 读 token，业务禁写字面色号（模式 C） | `styles/theme.js` | 拓扑/图表换色走现成通道；18 处 fallback 同步 |
| 导航为 sticky 顶栏，`.nav-inner` 与 `.container` 共用 `--shell-max:1760px`/`--shell-pad:clamp(...)`；「更多」下拉开合走 JS 状态 | `components.css:591-761`、`NavBar.js`、`nav.config.js` | 侧边栏化 = 架构变更，shell 契约与 3 个测试文件需重写 |
| 布局契约测试钉死：流式 shell、无死宽度（1200/1400/1600）、sticky 导航无 margin、网格整除 6 分档（2/3/6）、统计卡 clamp 流式字号 | `__tests__/layout.test.ts` | 契约重写清单见 W5；网格分档规则保留 |
| 暗色变量名必须 ⊆ 浅色；`--chart-*`/`--graph-*` 结构色必须 6 位 hex（`retrospective.js:619` 拼 `color+"10"` 造 alpha）；K8s 品牌色 #326ce5 不随主题 | `__tests__/theme.test.ts` | B 色板选值受此三条硬约束 |
| 告警抽屉已存在（`MDrawer` + `alert-drawer-panel`），徽标已走 `data-sev` 语义档 | `overlays.js`、`alerts.js`、`alerts.smoke.test.ts` | 抽屉属换肤不算新功能；徽标机制推广到其余内联色 |
| 修复状态徽章色值来自共享工具返回的 hex 字符串 | `utils/remediation-status.js`（7 处 hex） | 改为返回 `var(--st-*)`；消息串是执行器契约**不动** |
| K8s 图标 13 处 #326ce5 为品牌色（测试钉死保留），仅 default '#666' 属债务 | `topology/k8s-icons.js` | 拓扑债务从 125 修正为 ~112 |
| 硬编码色值分布（grep 实测）：alerts.js 62+5rgba、topology 系 112（除品牌）、resource-table 72、inspection-history 34、inspection.js 11、retrospective-history.css 11、remediation-status 7、login/consent/terminal 12、common.css 2、theme.js fallback 18 | 见 W4 明细 | retrospective.js / diagnosis 已 token 化（0 hex），仅抽查 |
| 隐藏页：日志/监控/追踪（`NAV_HIDDEN`），监控待 Grafana 内嵌重建 | `nav.config.js:24-46`、`docs/TODO.md` | 三页不迁移；monitoring.css 33 处 hex 留给重建 |
| CI frontend job：`bun run lint && bun run test && bun run build` | `docs/TODO.md:232` | 总验收命令 |

## 3. 裁定与前提

| # | 裁定 | 理由 |
|---|---|---|
| D1 | 浅色主题保留原样（AntD 浅色），仅暗色层换 B 值并设为默认 | 双主题 parity 测试继续有效；回退零成本；删浅色省 2–3h 但破坏切换功能，不取 |
| D2 | 侧边栏根元素沿用 `.navbar` 类名 | alerts/status 冒烟测试断言 `.navbar` 存在，沿用可免改；布局契约测试仍按新形态重写 |
| D3 | shell 改造集中在 `common.css` + `components.css` + `NavBar.js`：**body 改横向 flex**（实施修正：三种挂载形态中 topology/terminal 的导航在独立 `#vue-nav`、内容是其兄弟节点，只改 #app 覆盖不到），`#app > *:not(.navbar)` 取流式宽度 | 17 个入口 HTML 结构无需逐页重写，大幅压缩 W3 |
| D4 | 「更多」下拉取消，12 入口在侧栏分两组直显（主入口 8 + 次级 4）；`nav.config.js` 单一真源与 `NAV_HIDDEN` 机制不动 | 侧栏纵向空间足够；nav.test 下拉契约随之重写 |
| D5 | 网格分档保留 viewport 媒体查询，断点阈值整体右移侧栏宽度（约 +220px）；不引容器查询 | jsdom 契约测试可静态断言；容器查询收益小、验证成本高 |
| D6 | 密度/圆角走主题层组件 token（覆盖项变量名须已存在于 light，满足 parity）；B 暗色无投影（`--elev-*:none`），分层靠边框。**实施修正**：实测表格行高已约 36px、卡片圆角已 8px，与 B 目标一致，故不新增 --tbl-row-h、不改浅色密度 | 与现有「组件 token 引用语义层」机制一致 |
| D7 | 业务代码色值清偿目标：允许清单外 #hex 归零。允许清单 = tokens.css 原始层、theme.js fallback、k8s-icons 品牌色、隐藏三页 | 把模式 C 从注释约定升级为契约测试（W5 新增扫描） |
| D8 | **用户批准「含仪表盘图表」**：仪表盘 sparkline/严重度分布/24h 趋势/事件流/集群健康纳入本轮，全部取自真实接口（alerts.list / inspection.trend / clusters.list+health / executor.audit），**不改后端**。拓扑 minimap、⌘K 命令面板仍推迟 | 已核实数据源足以支撑上述图表；资源总数/节点/Pod/被抑制无历史存储，**不造曲线、不编 delta** |
| D9 | 三态（骨架/空/错）本轮只统一组件层样式；逐页铺设与 TODO P2「前端交互优化 8h」合并，不重复计 | 避免双重估时 |
| D10 | 抽屉宽度从 px prop 改 `min(560px, 94vw)` 流式上限 | 用户硬约束：不接受固定宽度，只允许相对单位或上限 |
| D11 | 诊断页 300px 会话栏 + flex:1 对话区、pre/code 限高 280px 原样保留 | 用户硬约束（2026-12-03） |
| D12 | 每个 W 任务独立 commit（git 操作逐次报批）；回滚 = revert 对应 commit | W1 是色值单源，revert W1 即全站配色回退 |

## 4. 目标 token 规格（B 映射表）

### 4.1 语义层暗色值（theme.dark.css，变量名全部不变）

| 变量 | 现暗色值 | B 目标值 |
|---|---|---|
| --surface-page | #0d1117 | #08090a |
| --surface-card | #161b22 | #0f1011 |
| --surface-raised | #1c2128 | #161719 |
| --surface-sunken | #0b0e13 | #0b0c0d |
| --surface-inset | #12161c | #121316 |
| --surface-hover | #1f2630 | #1c1d21 |
| --surface-selected | #162c44 | #1a1c2e |
| --surface-overlay | rgba(1,4,9,.7) | rgba(0,0,0,.55) |
| --surface-disabled | #21262d | #1c1d21 |
| --text-primary | #e6edf3 | #f7f8f8 |
| --text-secondary | #adbac7 | #d0d6e0 |
| --text-muted | #768390 | #8a8f98 |
| --text-disabled | #545d68 | #62666d |
| --text-inverse | #141414 | #08090a |
| --border-default | #30363d | #23252a |
| --border-strong | #444c56 | #3f4147 |
| --border-subtle | #21262d | #1c1d21 |
| --border-focus | #40a9ff | #6e79d6 |
| --border-split | rgba(255,255,255,.08) | rgba(255,255,255,.06) |
| --accent | #177ddc | #6e79d6 |
| --accent-hover | #3c9ae8 | #8b93e8 |
| --accent-active | #0d5ba8 | #5a65b8 |
| --accent-subtle-bg | rgba(24,144,255,.14) | rgba(110,121,214,.14) |
| --accent-subtle-bd | rgba(24,144,255,.32) | rgba(110,121,214,.32) |
| --accent-strong-fg | #69c0ff | #8b93e8 |
| --st-success-fg / --sev-pass-fg | #95de64 | #4cb782 |
| --st-warning-fg / --sev-warning-fg | #ffc53d | #f2c94c |
| --st-danger-fg / --sev-critical-fg | #ff7875 | #eb5757 |
| --st-info-fg / --sev-info-fg | #69c0ff | #5b8def |
| --sev-error-fg | #ff9c6e | #e8927c |
| --st-neutral-fg / --sev-pending-fg | #adbac7 | #8a8f98 |
| 各状态/严重度 -bg/-bd | AntD 色低透明叠加 | 改为对应新 fg 同色低透明叠加（沿用现模式，透明度不变） |
| --graph-canvas-bg | #0d1117 | #08090a |
| --graph-node-fill | #161b22 | #161719 |
| --graph-node-stroke | #30363d | #23252a |
| --graph-label | #768390 | #8a8f98 |
| --graph-edge | #444c56 | #3f4147 |
| --code-bg / --code-text | #0b0e13 / #e6edf3 | #0b0c0d / #f7f8f8 |
| --terminal-bg / --terminal-fg | #0d1117 / #e6edf3 | #08090a / #e6edf3 |
| --elev-1/2/3 | var(--sh-dark-*) | none（B 无投影，边框分层） |

### 4.2 图表 12 分类色（必须 6 位 hex，低饱和、深底可辨；实施时按对比度微调）

| token | B 值 | token | B 值 |
|---|---|---|---|
| --chart-1 | #6e79d6 | --chart-7 | #e8927c |
| --chart-2 | #4cb782 | --chart-8 | #7dc4e4 |
| --chart-3 | #f2c94c | --chart-9 | #d98cb3 |
| --chart-4 | #eb5757 | --chart-10 | #a3be8c |
| --chart-5 | #b877d9 | --chart-11 | #56b6c2 |
| --chart-6 | #5b8def | --chart-12 | #d19a66 |

### 4.3 尺寸/密度 token

| token | 位置 | 变更 |
|---|---|---|
| --nav-w: 220px / --nav-w-rail: 56px | tokens.css（主题无关尺寸） | 侧栏展开/收起宽度单源；收起态仅图标轨，开关在侧栏顶部，状态持久化 `mutong.nav.collapsed` |
| --tbl-cell-pad | 两层均保持 `var(--sp-2) var(--sp-3)` | **实施修正**：实测现有表格行高已约 36px（13px 字 + 8px 上下内边距），与 B 目标一致，故不新增 --tbl-row-h、不改浅色密度（D1 浅色保留原样） |
| --card-radius | 两层同为 `var(--r-3)` = 8px | **实施修正**：现值已是 8px，与 B 目标一致，无需覆盖 |
| --badge-pad | dark 层覆盖 → `1px var(--sp-2)` | 高密度徽标（浅色保持 4px 8px） |
| --btn-h | dark 层覆盖 → 30px | 浅色保持 32px |
| --panel-head-bg | dark 层覆盖 → `var(--surface-raised)` | 浅色保持渐变，暗色改平铺 |
| --shell-max / --shell-pad | 保留 1760px / clamp | 内容区软上限与流式内边距不变（硬约束） |
| --nav-height | **语义改为「导航占用的垂直空间」**：common.css 里侧栏形态 0px、窄屏 ≤900px 恢复 64px | diagnosis/terminal 既有 `calc(100vh - var(--nav-height))` 两种形态自动成立，无需逐页改写；toast 定位沿用该变量亦自动跟随 |
| 字体 | 系统字体栈不变 | 不引外部字体（离线可用）；侧栏入口 13px、brand 15px（原顶栏 pill 15px 契约随 nav.test 重写） |

## 5. 任务分解

### W1 token 层重写 + 默认暗色（5–7h）

| 项 | 内容 |
|---|---|
| 入口 | `styles/theme.dark.css`（按 §4.1/4.2 全量改值 + 组件 token 覆盖）、`styles/tokens.css`（新增 --nav-w）、`vite.config.js:8`（引导脚本：无存储记录默认设 data-theme=dark，存 light 才浅色）、`composables/useTheme.js`（readAttr 回退改 dark；**apply 改为两主题都显式写属性**，不再靠摘属性表达浅色）、`styles/theme.js`（18 处 fallback 同步 B 值） |
| 验收 | theme.test 的 parity/五类覆盖/6-hex/品牌色四条契约不改断言即绿；新 localStorage 首帧暗色无浅闪；`bun run test` 中 theme 相关用例更新后绿 |
| 风险 | 引导脚本与 useTheme 回退值必须一致，否则首帧闪烁；chart 色改值后 retrospective.js:619 alpha 拼接仍为 8 位 hex（测试钉死） |

### W2 组件层换肤（3–5h）

| 项 | 内容 |
|---|---|
| 入口 | `styles/components.css` 各分区随语义层自动换肤（424 处 var 引用），投影随 --elev:none 消失、圆角/密度经暗色组件 token 覆盖；`components/overlays.js` MDrawer 内联宽度与 `.m-drawer` 基样式均改 `min(Npx, 94vw)` 流式（D10）；`components/DataTable.js`、`primitives.js` 实测零字面色号，无需改 |
| 验收 | components.test.ts 现有断言（Icon/StatusBadge/Panel/MBtn）不改即绿；抽屉宽度随窗口伸缩 |
| 风险 | 密度变化影响 .m-tbl-wrap 滚动区与分页视觉，需目视；统计卡 clamp 字号契约不得破坏 |

### W3 侧边栏导航 + shell 改造（8–12h，架构变更，本方案即报批材料）

| 项 | 内容 |
|---|---|
| 入口 | `components/NavBar.js`：模板重写为侧栏（brand + 主组 8 项 + 次组 4 项带分组标题 + 底部主题切换/用户/登出），删除 moreOpen/popRight/alignPop/下拉桥接与全局 click/Esc/resize 监听；`nav.config.js` 不动。**shell 收口在 `styles/common.css`：body 改横向 flex**（三种挂载形态统一：标准页 #app 内含导航、topology/terminal 用独立 #vue-nav、login/consent 无导航），`#app > *:not(.navbar)` 取流式宽度，避免逐页枚举内容根类名。`styles/components.css` 导航段重写为侧栏 + 窄屏 ≤900px 退回顶部横栏。**--nav-height 语义改为「导航占用垂直空间」**（侧栏 0 / 窄屏 64px），diagnosis/terminal 既有 calc 自动成立。页面级 body/#app 的 column 复述删除：`diagnosis.css`、`topology.css`（#app height:0 改 100vh）、`terminal.css`（html/body 不再锁 height:100%）。网格断点右移侧栏宽度：m-grid-2 880→1100、统计卡 720→940 / 1280→1500 |
| 验收 | 12 入口可达、隐藏 3 项不可点（theme.test 锚点断言换选择器后保留）；内容区无死宽度；诊断页 300px+flex:1 与 pre 限高 280px 不变（D11）；窄屏折叠可用；跨页主题状态一致 |
| 风险 | 全站布局形态变更，回归面最大；网格断点右移（D5）后统计卡分档跳变点需逐页目视；topology/terminal 全高画布高度 calc 改错会出滚动条或裁切 |

### W4 页面硬编码色值清偿（19–27h）

| 页面 | 债务（实测） | 做法 | 人时 |
|---|---|---|---|
| alerts.js | 62 hex + 5 rgba + 142 处内联 style | 色值→var(--st-*/--sev-*) 或 data-sev 档；抽屉内联背景（#fafafa 等）→语义面；布局类 px 保留（定宽违反 D10 的除外） | 6–8 |
| topology 系 | index.html 59 + topology.js 48 + topo-graph.js 4（k8s-icons 13 处品牌色保留，default '#666'→token） | HTML 内静态 SVG 色→CSS 类；G6/force-graph 配置→readTheme()；品牌色不动 | 5–7 |
| resource-table | js 44 + css 28 | 同上模式 | 3–4 |
| inspection-history | css 19 + js 15 | 同上 | 2–3 |
| inspection.js 11 + retrospective-history.css 11 + remediation-status.js 7 | 29 | remediation-status 返回 color 改 `var(--st-*)`（消息串契约不动）；其测试断言同步 | 2–3 |
| login.html 9 + consent.html 2 + terminal.js 1 | 12 | 内联 style→token；xterm theme 走 tok('--terminal-*') | 1–2 |
| retrospective.js / diagnosis | 0 hex（已 token 化） | 抽查回归：alpha 拼接、G6 主题、对话区布局 | 1–2 |
| common.css | 2（log-filter-btn:hover #40a9ff） | →var(--accent-hover)；log-* 其余样式属隐藏页，仅清全局色值 | 0.5 |

验收：允许清单（D7）外业务代码 #hex 归零；各页冒烟测试绿；暗色下无旧亮色残留（目视）。

### W5 测试契约更新 + CI（4–6h，随 W1–W4 同步进行，末尾统一收口）

| 测试文件 | 处置 |
|---|---|
| theme.test.ts | useTheme 默认值断言 light→dark；NavBar 锚点选择器 .nav-links→侧栏选择器；parity/6-hex/品牌色/五类覆盖断言**保留不改** |
| layout.test.ts | 「container 与 nav-inner 同 shell 变量」→「侧栏 --nav-w + 内容区 shell 变量」新契约；「sticky 导航无 margin」→侧栏形态契约；无死宽度扫描、网格整除分档、clamp 字号断言保留（断点阈值随 D5 更新） |
| nav.test.ts | 下拉交互/样式契约（nav-pop visibility、桥接、pill 字号）整体替换为侧栏契约：分组渲染、active 态、隐藏项、窄屏折叠 |
| alerts.smoke / status.smoke / clusters.smoke | .navbar 类名沿用（D2）预期不改；跑一遍确认 |
| utils/remediation-status.test.js | color 断言 hex→var(--st-*) |
| components.test.ts | 预期不改；跑一遍确认 |
| **新增**：模式 C 扫描契约 | 扫描业务 JS/HTML 字面色值，允许清单=tokens.css/theme.js/k8s-icons 品牌/隐藏三页；防债务复发 |
| 新增：默认暗色引导契约 | 断言 vite 引导脚本含默认 dark 逻辑（静态读 vite.config.js，仿 layout.test 手法） |

验收：`bun run lint && bun run test && bun run build` 全绿（CI frontend job 同口径）。

### W6 回归验收（3–4h）

逐页清单（12 入口 + login/consent）× 双主题 × 窗口宽度无级伸缩：

- [ ] 默认暗色首帧无浅闪；切换无彩色涟漪（theming 机制）；跨标签同步
- [ ] 侧栏 12 入口 + 隐藏 3 项不可点；窄屏折叠
- [ ] 告警：徽标/抽屉/修复状态徽章（remediation 六档）暗色对比度
- [ ] 诊断：300px 会话栏 + flex:1 对话区 + 限高 280px 原样
- [ ] 拓扑/复盘 G6 画布、force-graph、终端 xterm 配色随主题；K8s 品牌色不变
- [ ] 表格密度暗 36/浅 44；统计卡分档无 5+1 落单
- [ ] 对照 artifacts/ui-samples B 风格逐页目视（用户验收）

### W7 文档同步（1–2h）

- `docs/PROJECT_ARCHITECTURE.md`：前端 shell/导航结构、主题默认值、token 规格引用本方案
- `docs/TODO.md`：「前端菜单收敛」章节导航描述更新；P2 交互优化项注明与本轮的边界（D9）
- `view/src/styles/theme.dark.css` 头注：B 色板来源与约束说明
- 本方案标记实施完成状态

## 6. 执行顺序与提交粒度

```mermaid
flowchart TD
  W1[W1 token层+默认暗色] --> W2[W2 组件层换肤]
  W1 --> W3[W3 侧边栏shell]
  W2 --> W4[W4 页面色值清偿]
  W3 --> W4
  W4 --> W5[W5 测试收口+CI绿]
  W5 --> W6[W6 回归验收]
  W6 --> W7[W7 文档同步]
```

- W5 断言更新随 W1–W4 各任务同步提交，末尾统一收口跑全量
- 每 W 独立 commit（共 7 个，git 逐次报批）；W4 内部可按页面拆子 commit
- 回滚：revert 对应 commit；revert W1 即全站配色回退（token 单源）

## 7. 估时汇总

| 任务 | 人时 |
|---|---|
| W1 token 层 + 默认暗色 | 5–7 |
| W2 组件层换肤 | 3–5 |
| W3 侧边栏 + shell（架构变更） | 8–12 |
| W4 页面色值清偿 | 19–27 |
| W5 测试契约 + CI | 4–6 |
| W6 回归验收 | 3–4 |
| W7 文档同步 | 1–2 |
| **合计** | **43–63 人时 ≈ 5.5–8 人天** |

按熟悉本仓的开发者口径；AI 辅助编码可压缩日历时间，评审与目视验收时间不缩。
不含 D8 新展示元素（若批准加入：仪表盘图表 8–16h+ 后端未核实、minimap 2–4h、⌘K 4–8h）。

## 8. 风险清单

| 风险 | 等级 | 缓解 |
|---|---|---|
| 侧边栏为架构变更，破现有布局契约 | 高 | 本方案报批；契约测试重写而非删除；D2/D3 压缩波及面 |
| chart/graph 色必须 6 位 hex（alpha 拼接） | 中 | §4.2 全 hex；theme.test 现有断言保留把关 |
| 巨型单文件（alerts 2336 行/retrospective 2670 行）回归 | 中 | 冒烟断言浅，W6 人工逐页目视兜底；按页面子 commit 可单独回滚 |
| 断点右移后网格分档跳变 | 中 | D5 统一偏移；W6 逐页检查统计卡落单 |
| 引导脚本与 useTheme 回退不一致→首帧闪烁 | 中 | W1 验收含新存储首帧检查；新增引导契约测试 |
| 密度提升后表格滚动/分页视觉变化 | 低 | W2 目视；--tbl-row-h 双主题独立可调 |
| 旧别名层遗留（16 页引用） | 低 | 本轮保留自动穿透；别名清理推迟（§9） |

## 9. 推迟项裁定

| 项 | 裁定 | 去向 |
|---|---|---|
| 仪表盘图表/事件流/集群健康 | **已实施**（用户批准「含仪表盘图表」） | 见 §10 |
| 拓扑 minimap、⌘K 命令面板 | 本轮不做 | 另立项 |
| 隐藏三页（logs/monitoring/trace）迁移 | 不做 | monitoring 随 Grafana 内嵌重建；logs/trace 随后端能力恢复 |
| 旧变量别名层清理 | 不做 | 待各页迁移语义名后另行评估 |
| 三态逐页铺设、键盘快捷键、无障碍增强 | 不做 | 并入 TODO P2「前端交互优化 8h」 |
| 浅色主题删除 | 不做（D1） | 保留为回退 |

---

**批准口径**：回复「开工」按本方案实施（默认含 D1–D12 全部裁定）；若要把 D8 新展示元素一并做，注明「含仪表盘图表」等，估时另加。git 提交逐次报批。

---

## 10. 实施结果（2026-12-09 完成）

状态：**已实施，待提交**（git 操作按 D12 逐次报批）。

### 10.1 验收命令与结果（末次编辑后实跑）

| 命令 | 结果 |
|---|---|
| `bun run lint` | **0 error**，33 warning（均为既有 no-console / one-component-per-file / 未用变量，非本轮引入） |
| `bun run test` | **16 文件 / 118 用例全绿**（迁移前 14 文件 / 89 用例） |
| `bun run build` | **✓ built in 2.14s**；产物核实注入 `t==='light'?'light':'dark'`、`--nav-w: 220px` |
| 模式 C 扫描契约 | 允许清单外业务代码 **0 处字面色号** |
| 页面级死宽度扫描 | 无 1200/1400/1600px 残留 |
| 诊断页硬约束 | 会话栏 300px + `min-width:300px` + 对话区 `flex:1` 原样；代码块 `max-height:280px` 原样 |

### 10.2 新增文件

| 文件 | 行数 | 用途 |
|---|---|---|
| `view/src/utils/dashboard.js` | 265 | 仪表盘纯聚合函数 + 取数编排（失败上抛，无 Mock） |
| `view/src/components/charts.js` | 457 | 5 个纯 SVG 图表组件（环图/柱状/集群健康/事件时间线/sparkline 统计卡） |
| `view/src/utils/dashboard.test.js` | 233 | 24 用例：空输入、跨日边界、Go 零值时间、severity 降级、resolved 口径、事件合并排序 |
| `view/src/__tests__/style-contract.test.ts` | 118 | 模式 C 色值扫描 + 默认暗色引导契约（5 用例） |

### 10.3 仪表盘数据源（全部真实接口，未改后端）

| 展示 | 数据源 | 口径 |
|---|---|---|
| 严重度环图 | `alerts.list({status:'all'})` | 近 24h **firing** 按 labels.severity 聚合；resolved 单独计数说明 |
| 每小时告警柱状 | 同上 | 按 startsAt 分桶，**含 resolved**（触发事实不因恢复消失），零填充 |
| 活跃告警卡 sparkline | 同上 | 近 24h 每小时触发数 |
| 巡检异常卡 sparkline | `inspection.trend(30)` | 每日异常数（唯一有历史存储的巡检序列） |
| 集群健康 Ready 比例 | `clusters.list` + `health` + `stats` + `live/list?kind=Node` + 逐节点 `live/get` | health 只返回 healthy/unhealthy 无节点数，故经 live 通路读 Ready condition；探测失败该行明示原因、不画假比例 |
| 最近事件 | 告警 + `inspection.list`（RFC3339 start/end）+ `executor.audit` | 三类合并倒序取前 10；修复文案复用 `deriveRemediationStatus` |
| 资源总数/节点/Pod/被抑制 | `stats.overview` | **无历史存储，不加曲线、不编 delta** |

### 10.4 实施中纠正的两处偏差

1. 资源类型徽标曾被误映射为状态色（Pod → `--st-danger-fg`，会让所有 Pod 看着都在告警），已改回分类色 `--chart-4`，并在注释写明分类色与状态色的区别。
2. 为让 grep 归零而改写的工单引用注释 `keep #5259` 已恢复原文；改由扫描器正确剥离行内/块/HTML 注释，注释中的历史色号对照不再误报。

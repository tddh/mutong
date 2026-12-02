# Project Evolution

**Mutong** (originally named **resourcemap**) started as a simple visualization tool and evolved into an AI-driven operations platform.

## Thoughts on Interaction Model (and a bit of selfishness)

In this project, I made a very conscious trade-off: **There are almost no complex operation buttons on the Web.**

Although Mutong supports 13 complex remediation operations (scaling, hot updates, HPA, version rollback, etc.), I chose not to build traditional form-based UIs. There are two reasons for this:

1. **The Professional Reason**: I believe "API-First" and "Conversational UI" are the future. Instead of forcing users to navigate complex forms and modals, the AI can simply understand intent and execute via API.
2. **The Brutally Honest Reason**: **My frontend skills are terrible.** As an SRE, I can write Go and nGQL all day, but asking me to build dozens of validated Vue forms and tweak CSS... that's just torture.

**Since I can't win that fight, I changed the battlefield:**
I encapsulated all these capabilities as APIs and handed them over to the **CLI (mutongctl)** and **AI Agents**.
* **Web UI stays minimal**: "minimal" here means **no write-operation forms**, not few pages. The UI does **observation** (Dashboard, Topology, Alerts, Inspection, Retrospective, Resource Table, Status, Clusters), **conversation** (AI Diagnosis chat), and **terminal** as a fallback; every mutation goes through APIs, driven by the CLI or AI Agents.
  > **Correction (2026-09-04)**: the navigation currently exposes 12 entries. **Monitoring, Logs and Tracing** were temporarily hidden on 2026-09-04 (page code kept, only the menu entries collapsed): the monitoring page was too crude and will be rebuilt as an embedded Grafana view; the logs page depends on an Elasticsearch backend and the tracing page on OpenTelemetry, neither of which is wired up. Evidence and follow-ups: `docs/TODO.md`, "前端菜单收敛与监控重建".
  >
  > **Implementation update**: hidden entries are no longer wrapped in comment blocks inside the NavBar template (comments survive in dev mode but are dropped by production builds, so behavior was inconsistent). Navigation is now data-driven: the single source of truth is `view/src/components/nav.config.js`, with `NAV_ITEMS` (12 entries: 8 primary + 4 collapsed into "More") and `NAV_HIDDEN` (3 entries, each recording why it was hidden and where the code lives). Restoring an entry only requires moving it back into `NAV_ITEMS` with a `group` — no template changes.
* **CLI handles the heavy lifting**: Scripts are faster than mouse clicks for senior engineers anyway.
* **AI as the UX layer**: Users speak natural language, and the AI invokes those backend APIs that I "forgot" to build buttons for.

It turns a frontend weakness into a modern, "AI-Native" architectural advantage.

## Phase 1: Resource Topology (2022)
**Core Problem**: As K8s cluster size increased, relationships between resources (Pods, Services, Ingresses) became hard to track. "Invisibility" was the biggest pain point.
**Solution**: Introduce a graph database (NebulaGraph).
* **Origin**: Wanted a global topology view rather than manual `kubectl get` queries.
* **Implementation**: Synced K8s resources to a graph database via Informer cache to enable complex relationship queries and frontend visualization.
* **Outcome**: Solved impact analysis, cascading fault tracing, and orphan resource discovery.

## Phase 2: Automation & Governance (2023)
**Core Problem**: With visibility achieved, alert storms and slow manual remediation became the next bottleneck.
**Solution**: Move from "seeing" to "acting".
* **Alert Convergence**: Implemented causal chain suppression based on topology to eliminate noise.
* **Self-Healing Executor**: Defined risk grading (Low/Medium/High) for auto/semi-auto remediation (Pod restarts, scaling, etc.).
* **Outcome**: Handled high-frequency repetitive operations and established a robust audit mechanism.

## Phase 3: AI-Assisted Diagnosis (2025)
**Core Problem**: Automation handled "what to do", but "why it broke" (root cause analysis) still relied heavily on individual tribal knowledge, making MTTR hard to reduce further.
**Solution**: Implement an AI-driven diagnosis loop.
* **Hybrid Architecture**: Designed a "Rule-based Fast Path" (low cost, deterministic) + "LLM Deep Analysis" (high flexibility) dual-path system.
* **MCP Tooling**: Encapsulated operational actions (topology search, log analysis, metrics check) as tools for LLM autonomous troubleshooting. There are now 29 tools in total — 22 diagnosis tools plus 7 execution-class proposal tools (see `services/mcp/server.go` and `services/mcp/exec_tools.go`).
* **Knowledge Retention**: Introduced pgvector + NebulaGraph hybrid retrieval to vectorize incident retrospectives for future search. (2026-12-03 addendum: this chain had never actually hit due to five stacked breaks — Eino embedding stub, assembly skip, GORM/pgvector read-write types, column dimension mismatch; after the fix a semantic recall path and optional rerank were added, and all 82 legacy vectors were backfilled. See CHANGELOG.)
* **Outcome**: Enhanced troubleshooting efficiency using AI while keeping rule-based fallbacks.

## Phase 4: Self-Healing Closed Loop (2026)
**Core Problem**: AI could pinpoint root causes and propose fixes, but the "fix" itself still required manual commands — the loop was broken between diagnosis and execution. Yet handing execution directly to an LLM carries unacceptable risk.
**Solution**: Add **execution tools** to the MCP tool server, gated by a propose-and-approve mechanism.
* **Two tool groups**:
    * **Safe group** (Pod restart, Deployment rollout restart, scaling): invocations pass through the existing gate — auto mode + diagnosis-confidence threshold — with full audit trails;
    * **Proposal group** (image change, resource limits adjustment, Pod deletion, rollout undo): the LLM can only create pending-approval proposals; these are **never auto-executed** and must be approved by a human in the UI.
* **Admission constraints**: every execution tool requires an alert fingerprint; calls without a supporting diagnosis result (no confidence score) are rejected outright, preventing the LLM from acting on nothing; duplicate pending plans for the same fingerprint are deduplicated.
* **Post-execution verification**: a successful API call does not mean the workload recovered. After every execution a background verifier polls Deployment rollout completion or new-Pod readiness (up to 4 minutes), writes the outcome back to the audit record, and surfaces it as a badge in the UI. For rollbackable actions (image change, resource limits), a failed verification **automatically restores the pre-change pod template** so self-healing cannot become self-harm; other actions are flagged for manual intervention.
* **Version rollback**: rollout undo built on ReplicaSet revision history (equivalent to kubectl rollout undo, with optional target revision) — the last missing piece of "how to back out of a bad change".
* **Auto-diagnosis persistence**: alert-triggered diagnoses are written to cache and database and automatically produce pending plans, so the UI reuses them instead of re-diagnosing on demand.
* **Real bugs fixed along the way**: alert self-suppression (suppression rules matching the alert's own fingerprint), knowledge-base actions mismatched with executor enums, slow chat diagnoses aborted by frontend timeouts, audit table losing execution parameters, etc.
* **Outcome**: a complete diagnosis → plan → approval → execution → **verification → (on failure) auto-rollback** → audit loop. The button for dangerous actions remains in human hands, while every step before it runs automatically.

---
**Summary**:
Mutong did not start with AI in mind. It followed a path of **Visibility (Topology) → Automation → Intelligence (AI Diagnosis) → Self-Healing Closed Loop**. Each step addressed a specific bottleneck in the operations workflow. And on the question of "how much execution authority to grant", the answer has always been: let AI propose, let humans decide.

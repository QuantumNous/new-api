---
name: bugfix
description: Structured single-bug investigation and fix for new-api — root cause proof, cross-layer seam check, minimal fix, and Go/DB/Web anti-regression gates. Defaults to read-only if the user only asks for diagnosis.
---

# Bug Fix Workflow (new-api)

**共享约定：** 开始前遵守根 `AGENTS.md` 与 [工作区共享执行约定](../../rules/workspacerules.md)。若用户仅要求排查/诊断，保持严格只读；技能调用不自动授权 Git 提交或生产变更。

**流程：** `PROVE ROOT CAUSE → CHECK PARALLEL SEAMS → MINIMAL FIX → VERIFICATION GATES`

---

## Phase 1: PROVE ROOT CAUSE（证因与证伪）

1. 检查 `git status`，了解当前工作区基线，不覆盖无关改动。
2. 沿真实调用链双向追踪：
   - **Web 前端**：组件状态 / `web/src/features/**` 请求参数（含省略的可选字段与 i18n）
   - **Go 网关层**：`router/` → `middleware/`（鉴权、限流、配额）→ `controller/` → `service/` → `relay/`（上游协议转换与流式/任务响应）
   - **数据与缓存层**：`model/`（GORM 查询、事务、`lockForUpdate(tx)`）→ SQLite / MySQL / PostgreSQL 差异 → Redis / 本地缓存失效
3. **先证伪再动手**：确认对端代码没有已有补偿或约束，确保问题在真实运行态可触发，避免把假阳性“修”成新回归。
4. **平行入口扫网**：检查同类逻辑是否同时存在于同步 vs 流式（SSE）、OpenAI / Claude / Gemini / Responses 等多协议适配器、任务插件（`plugins/tasks/`）以及兼容旧路径与新 `maas_*` 路径中。

---

## Phase 2: MINIMAL FIX（最小根因修复）

1. 在问题源头或共享层做最小可维护修复，不掩盖下游症状，不顺手重构无关代码。
2. 遵守项目硬规则：
   - 触及计费/配额/用量/定价时，先完整阅读 [billing.md](../../rules/billing.md)。
   - 根模块 JSON 序列化使用 `common.Marshal` / `common.Unmarshal` 等封装（`relaykit/` 内使用 `kitutil.*`）；上游可选标量字段使用指针 + `omitempty` 以保留显式零值。
   - 行锁统一使用 `lockForUpdate(tx)`，避免单库专属 SQL 或 `gorm:"default:true"` 导致跨库迁移漂移。
   - 补齐定向回归测试（遵循根 `AGENTS.md` 测试原则：优先扩展现有测试文件，使用 `testify/require` 与 `testify/assert`，不按层散落重复单测）。

---

## Phase 3: VERIFICATION GATES（补丁后置验证）

按实际改动范围执行对应门禁：

1. **Go 编译与单测**：运行受影响包的 `go test`；若改动 `relaykit/` 或 `tokenkit/`，在对应模块内执行 `GOWORK=off go build ./...`（及 `go test ./...`）。
2. **三库兼容与并发门禁**（涉及 `model/`、迁移、原始 SQL、行锁或事务时）：按根 `AGENTS.md` 在真实 SQLite、MySQL、PostgreSQL 上验证迁移幂等与查询/锁行为；无法运行全部引擎时必须明确报告阻塞项。
3. **跨端契约与前端检查**（涉及 API DTO 或 `web/` 时）：核对前后端字段名、可选字段省略行为、错误码与 i18n 键（使用 `bun` 运行相关检查/测试/构建）。
4. **Diff 自审**：检查 `git diff` 确认改动最小、无多余调试代码、未破坏他人未提交改动，执行 `gofmt`。

---

## Phase 4: REPORT

简明输出：根因证据（精确 `file:line`）、修复说明、检查过的平行入口、验证命令与结果，以及剩余风险或未覆盖项。

---
name: feature-dev
description: Plan, implement, and verify a scoped feature or refactor in new-api across Go backend, relaykit/tokenkit, database models, and React/Bun frontend. Use analysis-only design mode when implementation has not been requested.
---

# Feature Development Workflow (new-api)

**共享约定：** 开始前遵守根 `AGENTS.md` 与 [工作区共享执行约定](../../rules/workspacerules.md)。若用户只要求方案分析或技术设计，不修改业务代码；明确要求实施时再进入编码。

**流程：** `DISCOVER → DESIGN → IMPLEMENT → VERIFY`

---

## Phase 1: DISCOVER（基线与边界盘点）

1. 检查 `git status` 与相关模块源码，明确改动涉及的宿主接合点：
   - 后端分层：`router/`、`middleware/`、`controller/`、`service/`、`model/`、`relay/`、`setting/`、`pkg/`
   - 独立模块：`relaykit/`、`tokenkit/`（必须保持独立可构建，不得反向依赖根模块）
   - 任务插件：`plugins/tasks/`、`pkg/jsplugin/`
   - 前端：`web/src/features/`、`web/src/components/`、`web/src/i18n/locales/`
2. 按触发条件提前加载强制规则：
   - 触及计费/配额/价格/用量 → 必读 [billing.md](../../rules/billing.md)
   - 触及认证/会话/OAuth/Passkey/API Token → 对照根 `AGENTS.md` OWASP 要求
   - 触及前端 UI → 必读 `web/AGENTS.md` 与 [shadcn-ui](../shadcn-ui/SKILL.md)，优先复用现有业务组件
   - 触及 JS 任务插件 → 必读 `docs/plugin-api/v1.md`
   - 触及 MaaS 改造域 → 对照 [maas-platform-plan.md](../../../docs/maas-platform-plan.md) 的领域边界与不变量

---

## Phase 2: DESIGN（最小可维护方案）

复杂改动先输出精简可执行计划，覆盖：
- 数据模型与三库兼容（SQLite / MySQL / PostgreSQL）：GORM 模型、索引、迁移幂等策略、锁顺序与 `lockForUpdate(tx)`。
- 接口与协议契约：DTO 可选标量指针规则、错误码、前后端字段与省略语义、缓存失效路径。
- 计费与安全不变量（如适用）：输入边界校验、防负数/溢出、幂等键、并发预扣与结算一致性、审计日志脱敏。
- 测试与验证清单：明确要扩展的测试文件和验证命令。

---

## Phase 3: IMPLEMENT（按边界落地）

1. 遵循根 `AGENTS.md` 的现代 Go 约定（`any`、`for i := range`、`strings.Cut`、`slices.*`、`maps.Copy`、`min`/`max`、`common.*` JSON 封装等），避免单调用点无意义抽离与过深嵌套。
2. 前端遵循 `web/AGENTS.md`：优先复用已有组件；数字/货币格式化复用 `@/lib/format` 与 `@/lib/currency`，传入 `Intl.*` 的语言码必须经 `toIntlLocale` 转换；所有新增用户可见文案通过 [i18n-translate](../i18n-translate/SKILL.md) 同步全部 7 个 locale 文件。
3. 保持改动聚焦，不顺手修改与本需求无关的文件；默认不新建 `docs/` 或 `plugins/` 下的文档文件。

---

## Phase 4: VERIFY（风险分级验证）

1. **Go 后端**：`gofmt` 检查 + 定向 `go test`；若修改 `relaykit/` 或 `tokenkit/`，在模块目录运行 `GOWORK=off go build ./...`。
2. **数据库**：涉及表结构、迁移、索引、行锁或原始 SQL 时，在 SQLite、MySQL、PostgreSQL 真实实例验证全新建库 + 升级迁移 + 重复启动幂等（若某引擎环境不可用，显式记录阻塞项）。
3. **前端（`web/`）**：使用 `bun` 运行类型检查、相关单测及 `bun run build`。
4. **交付报告**：汇总变更文件、关键设计取舍、验证命令与结果、未覆盖项或后续待办。不自动执行 Git 提交或部署。

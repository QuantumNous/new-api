---
trigger: always_on
---

# 工作区共享执行约定（new-api）

本文件补充根 `AGENTS.md`，与根 `AGENTS.md` 及 `.agents/rules/billing.md` 冲突时以后两者为准。

## 范围与自主执行

- 先检查 `git status`、相关源码与项目约定。需求明确且用户已授权实施时，在授权范围内连续完成修改与验证，不在模块之间机械停顿。
- 仅在存在实质性未决架构/API/数据决策、缺失授权或不可逆外部操作时向用户澄清；先完成不依赖该决定的只读检查再提问。
- **只读边界**：仅审查或诊断时严格保持只读；用户明确要求修复或实施后才修改文件。发现范围外问题只记录证据与建议，不顺手重构。
- 沿用 `new-api` 现有技术栈（Go + Gin + GORM、React + TypeScript + Rsbuild + Bun）与分层边界，选择最小可维护改动。

## 强制门禁（与根 AGENTS.md 对齐）

- **计费/用量/定价任务**：修改或审查计费、配额、预扣/结算/退款、价格表达式或上游用量解析前，必须先完整阅读 `.agents/rules/billing.md`。
- **前端 UI 与 i18n**：改动前端页面/组件前先阅读 `web/AGENTS.md` 并复用 `.agents/skills/shadcn-ui` 已有组件；新增或修改 UI 文案使用 `.agents/skills/i18n-translate` 同步 7 种语言。
- **JS 任务插件**：改动 `plugins/tasks/` 或 `pkg/jsplugin/` 前必须阅读 `docs/plugin-api/v1.md`。
- **文档写入边界**：除非用户明确要求，不在 `docs/` 或 `plugins/` 下新建文档文件。写入较长文档时采用分段追加（先建骨架再按节写入），避免单次超长输出超时。

## Git 与已有工作保护

- 普通实施、审查或测试不自动包含 `git add`、提交、amend、推送、打标签或历史重写；仅在用户明确授权后执行对应动作。
- 获授权提交时，只暂存本任务明确文件或 hunk，严禁 `git add -A` / `git add .`，严禁把他人已暂存或既有未提交改动混入提交。
- 严禁通过 `git reset`、`git clean`、`git stash` 或覆盖式 `git checkout` 清理他人工作；需要隔离环境时优先使用独立 `git worktree`。

## 验证与外部操作

- 按风险验证受影响范围：
  - Go 后端：定向 `go test`；修改 `relaykit/` 或 `tokenkit/` 时必须在对应模块目录执行 `GOWORK=off go build ./...`。
  - 数据库兼容：涉及模型、GORM tag、迁移、原始 SQL 或行锁（必须用 `lockForUpdate(tx)`）时，按根 `AGENTS.md` 验证 SQLite、MySQL、PostgreSQL 三库兼容性。
  - 前端（`web/`）：使用 `bun` 执行类型检查、测试或 `bun run build`。
- 生产排查严格从只读开始；任何付费上游调用、生产数据写入、迁移、重启或部署均须针对精确目标获得明确授权。

## 沟通约定

- 日常交流使用中文；代码标识、日志、i18n 英文键和提交说明沿用项目约定。

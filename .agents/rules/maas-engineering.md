# MaaS Engineering Guardrails (`ext/maas/` & MaaS Web)

本规则适用于 `ext/maas/**`、`web/src/features/maas-*/**`、`web/src/routes/_authenticated/maas*/**`、`web/src/i18n/overlays/*.json` 与 `.github/workflows/maas-gate.yml`。

## 1. 多库兼容、行锁与查询安全（Backend）

- **共享行锁**：`ext/maas` 不可反向导入 `model`（会造成 `model -> ext/maas -> model` 循环依赖）。所有行锁统一调用 `ext/maas/locking.go` 中的 `lockForUpdate(tx)`，且必须通过 `tx.Dialector.Name() == "sqlite"` 判断跳过 `FOR UPDATE`（不能依赖 `common.UsingMainDatabase`，因为 `ext/maas` 单测直接打开 `*gorm.DB`）。
- **MySQL `TEXT` 64 KiB 上限**：MySQL `TEXT` 最大为 65,535 字节（strict mode 超限会触发 `Error 1406`）。任何映射 `gorm:"type:text"` 的 JSON/Schema 校验上限不得超过 `65535` 字节，且必须在创建、草稿更新与校验路径统一拦截。
- **批量 `IN (?)` 防爆**：动态拼接的 `IN (?)` 参数必须先去重并分批（每批 `<= 500`），避免触碰 SQLite/PostgreSQL 绑定变量数上限。
- **局部 `PATCH` 保真**：对含计算指纹（如 `ConfigFingerprint`）或可选 JSON 字段（如 `ExecutionConfig`、`Limits`）的实体执行局部更新时，未传入字段必须保留已存储值，禁止以 `nil`/空值覆盖导致验证证据失效。

## 2. 迁移隔离、HTTP 边界与 OWASP Step-Up

- **主从迁移隔离**：`MAAS_AUTO_MIGRATE=true` 仅允许在 `common.IsMasterNode` 时执行 `maas.MigrateMaaS`；slave 节点仅执行只读 `maas.VerifyMaaSSchema`。`new-api maas-migrate` 必须使用 `model.InitDBWithoutHostMigration()`，避免附带触发宿主全库迁移。
- **Gin 中间件扁平化**：严禁在自定义中间件内部直接调用 `userAuth(c)` 等自带 `c.Next()` 的宿主中间件，必须拆分为扁平中间件链，避免双重 `c.Next()` 执行。
- **5xx 统一脱敏**：`httpapi` 对所有 `status >= 500`（含 `503 ErrMaaSUnavailable`）必须返回通用安全文案并将底层 GORM/SQL 错误仅写入服务端日志，禁止向客户端或匿名目录透出原始驱动错误。
- **Step-Up 前置鉴权**：调用 `middleware.RequireSecurityProof` 之前，必须先校验目标资源存在性、活跃状态与调用者权限，避免无权调用者探测到 `SECURITY_PROOF_REQUIRED` 或合法用户在 403/404/409 时白白消耗一次性 proof。
- **ProjectKey 最小权限**：C01–C03 在 `principal.IsProjectKey()` 时必须对私有/未列出模型与预览能力按 `principal.Scopes` 取交集，禁止受限或零作用域 Key 枚举项目内未授权模型。

## 3. 前端状态、错误处理与 7 语种 Overlay i18n

- **精确区分 409 冲突**：处理并发版本冲突必须同时检查 `getServerErrorStatus(error) === 409` 与 `getServerErrorSources(error).some((s) => s.code === 'version_conflict')`，禁止将 `preview_revision_not_ready`、`pricing_not_ready` 等业务 409 误判为乐观锁冲突并关闭表单。
- **按权限门控查询**：管理类只读查询（如 `listProjectKeys`）必须在 React Query `enabled` 中结合前端权限位（如 `canManageKeys`）门控，避免 `developer`/`viewer` 进入页面即触发 403 报错；管理端写/发布权限 prop 默认必须为 `false`（fail-closed）。
- **Overlay JSON 结构铁律**：`web/src/i18n/overlays/{en,zh,zh-TW,fr,ja,ru,vi}.json` 所有键必须位于顶层 `"translation": { ... }` 对象内部（严禁写入 JSON 根层），且 7 种语言保持 100% 键完整。

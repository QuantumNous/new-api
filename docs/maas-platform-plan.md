# MaaS 平台改造总体方案

状态：设计与排期基线，业务尚未实施。日期：2026-10-20。

本文件把对话中确定的方案保存为项目文档。配套任务见 [P0 / P1 实施计划](superpowers/plans/2026-10-20-maas-p0-p1.md)。本轮仅新增这两份 Markdown 文档，不创建业务模型、迁移、接口、配置或前端页面，不运行供应商调用、支付、数据库迁移或部署。

文中的“新增”“修改”“验收命令”均指后续实施任务，不表示这些文件或能力已经存在。文内代码路径相对于仓库根目录 `/Users/hs/workspace/github/new-api`；参考仓库为 `/Users/hs/workspace/github/DolphinLitePark`。

## 1. 目标与改造原则

在 new-api 的 Go 网关基础上，建设面向开发者和小团队的预付费多模态 MaaS：组织与项目、项目 Key、模型产品目录、语言/图片/视频/语音调用、任务与资产、可靠计量结算及异常恢复。

采用 Go 模块化单体与可独立部署的 API / Worker 角色。保留 Gin、GORM、React、TanStack、Base UI、Tailwind、Bun 和现有国际化体系。吸收 DolphinLitePark 的领域边界，不引入另一套 NestJS 网关、销售计价引擎或资金账户权威。

必须保持：

1. 一个客户逻辑请求、多个供应商尝试；销售扣费与逐次采购成本分开记录。
2. 销售价在准入时冻结，采购价在每次 attempt 时冻结；完成后不读取当前价格重算历史应收。
3. 任务状态、交付状态、资金状态分开表达，由统一协调器推进。
4. 主数据库保存执行与账务事实；Redis、日志和报表不成为资金权威。
5. 资金预授权与预算占用分开管理；结算、释放、预算更新和分录同事务完成。
6. 未知提交结果不得盲目重发、换路由或退款；租约到期不证明供应商未接单。
7. 所有项目资源都绑定组织和项目；客户端租户参数只作为待授权选择器。
8. 保留 new-api、QuantumNous 的身份、归属、版权及其他受项目策略保护的信息。

## 2. 调研基线与证据边界

new-api 基线为 `603a5ceb55908cc24b509aca2caa6fc956c9958c`。DolphinLitePark 前次分析基线为 `d7b8faba8` 加当时工作区；编制本文时其 HEAD 已前进到 `913f69f76873b913c5ccfeb2d1854226fd2c190a`，且仍有未提交变更。后续 P0 必须重新记录参考文件的状态，不把未提交实现、默认关闭开关或测试文件的存在视为已部署、已启用或已通过验证。

| 观察 | 已有证据 | 改造决定 |
| --- | --- | --- |
| 网关已有多协议、流式及多供应商接入 | [Relay 路由](/Users/hs/workspace/github/new-api/router/relay-router.go)、[任务协议注册](/Users/hs/workspace/github/new-api/router/task-plugin-protocol-router.go) | 在宿主接合点补 MaaS 身份、准入和持久性，保留协议能力 |
| 当前 models 支持元数据通配规则 | [model_meta.go](/Users/hs/workspace/github/new-api/model/model_meta.go) | 新建严格的 MaaS 公开模型目录，旧元数据继续承担原职责 |
| 当前 Casbin 使用 sub / obj / act 三元模型 | [enforcer.go](/Users/hs/workspace/github/new-api/service/authz/enforcer.go) | 不直接改为全局 domain 模型；MaaS 另做成员归属与固定角色授权，复用权限目录和平台管理权限 |
| 现有计费会话部分状态仅在进程内，资金和令牌分步调整 | [billing_session.go](/Users/hs/workspace/github/new-api/service/billing_session.go) | P2 增加持久预授权、结算操作与分录幂等 |
| 表达式快照已有版本、请求与用量事实，但 group 字段可刷新 | [types.go](/Users/hs/workspace/github/new-api/pkg/billingexpr/types.go) | MaaS 外层商业快照冻结客户销售因子，保留旧路径语义 |
| 任务资产存储接口默认 disabled | [task_artifact_store.go](/Users/hs/workspace/github/new-api/service/task_artifact_store.go) | P3 实现私有对象存储；媒体未具备交付能力前不得对外承诺可交付 |
| DLP 有产品、修订、路由和财务事实分层 | [Prisma schema](/Users/hs/workspace/github/DolphinLitePark/apps/control-api/prisma/schema.prisma) | 借鉴边界，使用 Go 与跨库事务重新实现 |
| DLP 能力验证匹配配置指纹和有效期 | [能力验证](/Users/hs/workspace/github/DolphinLitePark/apps/control-api/src/modules/video/model-integration-profile.service.ts) | 验证证据与当前绑定、能力合同、凭据配置匹配 |
| DLP 的部分授权、持久提交受开关控制 | [模型授权](/Users/hs/workspace/github/DolphinLitePark/apps/control-api/src/modules/model-authorization/model-authorization.service.ts)、[视频提交](/Users/hs/workspace/github/DolphinLitePark/apps/control-api/src/modules/video/video-submission.service.ts) | 上线检查必须验证实际执行路径，不能只检查表和服务是否存在 |
| DLP 的 Team 不等于独立 Project | [Prisma schema](/Users/hs/workspace/github/DolphinLitePark/apps/control-api/prisma/schema.prisma) | 自建明确的项目隔离边界，不直接重命名 Team |

不复制 DLP 的 PostgreSQL 专用财务函数、advisory lock、多套镜像钱包、多前端应用或完整监管/白标组织体系。其能力表单中的模型名称推断也不沿用。

## 3. V1 范围

用户主链路：注册或登录 → 创建组织和项目 → 充值 → 创建项目 Key → 选择模型 → 在线体验或 API 调用 → 查询任务和资产 → 核对用量及账单。

| 能力 | V1 交付 | 边界 |
| --- | --- | --- |
| 语言 | Chat、Responses、SSE；保留 Anthropic / Gemini 兼容入口 | 每个模型按验证合同公布协议与参数 |
| 图像理解 | 支持的语言模型接收图片并输出文本 | operation 为 chat，不归到图片生成 |
| 图片 | 文生图、图片编辑、结果保存与下载 | 蒙版、多参考图等按模型证据开放 |
| 视频 | 文生视频、图生视频、异步查询与结果交付 | 首尾帧、参考视频等按已验证场景开放 |
| 语音合成 | TTS、已有音色、格式选择、可用时流式输出 | 不做声音克隆 |
| 语音识别 | 文件转写、语言选择、可用时返回时间戳 | 长音频按供应商能力采用任务模式 |
| 租户 | 组织、项目、成员、固定角色、项目服务 Key | 一个组织一个主资金账户；首期添加已注册用户 |
| 商业 | 充值、预授权、扣费、释放、退款、消费记录 | 预付费，不开放授信 |
| 资源控制 | 组织、项目、Key 预算、速率、并发限制 | 在途调用占用预算 |
| 运维 | 任务恢复、提交不明、交付失败、待结算与对账 | 修复必须有原因、操作者和幂等键 |

首批目标为语言 2 家供应商，图片、视频、语音各至少 1 家。具体供应商、模型修订、账号可用性和能力证据由 P0 清单冻结。未验收的旧网关能力可以保留旧入口，但不得自动加入新 MaaS 可调用目录。

后续版本再做：后付费与合同价、复杂套餐和赠金批次、多币种钱包、实时双向语音、声音克隆、音乐、GPU 调度、微调训练、Agent / 工作流 / 知识库、终端用户独立钱包、Team 和自定义权限继承。

## 4. 架构与模块

~~~mermaid
flowchart TD
    Client[开发者 / 用户控制台] --> API[Go API]
    Admin[管理控制台] --> API
    API --> Tenant[组织 / 项目 / 授权]
    API --> Catalog[产品 / 修订 / 能力 / 发布]
    API --> Admission[准入与执行协调]
    Admission --> Relay[现有 Relay / 渠道 / JS 插件]
    Relay --> Provider[模型供应商]
    Admission --> Billing[预授权 / 计量 / 结算]
    API --> DB[(主数据库)]
    Billing --> DB
    DB --> Worker[Worker / Outbox / 对账]
    Worker --> Relay
    Worker --> Storage[私有对象存储]
    API --> Storage
    API --> Redis[(Redis 缓存与限流)]
~~~

后端先沿用 router / controller / service / model 分层，以 maas_ 前缀组织新增文件；领域稳定后再评估包拆分，不在首期重排整个仓库。

| 模块 | 职责 | 主要宿主接合点 |
| --- | --- | --- |
| 租户 | 组织、项目、成员、归属与固定角色 | middleware/auth.go、service/authz/、model/main.go |
| 目录 | 产品、公开模型、不可变修订与能力 | model/model_meta.go 仅作兼容元数据来源 |
| 执行绑定 | 修订到渠道、上游模型、协议和插件版本 | model/channel.go、model/ability.go |
| 准入 | 幂等、权限、参数边界、冻结报价和资金预算占用 | relay/request_billing.go |
| 执行协调 | 逻辑 operation 与 provider attempts、同步/流式/任务 | controller/relay.go、relay/relay_task.go、model/task.go |
| 资产 | 上传确认、校验、私有访问、转存与清理 | service/task_artifact_store.go |
| 计费 | usage、charge、账户、预授权与账务操作 | service/billing_session.go、pkg/billingexpr/ |
| 恢复 | 轮询、回调、未知提交、待结算与对账 | service/task_polling.go |
| 事件 | 主事务写 outbox，Worker 执行和重试 | P2 新增通用 outbox，避免多套专用队列权威 |

relaykit 保持协议 DTO / 转换职责，tokenkit 保持计数职责；不得导入宿主的组织、数据库、权限、配置或账务包。JS 插件负责供应商协议差异，不持有资金或租户授权权威。

## 5. 领域合同

### 5.1 身份与权限

关系为 User → OrganizationMembership → Organization → Project → ProjectKey。组织角色为 owner / admin / billing / member，项目角色为 admin / developer / viewer。

组织 owner / admin 可以管理组织内项目，admin 不能转移组织所有权或提升自己为 owner。billing 仅访问组织基础信息及获准的账务接口，不默认获得项目文件或 Key。组织 member 必须有项目成员关系。项目 admin 管理本项目成员、Key 和允许范围内的模型策略；developer 可调用获准模型；viewer 只读且不可调用。

项目服务 Key 的运行身份属于组织/项目，不从创建者的个人余额或登录角色推导。created_by 仅用于审计。普通项目 Key 不得访问组织成员管理、平台管理或旧个人余额接口。平台管理通过独立的管理入口和审计完成，不把全局管理员短路直接当作普通租户访问策略。

### 5.2 产品、公开模型、修订与绑定

产品用于展示和归组；公开模型有精确、稳定的调用 ID；模型修订保存不可变能力合同；绑定确定渠道、上游模型、协议、插件版本、采购版本及当前配置指纹。

能力合同包含 input_modalities、output_modalities、operations、execution_modes、request_schema、scenario_constraints、media_constraints、billing_dimensions、usage_policy、cancellation_policy 和 schema_version。同一合同用于服务端校验、体验表单、样例和文档。

operation 统一为 chat、responses、image.generate、image.edit、video.generate、audio.synthesize、audio.transcribe；协议保留自己的入口格式。视频 text_to_video / image_to_video 等属于 scenario，不再靠模型名称猜测。

公开模型 ID 与数据库资源 ID 分开：模型资源详情使用 opaque ID，实际调用使用 public_model_id。别名解析后记录 requested_model 和 resolved_revision，供应商映射变化不能静默改变已承诺的能力。

### 5.3 分阶段发布与可调用性

生命周期、目录可见性、项目授权和实际可调用性分别表达。完整生产发布条件包括：合同有效、绑定可执行、可信能力证据未过期、销售/采购价格齐备、资金准入可用，以及该 operation 所需的交付能力可用。

P1 仅交付管理、预览和治理基础。可以保存草稿、校验合同、记录人工声明和查看阻断原因，但不能以此宣称完成真实上游验证。人工 attestation 不等于 contract_test。P2 以前 MaaS 推理明确阻断；P3/P4/P5 依次开放具备交付能力的媒体操作。即使误开配置，也不能回落到旧用户钱包执行。

### 5.4 价格、计量与账务

继续由 billingexpr 作为销售价格执行引擎。价格、单位、公式版本、请求依赖、换算与舍入进入冻结快照。token 表达式和 task usage 表达式沿用现有不同的额度换算语义，不额外叠加一套旧倍率。

只发布能够确定预授权上界的计价规范。数量、时长、分辨率、最大 token 等沿用现有公共上限并取模型能力更严格的一侧，覆盖 JSON、multipart、passthrough 和插件路径。所有额度转换使用 common/quota_math.go 中的安全工具及审计机制，不能以裸转换、NaN、溢出或负费用形成信用。

operation 是客户逻辑请求；attempt 是供应商实际尝试；usage_event 保存计量证据及归一化版本；charge_record 保存不可变销售或采购事实；ledger_entry 保存真实资金变化。客户原始销售事实一次，供应商成本按所有实际 attempt 记录，包括可计费失败。估算成本与实际成本必须标注可信度，修订追加调整记录。

预授权完成后，capture / release、预算落账、结算操作、分录和 outbox 同事务完成。项目/Key 限额是预算，不另造钱包。V1 沿用 quota 作为资金原子单位；充值原币金额和换算快照保留，前端不能用 Number 重算账务。

### 5.5 执行、交付与恢复

执行状态：admitted、dispatching、queued、running、succeeded、failed、cancel_requested、cancelled、outcome_unknown。交付状态：pending、transferring、ready、transfer_failed、expired。资金状态：reserved、settlement_pending、settled、release_pending、released、reconciliation_required。

发送上游前持久化 intent / attempt。响应不明时查询或对账，不盲目重新生成、换路由或退款。请求取消与供应商确认取消分开；客户端断流不等于供应商无消耗。SSE 已向客户输出内容后不在同一响应中拼接另一家供应商的输出。

媒体生成完成时，在同一事务保存结果事实、待转存资产和 outbox。转存失败重试转存；不重新生成。图片/视频达到约定交付条件后结算客户销售；最终无法交付按平台政策退款，但保留供应商成本。

未知提交和长期冻结需要告警、处理时限及人工决策记录，不能无限静默等待；处理时限不是自动认定失败或免费退款的依据。

### 5.6 资产

资产归属组织/项目，区分输入、参考图、蒙版、首帧、尾帧、输出、缩略图和音频。默认私有，输入与结果都有校验、保留期和删除策略。正在被任务引用的输入资产不得提前清理。

用户下载链接与供应商取源链接分开设置有效期。转存采用有界流式传输；平台代理抓取外部 URL 默认关闭，开放时限制协议、地址、重定向和响应体。平台资产与供应商专有资产分开，后者绑定账户/区域/工作空间命名空间。

## 6. 数据库全景

共 25 张核心逻辑表，另有 1 张供应商资产条件表。P1 只落地前 10 张及必要 Token 扩展；其他表按所属阶段建设，不预建空钱包或零价占位。

通用字段为 GORM 主键、公开资源 ID（适用时）、created_at / updated_at（Unix 秒）、status 和 version（需要 CAS 的聚合）。租户关系不得仅依赖客户端 ID 或全局数据库主键。JSON 使用 TEXT 兼容形式，不依赖 PostgreSQL 专有操作。

| 序号 | 表 | 主要字段与事实 | 关键约束 | 首期阶段 |
| --- | --- | --- | --- | --- |
| 1 | maas_organizations | public_id、name、owner_user_id、status、version | public_id 唯一；owner 变更事务化 | P1 |
| 2 | maas_organization_members | organization_id、user_id、role、status | org + user 唯一 | P1 |
| 3 | maas_projects | organization_id、public_id、name、status、budget_config、policy_version | public_id 唯一；查找带 org | P1 |
| 4 | maas_project_members | organization_id、project_id、user_id、role、status | project + user 唯一，父子归属验证 | P1 |
| 5 | maas_model_products | public_id、product_key、name、developer_key、recommended_model_id、status | product_key 规范化后唯一 | P1 |
| 6 | maas_catalog_models | public_id、public_model_id、model_key_hash、product_id、active_revision_id、visibility、status、legacy_metadata_id | exact public_model_id 的哈希唯一，避免三库大小写语义分歧 | P1 |
| 7 | maas_model_revisions | public_id、catalog_model_id、revision、capability_schema、schema_version、schema_hash、lifecycle | model + revision 唯一；生产合同不可变 | P1 |
| 8 | maas_endpoint_bindings | public_id、revision_id、channel_id、upstream_model、protocol、plugin_version_id、config_fingerprint、status | binding 标识唯一；按 revision/status 检索 | P1 |
| 9 | maas_capability_verifications | binding_id、operation、scenario、contract_hash、config_fingerprint、evidence_kind/ref、result、verified_at、expires_at | 证据追加；按绑定/场景/指纹/有效期查询 | P1 |
| 10 | maas_project_model_policies | organization_id、project_id、catalog_model_id、allowed_operations、limits、status、version | project + model 唯一 | P1 |
| 11 | maas_operations | 组织/项目/主体、requested_model、resolved_revision_id、payload_hash、admission_snapshot、三组状态、parent_operation_id | 公开 ID 唯一；项目/时间、恢复状态索引 | P2，媒体扩展 P3+ |
| 12 | maas_operation_attempts | operation_id、attempt_no、binding_id、凭据版本引用、provider IDs、提交状态、cost_snapshot、lease_version、next_run_at | operation + attempt_no 唯一 | P2 |
| 13 | maas_idempotency_keys | org/project、actor_scope_hash、operation、key_hash、payload_hash、operation_id、expires_at | 作用域内 key 唯一 | P2 |
| 14 | maas_usage_events | operation/attempt、source、event_key、证据引用、normalized_usage、normalization_version、completeness | 来源事件唯一，追加写入 | P2 |
| 15 | maas_charge_records | record_type、operation/attempt、price_revision、用量/价格快照、金额、原币、confidence、correction_of_id、business_key | business_key 唯一；原始销售一次；调整追加 | P2 |
| 16 | maas_price_revisions | sale/cost、target、revision、expression/version、单位、币种、换算、舍入、来源、证据、生效时间 | kind + target + revision 唯一；发布后内容不可改 | P2 |
| 17 | maas_billing_accounts | organization_id、available_quota、reserved_quota、version、status | 每组织一个主账户；条件更新防超扣 | P2 |
| 18 | maas_fund_reservations | operation_id、account_id、reserved/captured/released_quota、state、version | operation 唯一 | P2 |
| 19 | maas_budget_periods | org、scope、周期、limit/reserved/spent_quota、config_snapshot | 预算主体与周期唯一 | P2 |
| 20 | maas_budget_holds | operation_id、budget_period_id、held/settled_quota、state | operation + budget_period 唯一 | P2 |
| 21 | maas_billing_operations | business_key、operation/account、type、intent_hash、charge_ref、requested/applied_quota、state、error | business_key 唯一；相同键不同 intent 拒绝 | P2 |
| 22 | maas_ledger_entries | billing_operation、account、available/reserved 增量、余额快照、业务引用 | 分录序号唯一，追加写入 | P2 |
| 23 | maas_assets | public_id、org/project、kind/source、storage_key、MIME/size/hash、尺寸/时长、校验/交付状态、expires_at | 公开 ID 唯一；项目/状态/过期索引 | P3 |
| 24 | maas_operation_assets | operation_id、asset_id、role、position、attempt_id | 操作/资产/角色/位置唯一 | P3 |
| 25 | maas_outbox_events | event_key、aggregate、event_type、payload、state、attempts、next_run_at、lease_version | event_key 唯一；待执行索引 | P2 |
| 条件 | maas_provider_asset_bindings | asset_id、provider_namespace_hash、binding_profile_hash、provider_asset_id、state、expires_at | 资产 + 供应商命名空间 + profile 唯一 | P4，供应商需要时 |

组织 billing_account_id、绑定 cost_price_revision_id 等跨阶段引用在 P2 引入，不在 P1 伪造有效账户或价格。详细 P1 字段、API 和文件见配套任务计划。

已有表处理：

| 已有实体 | 改造 |
| --- | --- |
| users | 保持全局人员身份；不按组织复制用户 |
| tokens | P1 扩展项目凭据归属、哈希、前缀、范围、公开 ID 和 CAS 版本；旧 Key 语义保留 |
| channels / abilities | 继续管理连接和旧调度；新 MaaS 只能通过明确绑定选择 |
| models | 保持旧元数据及通配规则；不得自动转换为 MaaS 可调用合同 |
| tasks / task plugin versions | 关联 operation / attempt，复用执行与插件版本，不另建平行 Job 表 |
| 充值、支付订单 | P2 关联组织账户，用唯一账务操作入账 |
| 审计与日志 | 记录 org/project/operation/attempt；P1 优先使用已有审计 metadata，不改 LogDB schema |

## 7. API 分面

### 7.1 兼容推理

保留 /v1/models、/v1/chat/completions、/v1/responses、/v1/messages、/v1beta/models/*path、/v1/images/generations、/v1/images/edits、/v1/audio/speech、/v1/audio/transcriptions、/v1/videos 及其已有查询协议。

项目 Key 身份、模型解析、权限与资金准入必须覆盖 JSON / multipart / SSE / WebSocket / 插件协议，不能仅挂在新建接口上。P1 的 MaaS Key 在推理入口返回明确的 invocation_not_ready；/v1/models 只列出真正可调用项，因此 P1 返回空列表。旧 Key 继续走原路径。

### 7.2 平台能力 /maas/v1

| 接口 | 用途 | 阶段 |
| --- | --- | --- |
| GET /catalog/products、GET /catalog/models | 丰富目录；与兼容列表分开 | P1 |
| GET /catalog/models/:id、GET /catalog/models/:id/capabilities | 模型修订、合同、可调用状态与阻断原因 | P1 |
| POST /estimates | 费用预估、价格版本与假设，不替代最终准入 | P2 |
| POST /jobs、GET /jobs、GET /jobs/:id | 标准化异步任务；job 复用 operation 身份 | P3/P4 |
| POST /jobs/:id/cancel、POST /jobs/:id/retry | 支持时取消；满足安全条件才创建关联新请求 | P4 |
| POST /assets/upload-intents、POST /assets/:id/complete | 上传与确认校验 | P3 |
| GET /assets、GET /assets/:id、POST /assets/:id/download-url、DELETE /assets/:id | 资产查询、私有访问及清理 | P3 |
| GET /operations/:id | 请求追踪与允许公开的结果 | P2 |

异步生成要求 Idempotency-Key；同作用域相同键相同请求返回同一 operation，不同请求 409。对 SSE 只承诺防止重复执行/扣款，不承诺恢复已中断的内容。供应商回调在需要时建设独立签名/防重放入口；V1 不承诺客户回调通知服务。

### 7.3 控制台 /api/maas/v1

组织、成员、项目、项目成员、项目 Key、模型策略在 P1；预算实际执行、用量、账单、账户、充值在 P2。平台管理员的产品、模型、修订、绑定和证据入口放在 /admin 下，财务与恢复工作台随 P2+ 建设。

管理端沿用 success/message/data 响应包装，补充稳定 code/request_id。资源不可见返回 404；可见但操作无权限返回 403；版本冲突、非法生命周期和请求幂等冲突返回 409；参数不合法返回 400。兼容接口继续遵守原协议响应。

公开匿名目录只展示已公开信息；登录/项目目录使用 private, no-store，不暴露采购成本、凭据、内部上游 ID 或其他组织的价格与权限。公开平台合同以未来新增 docs/openapi/maas.json 为来源，既有 api.json / relay.json 保持兼容。

## 8. 前端页面与复用

一个 web 工程，用户端和管理端采用独立布局/导航与权限。P1 的新路径使用 /maas 和 /maas-admin，复用现有 authenticated 布局，不改旧 /pricing、/models、/keys 的合同。

| 页面组 | 页面 | 阶段 |
| --- | --- | --- |
| 租户基础 | 组织/项目切换、组织列表、成员、项目设置、项目 Key | P1 |
| 模型治理 | 模型广场、模型详情、能力预览；管理端产品/修订/绑定/证据 | P1 |
| 文本与账务 | 文本体验、工作台、用量、账户、充值、账单与调用明细 | P2 |
| 图片与资产 | 图片生成/编辑、资产库、任务详情 | P3 |
| 视频 | 视频场景工作区、恢复与交付状态 | P4 |
| 音频 | TTS 音色和试听、ASR 上传和转写 | P5 |

优先复用 components/data-table、components/dialog.tsx、components/confirm-dialog.tsx、components/copy-button.tsx、empty/loading/error-state、现有模型样例与表单模式。体验工作区明确区分操作，由合同决定参数可用性，不建立承载所有媒体业务的巨大表单。

Query key 带组织/项目；切换时取消旧请求并隔离缓存，旧请求迟到不能覆盖新项目。工作区路由懒加载。七种语言使用英文原文 flat keys；金额和普通数字复用 lib/currency、lib/format，语言参数先经过 toIntlLocale。

## 9. 阶段与依赖

| 阶段 | 工作 | 退出条件 | 粗估 |
| --- | --- | --- | --- |
| P0 | 首批范围、架构决定、schema、权限、能力、账务与 API 合同、验收矩阵 | 所有高风险边界有合同、归属和测试责任 | 1 周 |
| P1 | 10 表、项目 Key、成员权限、目录、绑定、证据与治理页面 | 可管理、可预览、能阻断越权；MaaS 推理仍不可用 | 2 周，按任务细化校正 |
| P2 | 语言、持久账务、预算、充值、outbox、实际发布与调用 | 充值→调用→结算→账单；真实三库与重复结算通过 | 3 周 |
| P3 | 资产、图片生成/编辑、转存交付 | 从输入到结果可追踪；交付重试不重复生成 | 2 周 |
| P4 | 视频、持久提交、取消、未知结果和恢复 | 发送后崩溃/响应丢失/重复回调可收敛 | 2–3 周 |
| P5 | TTS / ASR、音频资产与用量 | 输出可交付，计量与上游证据对应 | 1–2 周 |
| P6 | SDK/文档、真实通道验收、监控、迁移与灰度 | 首批组织完成真实业务与恢复验收 | 2 周 |

上述 12–16 周为 2 名 Go、1 名前端及测试/运维支持的粗估，部分工作可交叠；不是已承诺排期。P0 要按实际供应商合同和存量迁移规模修订。

## 10. 验证、迁移与运行要求

### 10.1 数据库

SQLite、MySQL >= 5.7.8、PostgreSQL >= 9.6 同时支持。禁止直接使用数据库专有函数、部分唯一索引、JSONB 或无跨库回退的锁。标准行锁使用 model/ 中的 lockForUpdate(tx)；SQLite 需要条件更新、事务写冲突处理及有界重试。

任何数据库相关实现都要在真实三种引擎验证：新库、最新发布版本代表库升级、连续两次迁移、已有数据/索引/唯一性、并发与回滚。实际用到版本专有行为时覆盖最低版本。记录引擎版本、镜像摘要、发布基线、命令与结果；不能以 mock 或 SQLite 代替另两库。影响 LogDB 共用路径时补独立日志库和 ClickHouse 验证；P1 不改其 schema，仍回归既有审计写入。

### 10.2 业务与协议

重点场景：重复提交/回调/结算、并发预算占用、改价中的长任务、多 attempt 成本、发送后崩溃、迟到结果与取消竞争、转存失败、流中断、跨组织/项目访问和缓存切换。先验证真实行为合同，再补下层边界；同一小功能不跨层堆叠重复测试。

根模块 JSON 使用 common.*；修改 relaykit / tokenkit 或公开 API 时分别运行 GOWORK=off go build ./...。后端使用 require / assert；前端使用 Vitest / RTL，运行受影响测试、typecheck、lint、build。数据库矩阵和真实供应商合同测试另行执行，不能用编译通过替代。

### 10.3 安全

P0 建立安全控制—任务—回归用例对照表；执行时确认当前稳定 ASVS。本方案编制时基线为 [OWASP ASVS 5.0.0](https://owasp.org/projects/asvs)，结合 [Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)、[Session Management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)、[Multi-Tenant Security](https://cheatsheetseries.owasp.org/cheatsheets/Multi_Tenant_Security_Cheat_Sheet.html) 与 [File Upload](https://cheatsheetseries.owasp.org/cheatsheets/File_Upload_Cheat_Sheet.html)。这些引用是实施基线，不代表已完成认证或安全验收。

项目 Key 哈希保存、只创建时返回明文。所有权转移、Key 管理等敏感操作复用现有安全验证机制，并绑定组织/项目/资源/动作/请求内容，覆盖过期和重放。浏览器变更请求服务端执行 CSRF 防护；前端隐藏按钮不能代替授权。审计不得包含可用凭据、验证码、恢复码或会话令牌。

### 10.4 存量与优化

首期新组织使用新账务，旧账户继续兼容。按账户切换资金权威，以唯一迁移分录导入余额；未完成任务、冻结额和旧订阅需要明确迁移规则，不自动折现金。同一资金不能同时由旧钱包和组织钱包扣款。

先建立平台处理耗时、TTFT、供应商成功率、排队、交付、未知提交、冻结资金账龄、待结算和成本可信度基线。按版本缓存合同/价格程序，任务按状态和 next_run_at 小批领取，媒体使用直接上传和有界转存，报表使用读投影。容量目标由 P0 基线测量确定，不在未测量时承诺吞吐量。

## 11. 本次文档交付边界

当前只交付总体方案和 P0 / P1 任务拆解。P0 / P1 的执行勾选、业务测试结果、三库兼容结果、供应商验证、价格发布和部署状态均留待后续实际实施填写，不将本文的完成视为平台功能已完成。

# MaaS 平台改造总体方案 v5.0（定稿基线）

状态为设计与排期定稿基线。2026-12-03 对齐生产实施方案 v5.0。

本文件定义 MaaS 领域模型、服务范围和阶段依赖。生产验收与回退按 v5.0 执行，P0 和 P1 的任务、接口及证据清单见配套计划。 [生产实施与扩容设计 v5.0](./scale-implementation-design.md) · [P0 / P1 实施计划 v5.0](./superpowers/plans/2026-10-20-maas-p0-p1.md)

文中的新增文件、接口和验收命令属于实施计划。代码路径以 `/Users/hs/workspace/github/new-api` 为根目录，参考仓库位于 `/Users/hs/workspace/github/DolphinLitePark`。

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

new-api 原始调研基线为 `603a5ceb55908cc24b509aca2caa6fc956c9958c`，v4.4 代码交叉审查基线为 `930be6ad5`。P0 单独确认最新正式发布的 tag 和 commit，用于生成各引擎升级夹具。DolphinLitePark 前次分析基线为 `d7b8faba8` 加当时工作区，原方案编制时记录的 HEAD 为 `913f69f76873b913c5ccfeb2d1854226fd2c190a`。P0 重新记录参考文件状态、开关和值，验收依据为实际行为与可复验结果。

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
| 商业 | 充值、预授权、扣费、释放、退款、拒付核对和消费记录 | P2 提供预付费与逐请求账单 |
| 月结与采购对账 | 客户月结对账单、供应商账单导入与采购差额处理 | P6 按主账封存客户对账单，税务开票单独确定范围 |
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

MaaS 控制面领域模型和服务放在 `ext/maas/`，与 `ext/scale/` 并列。宿主保留旧业务，只在路由、认证、权限注册、请求计费、转发和任务派发入口调用窄接口，便于持续跟随 `QuantumNous/new-api` 主仓库。保留上游 `NODE_TYPE=master`（单一主节点）与 `NODE_TYPE=slave`（常驻从节点）的既有分工，**不四向拆分 `IsMasterNode`、不重写宿主迁移主循环或 `authz/seed.go`**。宿主基础迁移、角色种子同步与上游单主定时任务由唯一 `NODE_TYPE=master` 节点承担；MaaS 增量 DDL 默认关闭（`MAAS_AUTO_MIGRATE=false`），由独立的 `new-api maas-migrate` 发布前单任务串行执行，常驻节点启动时只读核验 MaaS schema 就绪后开放 `/maas/v1` 与 `/api/maas/v1`。MaaS 平台权限通过薄钩子在 `authz.Init` 前注册，全部 `/api/maas/v1/*` 路由同步登记到 `middleware/access_token_routes.go`。前端业务功能归入 `web/src/features/maas-*`，新增翻译使用 `web/src/i18n/overlays/`。 [生产实施与扩容设计](./scale-implementation-design.md#25-p1-主库迁移权限注册与宿主就绪薄接缝方案) · [宿主迁移入口](../model/main.go#L229) · [角色初始化](../service/authz/enforcer.go#L33) · [仪表盘路由规则](../middleware/access_token_routes.go#L43)

| 模块 | 职责 | 主要宿主接合点 |
| --- | --- | --- |
| 租户 | 组织、项目、成员、项目 Key 与固定角色 | middleware/auth.go、service/authz/、宿主启动与迁移 |
| 目录 | 产品、公开模型、不可变修订与能力 | model/model_meta.go 仅作兼容元数据来源 |
| 执行绑定 | 修订到渠道、上游模型、协议和插件版本 | model/channel.go、model/ability.go |
| 准入 | 按推理动作验证身份、权限、幂等、参数、冻结报价和资金占用 | router/、relay/request_billing.go、任务插件分发 |
| 执行协调 | 逻辑 operation 与 provider attempts、同步/流式/任务 | controller/relay.go、relay/relay_task.go、model/task.go |
| 资产 | 上传确认、校验、私有访问、转存与清理 | service/task_artifact_store.go |
| 计费 | usage、charge、账户、预授权与账务操作 | service/billing_session.go、pkg/billingexpr/ |
| 恢复 | 轮询、回调、未知提交、待结算与对账 | service/task_polling.go |
| 事件 | 主事务写 outbox，Worker 执行和重试 | P2 新增通用 outbox，避免多套专用队列权威 |
| 月结与采购对账 | 封存客户对账单，导入供应商账单并审批采购更正 | P6 基于主库账务事实和供应商账单证据 |

relaykit 保持协议 DTO / 转换职责，tokenkit 保持计数职责；不得导入宿主的组织、数据库、权限、配置或账务包。JS 插件负责供应商协议差异，不持有资金或租户授权权威。

## 5. 领域合同

### 5.1 身份与权限

关系为 User → OrganizationMembership → Organization → Project → ProjectKey。组织角色为 owner / admin / billing / member，项目角色为 admin / developer / viewer。

组织 owner / admin 可以管理组织内项目，admin 不能转移组织所有权或提升自己为 owner。billing 仅访问组织基础信息及获准的账务接口，不默认获得项目文件或 Key。组织 member 必须有项目成员关系。项目 admin 管理本项目成员、Key 和允许范围内的模型策略；developer 可调用获准模型；viewer 只读且不可调用。

项目服务 Key 存在独立的 `maas_project_keys` 表，默认 90 天有效，支持 30/90/365 天及可选永不过期（`expires_at=0`，配合风险提示与定期轮换提醒）。主体包含组织、项目、项目 Key 标识和授权范围，`created_by` 仅用于审计。统一在 `TokenAuth`、`TokenAuthReadOnly`、`NativeRouteCredential`（剥离 `x-goog-api-key`/`?key=` 前）与 `TokenOrTaskArtifactAccessAuth` 四个入口先取出完整凭据再识别 `sk-maas_`。同源浏览器自带的 `new_api_has_session=1` 提示 Cookie 不构成凭据冲突，不同载体携带相同 `sk-maas_` 值按同一凭据放行；同一请求混带项目 Key 与旧 Token/PAT，或不同载体提供不同项目 Key 时拒绝。只有旧凭据的请求继续沿用原协议行为。普通项目 Key 的权限限于获准的项目动作，组织成员、平台管理和旧个人凭据继续使用各自的管理入口。

P1 的每个项目 Key 新动作都读取主库校验当前状态和授权，涵盖已升级的 Responses WebSocket 后续消息。撤销在新动作的校验之前提交时，服务器拒绝该动作。无法确认主库状态时拒绝项目动作。Redis 断连、切主或旧副本回归时仍执行这套判定，旧钱包变更为 0。项目 Key 的 Redis 快路径作为后续独立验收项，必须证明可信版本和撤销时限。

### 5.2 产品、公开模型、修订与绑定

产品用于展示和归组。公开模型有精确、稳定的调用 ID。模型修订保存不可变能力合同。P1 绑定确定渠道、上游模型、协议、插件版本及配置指纹，P2 加入采购价格修订引用。

能力合同包含 input_modalities、output_modalities、operations、execution_modes、request_schema、scenario_constraints、media_constraints、billing_dimensions、usage_policy、cancellation_policy 和 schema_version。输入和输出使用 `text`、`image`、`video`、`audio` 原子枚举，字符串表示以半角逗号分隔。同一合同用于服务端校验、体验表单、样例和文档。

operation 统一为 chat、responses、image.generate、image.edit、video.generate、audio.synthesize、audio.transcribe，协议保留自己的入口格式。绑定与项目策略保存 `operation_scenarios`，数组元素由 `operation` 和 `scenario` 两个字段组成。场景同时区分例如 `video.generate` 的 `text_to_video` 与 `image_to_video`。无需细分时显式使用 `default`。空数组拒绝，授权范围只使用显式场景。Key scopes 按模型记录同样的二元组，`allowed_operations` 若对外返回，只作为场景结果的派生字段。

公开模型 ID 与数据库资源 ID 分开：模型资源详情使用 opaque ID，实际调用使用 public_model_id。别名解析后记录 requested_model 和 resolved_revision，供应商映射变化不能静默改变已承诺的能力。

### 5.3 分阶段发布与可调用性

分别记录生命周期、目录可见性、项目授权和实际可调用性。端点绑定可声明修订的能力子集。P0-03 和 P0-04 固定声明写入及预览合同。**`maas_project_model_policies` 绑定 `(project_id, catalog_model_id)` 与 `{operation, scenario}`，不绑定 `revision_id` 或 `preview_generation`**。M02 按租户、当前选定修订所声明的场景子集校验并写入项目策略；K02 和 K04 按同一租户校验 Key scopes 为项目策略声明场景的子集。缺少有效可信证据时，符合上述条件的策略和 Key 声明仍可写入。读取 C04/M03 时，有效场景动态取 **当前修订声明 ∩ 端点绑定声明 ∩ 当前配置指纹的有效可信证据 ∩ 项目策略 ∩ 适用 Key scopes** 的交集。可信证据参与有效场景、就绪和后续发布检查。人工声明单独记录。

P1 平台管理员通过 A03 PATCH 以 `expected_version` 对草稿执行静态合同校验，成功后修订进入不可变的 `validated` 状态。A02 PATCH 以 `expected_version` CAS 设置或清除本模型的 `preview_revision_id`，只接受该模型下已静态验证的修订。A03/A06 的管理员草稿预览独立开放。

获授权的项目 C04、M02、M03 在 P1 使用明确配置的 `preview_revision_id`。预览为空时，C04/M03 返回 `preview_revision_not_ready`，M02 返回 409。当管理员将预览从 `A → B → A` 切换时，切到 B 期间动态仅对 B 支持的场景生效，切回 A 时原有项目策略自动恢复，无需全平台租户重新人工保存。预览切换不改 Key scopes 或生产 `active_revision_id`。匿名目录只使用公开视图，P2 的生产发布独立维护活动修订。

P1 的目录正向用例通过内部夹具将合成 `contract_test` 证据写入隔离测试库。证据匹配绑定、配置指纹、合同哈希、修订、操作和场景，并在固定测试时钟下有效。测试验证项目可见匹配的场景，`callable` 仍为 `false`。只有人工声明、证据失配或过期时，对应场景未就绪。夹具不经过 A05、生产接口或真实上游。

普通 P1 部署没有有效可信证据时，已获准项目仍可查看其预览修订及未就绪原因。C04 和 M03 返回空的有效场景集合，`callable=false`。匿名和未获准项目仍看不到该项目预览。P1-05 的项目 Key 鉴权验收依赖 P1-04。P1-07 及 P1-10 在没有注入可信证据夹具的实例中通过 M02 创建策略、通过 K02/K04 签发和更新项目 Key，再以获准会话和项目 Key 验证各自可访问的预览。P1-09 验收项目页的修订可见、场景为空及证据未就绪提示。 [P1 目录与预览验收](./scale-implementation-design.md#32-p1-交付租户独立项目-key-和目录治理)

P1 只交付管理、预览和治理。管理预览以 `pricing_not_ready` 表示价格尚未实施，持有效项目凭据的推理返回 `invocation_not_ready`。P1 无价格表、价格快照和采购价格修订引用。

P2 开始发布销售和采购价格修订。生产发布和路由装载按同一操作与场景校验模型声明、修订、绑定与价格快照的一致性，同时要求可信证据、可用的资金准入和经验证的交付规则。语言从 P2 开放，图片、视频和音频按 P3–P5 的能力验收依次开放。

### 5.4 价格、计量与账务

继续由 `billingexpr` 计算销售价格。价格、单位、公式版本、请求依赖、换算与舍入进入冻结快照。token 表达式和任务用量表达式各自沿用现有的额度换算语义。事前估算通过 `/maas/v1/estimates` 提供；单次调用准入时冻结客户预授权上限（`max_charge_quota`），不破坏标准单次请求 SDK 流，不引入调用中途二次报价确认。

可收收入按同一用量场景和舍入规则核算。发布时执行最坏情况防倒挂静态门禁（拦截量级误录、核对最低采购费与可达分档）。每次出站前核对已发生采购、未决尝试保留额和拟新增尝试的最坏成本不超过静态单次操作采购敞口上限（`max_cost_per_operation`），客户授权上限单独用于限制实扣。采购成本缺乏可信证据、存在未批准倒挂或超单次绝对敞口上限时拒绝发送；确认倒挂只在显式配置的补贴白名单绑定范围内放行（不引入跨租户并发原子风险预算池）。同步交付定时官方价格漂移巡检与每日毛利摘要、钱包与复式分录一致性看门狗、5 分钟卡单支付看门狗，以及面向客户的实时模型 QoS 遥测（隔离上游供应商与采购成本）。

只发布能够确定预授权上界的计价规范。数量、时长、分辨率、最大 token 等沿用现有公共上限并取模型能力更严格的一侧，覆盖 JSON、multipart、passthrough 和插件路径。所有额度转换使用 common/quota_math.go 中的安全工具及审计机制，不能以裸转换、NaN、溢出或负费用形成信用。

operation 是客户逻辑请求；attempt 是供应商实际尝试；usage_event 保存计量证据及归一化版本；charge_record 保存不可变销售或采购事实；ledger_entry 保存真实资金变化。客户原始销售事实一次，供应商成本按所有实际 attempt 记录，包括可计费失败。估算成本与实际成本必须标注可信度，修订追加调整记录。

预授权完成后，扣费或释放、预算落账、结算操作、分录和 outbox 同事务完成。项目和 Key 限额记入所属组织的预算。支付回调验签后持久化接收，按原支付对象及已确认资金变动幂等处理。V1 沿用 `quota` 作为资金最小单位，保存充值原币金额及换算快照，账务由服务端计算。

流式计量按绑定和协议跨帧保留可信字段。终态、字段累计语义及权威零值均按绑定合同解释。流尾缺失时只估算已获准且可观察的缺项，保存算法版本与证据来源。仍无法计价的部分按冻结时限核对，迟到证据以业务键追加。 [P2 实施与验收](./scale-implementation-design.md#33-p2-先交付资金权威定价防倒挂与恢复再开放语言) · [收费、退款与拒付](./scale-implementation-design.md#41-收费退款与拒付)

### 5.5 执行、交付与恢复

执行状态：admitted、dispatching、queued、running、succeeded、failed、cancel_requested、cancelled、outcome_unknown。交付状态：pending、transferring、ready、transfer_failed、expired。资金状态：reserved、settlement_pending、settled、release_pending、released、reconciliation_required。

发送上游前持久化 intent / attempt。响应不明时查询或对账，不盲目重新生成、换路由或退款。请求取消与供应商确认取消分开；客户端断流不等于供应商无消耗。SSE 已向客户输出内容后不在同一响应中拼接另一家供应商的输出。

媒体生成完成时，在同一事务保存结果事实、待转存资产和 outbox。转存失败重试转存；不重新生成。图片/视频达到约定交付条件后结算客户销售；最终无法交付按平台政策退款，但保留供应商成本。

未知提交和长期冻结需要告警、处理时限及人工决策记录，不能无限静默等待；处理时限不是自动认定失败或免费退款的依据。

### 5.6 资产

资产归属组织/项目，区分输入、参考图、蒙版、首帧、尾帧、输出、缩略图和音频。默认私有，输入与结果都有校验、保留期和删除策略。正在被任务引用的输入资产不得提前清理。

用户下载链接与供应商取源链接分开设置有效期。转存采用有界流式传输；平台代理抓取外部 URL 默认关闭，开放时限制协议、地址、重定向和响应体。平台资产与供应商专有资产分开，后者绑定账户/区域/工作空间命名空间。

### 5.7 客户月结与供应商采购对账

客户月结从主库账务事实生成。按组织、记账期、币种和版本封存账单 ID、明细、金额、业务时区、截止水位和内容摘要。下载读取封存版本。后续销售冲抵记入开放账期并关联原记录，支付退款和拒付按支付分录核对。税务开票的范围和排期单独确定。

供应商采购对账支持账单导入、汇总或逐尝试匹配、未匹配项和差额审批。按供应商账户、账期和导入批次去重，保留原币和证据。获批更正仅追加采购分录。Doris 从账务事实构建读投影，单独验收归档重建与回退。 [P6 实施合同](./scale-implementation-design.md#37-p6-交付月结供应商采购对账灰度与存量迁移) · [Kafka 和 Doris 验收](./scale-implementation-design.md#53-kafka-和-doris-分析投影)

## 6. 数据库全景

下表列出 26 张 P0–P5 核心逻辑表和 1 张按需交付的供应商资产表。P1 只交付前 11 张，包含独立的 `maas_project_keys`。其余 15 张核心表按所属阶段建设。P6 的月结快照和采购对账存储在 P6 编码前冻结。

通用字段为 GORM 主键、公开资源 ID（适用时）、created_at / updated_at（Unix 秒）、status 和 version（需要 CAS 的聚合）。租户关系不得仅依赖客户端 ID 或全局数据库主键。JSON 使用 TEXT 兼容形式，不依赖 PostgreSQL 专有操作。

| 序号 | 表 | 主要字段与事实 | 关键约束 | 首期阶段 |
| --- | --- | --- | --- | --- |
| 1 | maas_organizations | public_id、name、owner_user_id、status、version | public_id 唯一；owner 变更事务化 | P1 |
| 2 | maas_organization_members | organization_id、user_id、role、status | org + user 唯一 | P1 |
| 3 | maas_projects | organization_id、public_id、name、status、budget_config、policy_version | public_id 唯一；查找带 org | P1 |
| 4 | maas_project_members | organization_id、project_id、user_id、role、status | project + user 唯一，父子归属验证 | P1 |
| 5 | maas_model_products | public_id、product_key、name、developer_key、recommended_model_id、status | product_key 规范化后唯一 | P1 |
| 6 | maas_catalog_models | public_id、public_model_id、model_key_hash、product_id、preview_revision_id、active_revision_id、visibility、status、legacy_metadata_id | 精确模型 ID 的哈希唯一。预览与生产发布指针分离，均指向同模型的已验证修订并通过 version CAS 更新 | P1 |
| 7 | maas_model_revisions | public_id、catalog_model_id、revision、capability_schema、schema_version、schema_hash、lifecycle | model + revision 唯一，静态验证后的合同不可变 | P1 |
| 8 | maas_endpoint_bindings | public_id、revision_id、channel_id、upstream_model、protocol、plugin_version_id、operation_scenarios、config_fingerprint、status | binding 标识唯一，声明的场景是对应修订的子集，按 revision/status 检索 | P1 |
| 9 | maas_capability_verifications | binding_id、operation、scenario、contract_hash、config_fingerprint、evidence_kind/ref、result、verified_at、expires_at | 证据追加；按绑定/场景/指纹/有效期查询 | P1 |
| 10 | maas_project_model_policies | organization_id、project_id、catalog_model_id、operation_scenarios、limits、status、version | project + model 唯一；不绑定修订/代数，读取时与当前选定修订、绑定及证据动态求交 | P1 |
| 11 | maas_project_keys | public_id、organization_id、project_id、name、key_hash、key_prefix、scopes、status、expires_at、version、created_by | 公开 ID 与哈希唯一，查询按组织与项目限定，scopes 按模型保存操作与场景 | P1 |
| 12 | maas_operations | 组织/项目/主体、requested_model、resolved_revision_id、payload_hash、admission_snapshot、三组状态、parent_operation_id | 公开 ID 唯一；项目/时间、恢复状态索引 | P2，媒体扩展 P3+ |
| 13 | maas_operation_attempts | operation_id、attempt_no、binding_id、凭据版本引用、provider IDs、提交状态、cost_snapshot、lease_version、next_run_at | operation + attempt_no 唯一 | P2 |
| 14 | maas_idempotency_keys | org/project、actor_scope_hash、operation、key_hash、payload_hash、operation_id、expires_at | 作用域内 key 唯一 | P2 |
| 15 | maas_usage_events | operation/attempt、source、event_key、证据引用、normalized_usage、normalization_version、completeness | 来源事件唯一，追加写入 | P2 |
| 16 | maas_charge_records | record_type、operation/attempt、price_revision、用量/价格快照、金额、原币、confidence、correction_of_id、business_key | business_key 唯一；原始销售一次；调整追加 | P2 |
| 17 | maas_price_revisions | sale/cost、target、revision、expression/version、单位、币种、换算、舍入、来源、证据、生效时间 | kind + target + revision 唯一；发布后内容不可改 | P2 |
| 18 | maas_billing_accounts | organization_id、available_quota、reserved_quota、version、status | 每组织一个主账户；条件更新防超扣 | P2 |
| 19 | maas_fund_reservations | operation_id、account_id、reserved/captured/released_quota、state、version | operation 唯一 | P2 |
| 20 | maas_budget_periods | org、scope、周期、limit/reserved/spent_quota、config_snapshot | 预算主体与周期唯一 | P2 |
| 21 | maas_budget_holds | operation_id、budget_period_id、held/settled_quota、state | operation + budget_period 唯一 | P2 |
| 22 | maas_billing_operations | business_key、operation/account、type、intent_hash、charge_ref、requested/applied_quota、state、error | business_key 唯一；相同键不同 intent 拒绝 | P2 |
| 23 | maas_ledger_entries | billing_operation、account、available/reserved 增量、余额快照、业务引用 | 分录序号唯一，追加写入 | P2 |
| 24 | maas_assets | public_id、org/project、kind/source、storage_key、MIME/size/hash、尺寸/时长、校验/交付状态、expires_at | 公开 ID 唯一；项目/状态/过期索引 | P3 |
| 25 | maas_operation_assets | operation_id、asset_id、role、position、attempt_id | 操作/资产/角色/位置唯一 | P3 |
| 26 | maas_outbox_events | event_key、aggregate、event_type、payload、state、attempts、next_run_at、lease_version | event_key 唯一；待执行索引 | P2 |
| 条件 | maas_provider_asset_bindings | asset_id、provider_namespace_hash、binding_profile_hash、provider_asset_id、state、expires_at | 资产 + 供应商命名空间 + profile 唯一 | P4，供应商需要时 |

组织的 `billing_account_id`、绑定的 `cost_price_revision_id` 与价格快照在 P2 引入。支付事件收件箱的落库方案在 P2 冻结。P1 通过明确的就绪状态表达阶段边界。字段、API 和文件归属见配套计划。 [P1 数据库合同](./superpowers/plans/2026-10-20-maas-p0-p1.md#2-p1-数据库合同)

已有表处理：

| 已有实体 | 改造 |
| --- | --- |
| users | 保持全局人员身份；不按组织复制用户 |
| tokens | 表结构、索引与约束变动仅按既有宿主迁移合同执行。MaaS 使用独立表，个人凭据接口继续限定到该表管理的资源。 |
| channels / abilities | 继续管理连接和旧调度；新 MaaS 只能通过明确绑定选择 |
| models | 保持旧元数据及通配规则；不得自动转换为 MaaS 可调用合同 |
| tasks / task plugin versions | 关联 operation / attempt，复用执行与插件版本，不另建平行 Job 表 |
| 充值、支付订单 | P2 关联组织账户，用唯一账务操作入账 |
| 审计与日志 | 记录 org/project/operation/attempt；P1 优先使用已有审计 metadata，不改 LogDB schema |

## 7. API 分面

### 7.1 兼容推理

保留 /v1/models、/v1/chat/completions、/v1/responses、/v1/messages、/v1beta/models/*path、/v1/images/generations、/v1/images/edits、/v1/audio/speech、/v1/audio/transcriptions、/v1/videos 及其已有查询协议。

按动作登记 JSON、multipart、SSE、WebSocket 业务消息、Gemini 预分发和运行时插件的提交及资源读取。P1 模型列表须先完成项目 Key 认证、撤销校验和混合凭据检查。对通过检查的项目 Key，`GET /v1/models` 保留现有协议选择顺序和各自的空列表格式。P0-01、P0-04 将各凭据载体和响应加入动作矩阵，P1-04、P1-10 按分支验收。 [宿主协议选择](../router/relay-router.go#L25) · [宿主响应格式](../controller/model.go#L306)

| 入口与选择顺序 | P1 空列表响应 |
| --- | --- |
| `/v1/models` 优先识别同时存在的 `x-api-key` 和 `anthropic-version` | Anthropic，`{"data":[],"first_id":"","last_id":"","has_more":false}` |
| `/v1/models` 次选 `x-goog-api-key` 或查询参数 `key`，以及固定为 Gemini 的 `/v1beta/models` | Gemini，`{"models":[],"nextPageToken":null}` |
| `/v1/models` 默认分支，以及固定为 OpenAI 的 `/v1beta/openai/models` | OpenAI，`{"success":true,"data":[],"object":"list"}` |

`/v1/models/:model` 对有效项目 Key 返回 JSON 404。`/v1/realtime` 在协议升级前以 HTTP 503 返回 `invocation_not_ready`。其他推理动作以各协议的错误形状返回 `invocation_not_ready`，上游调用与旧钱包变更均为 0。Responses 的每个新动作单独核验权限。P2 起，开放的推理动作在出站前核验当前项目授权、参数、价格与资金占用。资源查询执行当前授权，新增预授权为 0。

### 7.2 平台能力 /maas/v1

| 接口 | 用途 | 阶段 |
| --- | --- | --- |
| GET /catalog/products、GET /catalog/models | 丰富目录；与兼容列表分开 | P1 |
| GET /catalog/models/:id、GET /catalog/models/:id/capabilities | 按公共或项目视图返回模型、合同与阻断原因，P1 项目 C04 使用预览修订 | P1 |
| POST /estimates | 费用预估、价格版本与假设，不替代最终准入 | P2 |
| POST /jobs、GET /jobs、GET /jobs/:id | 标准化异步任务；job 复用 operation 身份 | P3/P4 |
| POST /jobs/:id/cancel、POST /jobs/:id/retry | 支持时取消；满足安全条件才创建关联新请求 | P4 |
| POST /assets/upload-intents、POST /assets/:id/complete | 上传与确认校验 | P3 |
| GET /assets、GET /assets/:id、POST /assets/:id/download-url、DELETE /assets/:id | 资产查询、私有访问及清理 | P3 |
| GET /operations/:id | 请求追踪与允许公开的结果 | P2 |

异步生成要求 Idempotency-Key；同作用域相同键相同请求返回同一 operation，不同请求 409。对 SSE 只承诺防止重复执行/扣款，不承诺恢复已中断的内容。供应商回调在需要时建设独立签名/防重放入口；V1 不承诺客户回调通知服务。

### 7.3 控制台 /api/maas/v1

组织、成员、项目、项目成员、项目 Key 和模型策略在 P1。预算实际执行、用量、逐请求账单、账户与充值在 P2。平台管理员的产品、模型、修订、绑定和证据入口放在 `/admin` 下，财务与恢复工作台随 P2 及后续阶段建设。P6 增加客户对账单下载与供应商采购对账操作，接口在 P6 编码前冻结。

管理端沿用 success/message/data 响应包装，补充稳定 code/request_id。资源不可见返回 404；可见但操作无权限返回 403；版本冲突、非法生命周期和请求幂等冲突返回 409；参数不合法返回 400。兼容接口继续遵守原协议响应。

目录接收浏览器会话的短期 Access Token（`Authorization: Bearer`）或项目 Key。无显式凭据时只提供公共视图，无效或不支持的显式凭据按鉴权合同拒绝。Refresh Cookie 和会话提示 Cookie 不参与目录认证。项目选择参数仅用于定位，后端验证组织、项目和目录视图权限。登录和项目目录使用 `Cache-Control: private, no-store`，过滤采购成本、凭据、内部上游 ID 与其他租户的权限和价格。公开平台合同以未来新增的 `docs/openapi/maas.json` 为来源，既有 `api.json` 和 `relay.json` 保持兼容。 [宿主会话合同](./authentication.md#鉴权模型)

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
| 月结与采购对账 | 客户对账单下载、供应商账单导入和差额处理 | P6 |

优先复用 components/data-table、components/dialog.tsx、components/confirm-dialog.tsx、components/copy-button.tsx、empty/loading/error-state、现有模型样例与表单模式。体验工作区明确区分操作，由合同决定参数可用性，不建立承载所有媒体业务的巨大表单。

Query key 带组织/项目；切换时取消旧请求并隔离缓存，旧请求迟到不能覆盖新项目。工作区路由懒加载。七种语言使用英文原文 flat keys；金额和普通数字复用 lib/currency、lib/format，语言参数先经过 toIntlLocale。

## 9. 阶段与依赖

| 阶段 | 工作 | 退出条件 | 粗估 |
| --- | --- | --- | --- |
| P0 | 范围与证据、schema 与迁移、能力与预览、身份与 API、账务与恢复、验收矩阵六项合同 | 六项具名签核，隔离三库可连接。冻结单主+`maas-migrate` 迁移分工、LogDB 同库防误配、边缘 Nginx 回退、OpenAPI、策略解绑与动态场景交集、四入口凭据提取与独立 CI 门禁 `maas-gate.yml` | 1 周 |
| P1 | 部署 `maas-gate.yml` 独立门禁。交付组织、项目、成员、独立项目 Key、目录、绑定、证据与治理界面 | 真实三库迁移与 A/B 升级对照、LogDB 同库防误配、宿主三项路由/权限/scope 契约、无可信证据声明及预览、动态场景交集、四入口凭据提取、多协议空列表、T09/K02 PAT 拒绝、无 MFA Key 立即撤销及边缘回退均通过。推理出站与旧钱包变更为 0 | 2 周，按任务细化校正 |
| P2 | 不可变销售与采购价格、静态防倒挂门禁、语言、持久账务、预算、全历史组织充值及撤销、商业巡检看门狗、客户 QoS 遥测、outbox 和恢复 | 真实绑定通过充值、准入、调用、结算、账单核对与三项商业巡检，三库、价格与敞口、SSE 计量及重复结算用例通过 | 3 周 |
| P3 | 资产、图片生成/编辑、同步生图防重与转存交付 | 从输入到结果可追踪；交付重试不重复生成；无幂等键同步等待超时不触发 SDK 504 自动重试 | 2 周 |
| P4 | 视频、持久提交、取消、未知结果、恢复与强制短 TTL 状态缓存 | 发送故障和重复回调可收敛，短 TTL 缓存+singleflight 保护 4 核 PG 读预算，客户轮询新增的供应商查询为 0 | 2–3 周 |
| P5 | TTS / ASR、音频资产与用量 | 输出可交付，计量与上游证据对应 | 1–2 周 |
| P6 | SDK 与文档、真实通道与跨能力演练、客户月结、采购对账、监控、存量迁移与客户灰度 | 首批组织完成真实业务，封存账单可复验、采购更正幂等、资金迁移及故障恢复通过 | 3–4 周 |

**P0 签核与 P1 开工。** P0-01 至 P0-06 各交付具名签核记录，固定最新正式发布 tag/SHA 与 A/B 夹具来源，并实际确认隔离的 SQLite、MySQL、PostgreSQL 环境可连接。签核冻结单主+`maas-migrate` 迁移分工、LogDB 三库兼容同库拒绝、边缘 Nginx 回退、策略与 `preview_generation` 解绑、四入口凭据提取、OpenAPI 以及 `refact_main` 独立门禁 `maas-gate.yml` 方案。签核后即可在候选分支开展业务实现并同步落地 P1-00。真实采购和销售价格归 P2，Doris 按独立阶段验收。 [P0 与 P1 完成定义](./superpowers/plans/2026-10-20-maas-p0-p1.md#1-完成定义与阶段边界)

**P1 首次业务合并门槛。** 仓库默认分支设为 `refact_main`（保持 `main` 为纯净上游镜像），在 `refact_main` 合入 `.github/workflows/maas-gate.yml` 并完成首次真实运行后即绑定为必需检查（不再要求额外 7 天 dummy PR 仪式）。首个 P1 业务 PR 携带 P1-10 的完整测试接线，通过同一 `maas-gate.yml` 汇总检查（覆盖真实前端产物及嵌入宿主构建、三个 Go 模块、真实三库迁移与 A/B 对照、LogDB 同库防误配、宿主路由/权限/scope 契约、四入口凭据与准入、无夹具声明与预览及边缘回退）后方可合入。

**P6 验收。** 首批组织通过真实渠道完成授权、充值、推理、资产交付、月结及采购对账。迟到退款、客户资料变化及重复下载后，同一封存账单的 ID、明细、摘要与金额一致。迟到首次确认的采购成本按主账确定过账归属。重复导入及重复审批只产生一次有效采购更正，销售分录和客户钱包变动均为 0。演练迁移前后收到同一退款或拒付、在途媒体重放及旧资产访问。三库证据齐全，账务不平、越权和重复扣费均为 0，达到 P0 约定的观察期和容量目标。启用 Doris 时单独验收归档重建、重复导入与回退。 [P6 生产验收](./scale-implementation-design.md#37-p6-交付月结供应商采购对账灰度与存量迁移)

**P6 回退。** 月结水位、明细或摘要异常时暂停受影响账期出单，保留已发版本及证据。采购对账出错时单独停用受影响的导入或调整入口。在线结算、支付事件接收和已受理媒体任务继续运行。核心不变量或容量失守时缩小灰度或冻结受影响的新流量，资金写入权威按对账结果事务化交接。Doris 独立回退。

按各阶段串行相加，实施与验收粗估为 14–17 周，其中 P6 为 3–4 周。估算沿用 2 名 Go、1 名前端及测试和运维支持的配置。P0 按真实供应商证据、月结范围、采购账单样本和存量迁移规模校准，并把等待实际账期、供应商账单和客户灰度观察的时间纳入日历计划。可重叠工作与 Doris 独立验证另排。

## 10. 验证、迁移与运行要求

### 10.1 数据库

同时支持 SQLite、MySQL >= 5.7.8 和 PostgreSQL >= 9.6。主库方案采用跨库事务、唯一键和条件更新。宿主 `model/` 的标准行锁查询沿用 `lockForUpdate(tx)`。SQLite 的写冲突采用条件更新和有界重试。

任何数据库相关实现都在真实 SQLite、MySQL 和 PostgreSQL 验证新建、最新正式发布代表库升级、连续两次迁移、数据和约束、并发及回退。用到版本专有行为时另覆盖相应最低版本。记录实际引擎身份、版本、镜像摘要、发布基线、命令及结果，任一必需引擎缺失、跳过或失败都阻断验收。影响 LogDB 共用路径时补独立日志库和 ClickHouse 验证，P1 回归既有审计写入。

P1 在 `ext/maas/...` 中使用真实 SQLite、MySQL >= 5.7.8、PostgreSQL >= 9.6 执行 `maas-migrate` 新建、连续两次迁移及正式发布旧库 A/B 升级对照（A 仅宿主迁移，B 宿主 + `maas-migrate`），核对 `tokens` 表结构、索引、约束、代表性旧行与旧凭据接口零侵入，并验证常驻节点只读核验 schema 就绪（未就绪返回 JSON `503 maas_unavailable`）。宿主基础迁移、角色种子同步与上游单主定时任务沿用唯一 `NODE_TYPE=master` 节点，其余副本以 `NODE_TYPE=slave` 运行。 [宿主 Token 迁移](../model/main.go#L345) · [钱包 schema 检查](../model/main.go#L301)

`LOG_SQL_DSN` 为空时走宿主共享路径。显式配置时，在 `InitLogDB()` 执行任何 DDL 前以三库全兼容的标准化目标标识（规范化主机、端口、库名与当前 schema，SQLite 为规范绝对路径，不使用 PG 10+ 专有 `pg_control_system()`）校验独立性；指向同一主库目标时拒绝启动并提示清空 `LOG_SQL_DSN`。真正独立的 LogDB 沿用既有迁移及 ClickHouse 验证路径。 [共享与显式日志库初始化](../model/main.go#L255) · [独立日志库迁移](../model/main.go#L424)

应用回退保留增量 schema 与审计数据。切回不含 MaaS 路由的旧二进制时，由边缘 Nginx 网关统一对 `/maas/v1` 与 `/api/maas/v1` 返回 JSON `503 maas_unavailable`（未知子路径 JSON `404`），不强求旧二进制具备 MaaS 路由或零 DDL 改造。端到端打包/发布 CI 在干净检出上执行 `(cd web && bun install --frozen-lockfile && bun run build)` 生成真实 `web/dist/index.html` 后，再构建并验证嵌入宿主。 [宿主嵌入路径](../main.go#L46)

### 10.2 业务与协议

重点场景：重复提交/回调/结算、并发预算占用、改价中的长任务、多 attempt 成本、发送后崩溃、迟到结果与取消竞争、转存失败、流中断、跨组织/项目访问和缓存切换。先验证真实行为合同，再补下层边界；同一小功能不跨层堆叠重复测试。

P1 按实际注册路由和动作核对准入，覆盖四入口统一凭据提取、WebSocket 升级后的消息、Gemini 预分发和动态运行时插件。验证主库撤销提交后的新动作和无法确认主库状态的项目请求均被拒绝，比较 Redis 不可用或切主前后的授权结果。旧个人凭据接口只访问其原有资源，面板会话经授权进入 MaaS 控制面。P2 验证授权、参数、价格和资金检查先于出站。 [发布验证](./scale-implementation-design.md#62-验收证据上游合并门禁与恢复确认)

将 GitHub 仓库默认分支设为 `refact_main`（保持 `main` 为纯净的 `QuantumNous/new-api:main` 镜像）。`.github/workflows/upstream-merge-check.yml` 留在 `refact_main`，按定时和手动触发直接拉取 `QuantumNous/new-api:main` 演练。**不修改上游 `ci.yml`/`release.yml`/`docker-build.yml`**，新增独立工作流 `.github/workflows/maas-gate.yml`（内含 `if: always()` 汇总检查），合入并完成首次真实运行后即绑定为 `refact_main` 必需检查。首个 P1 业务 PR 携带完整测试接线通过该汇总检查（覆盖前端构建与嵌入宿主、Go 三模块、真实三库迁移与 A/B 对照、LogDB 同库防误配、宿主三项路由/权限/scope 契约、四入口凭据与准入、无夹具声明与预览及边缘回退）。 [上游演练与门禁执行合同](./scale-implementation-design.md#62-验收证据上游合并门禁与恢复确认)

根模块 JSON 使用 common.*；修改 relaykit / tokenkit 或公开 API 时分别运行 GOWORK=off go build ./...。后端使用 require / assert；前端使用 Vitest / RTL，运行受影响测试、typecheck、lint、build。数据库矩阵和真实供应商合同测试另行执行，不能用编译通过替代。

### 10.3 安全

P0 建立安全控制—任务—回归用例对照表；执行时确认当前稳定 ASVS。本方案编制时基线为 [OWASP ASVS 5.0.0](https://owasp.org/projects/asvs)，结合 [Authentication](https://cheatsheetseries.owasp.org/cheatsheets/Authentication_Cheat_Sheet.html)、[Session Management](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)、[Multi-Tenant Security](https://cheatsheetseries.owasp.org/cheatsheets/Multi_Tenant_Security_Cheat_Sheet.html) 与 [File Upload](https://cheatsheetseries.owasp.org/cheatsheets/File_Upload_Cheat_Sheet.html)。这些引用是实施基线，不代表已完成认证或安全验收。

项目 Key 哈希保存，明文只在创建时返回。高危操作 **`T09`（所有权转移）、`K02`（签发项目 Key 明文）及 P2+ 的 `A07`（生产发布）** 只接受浏览器面板会话并要求安全证明（`/api/verify`）；`K05`（紧急吊销泄露 Key）不设 MFA 障碍以支持毫秒级止损，`K04`、`M02` 走正常面板会话 + RBAC + CSRF + `expected_version` + 审计；P1 的 `A07` 校验平台权限后直接返回 `409 pricing_not_ready`。在 `service/access_token_scope.go` 为新增安全证明 scope 显式登记空值拒绝 PAT，在 `middleware/access_token_routes.go` 登记全部 `/api/maas/v1/*` 路由，通过宿主三项契约测试（`TestAccessTokenRouteRulesCoverEveryDashboardRoute`、`TestAccessTokenCatalogCoversEveryPermission`、`TestAccessTokenVerificationScopesAreAllListed`）。平台权限在 `authz.Init` 前注册，并用获授权与未获授权的非 root 操作员验证。浏览器变更请求执行适用的服务端 CSRF 防护，审计排除可用凭据、验证码、恢复码和会话令牌。 [P0 安全与 OpenAPI 任务](./superpowers/plans/2026-10-20-maas-p0-p1.md#task-p0-04冻结身份角色安全与-openapi-合同) · [PAT 证明映射](../service/access_token_scope.go#L216) · [路由与范围测试](../router/access_token_scope_test.go#L101)

### 10.4 存量与优化

首期新组织使用新账务，旧账户继续兼容。按账户切换资金权威，以唯一迁移分录导入余额；未完成任务、冻结额和旧订阅需要明确迁移规则，不自动折现金。同一资金不能同时由旧钱包和组织钱包扣款。

P1 停用或回退时保留 `/maas/v1` 与 `/api/maas/v1` 的 API 边界。已知但停用的入口返回 JSON 503 与 `maas_unavailable`，未知入口返回 JSON 404。切回不含 MaaS 路由的旧二进制时，由边缘 Nginx 网关统一承接上述 JSON 边界。应用回退保留 schema，并验收旧凭据 API 可继续服务。 [P1 回退条件](./scale-implementation-design.md#32-p1-交付租户独立项目-key-和目录治理)

先建立平台处理耗时、TTFT、供应商成功率、排队、交付、未知提交、冻结资金账龄、待结算和成本可信度基线。按版本缓存合同和价格程序。任务按状态和 `next_run_at` 小批领取。媒体使用直接上传和有界转存。P4 高频视频查询开放前强制启用短 TTL（2–5 秒）Redis 状态缓存 + singleflight 回源合并，保护 4 核 PG 读预算并确保客户端轮询新增供应商请求为 0。

## 11. 本次文档交付边界

总体方案和 P0/P1 任务拆解已与 v5.0 定稿基线对齐。业务实现、三库兼容、供应商验证、价格发布和部署门禁结果在对应阶段的验收记录登记。

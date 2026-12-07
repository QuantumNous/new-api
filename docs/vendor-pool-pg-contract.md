# 供应商号池：New API 与网关的 PG 契约

> 2026-12-01，随 PR #2（`feat/vendor-isolation`）落地；同日晚加入重复凭证的先到先得与候补（第 4.1 节）、GCP 与 Anthropic 两种云、三个额度字段；**同日夜按网关侧对齐文档（谷佳骏，12-01 晚）统一成网关的方案**，见下面「变更记录」。
> 本文是 New API（号池平台）和 tipsy-llm-gateway（网关）之间唯一的接口约定。两边**没有任何 HTTP 接口**，全部经同一个 PostgreSQL 库交换数据：
>
> - 网关账号 `gateway_pool` 对库里全部表有读写权限（12-02 晚放宽，第 6 节）；`channels` 仍有行级策略，网关只看得到、只改得了非候补的供应商渠道；
> - 约定上（不是权限）网关只读 `channels`、`suppliers`、`pool_model_map`、`quota_groups`、`quota_group_limits`，只写 `key_stats`、`group_stats`、`pool_request_logs`（12-03）；
> - New API 读 `key_stats`、`group_stats`、`pool_request_logs` 给号商看，从不写它们（删配额组时删该组的 `group_stats` 行）。
>
> 平台部署在独立 VPC 的独立集群，PG 也在隔离区。本文所有 DDL、GRANT 和写入语句都在 PostgreSQL 16 一次性容器里实跑过（见第 8 节）。

## 变更记录（12-01 晚，对齐网关）

依据：网关侧对齐文档《对齐：网关侧用到的 PG 表，和与明星方案的差异》（下称「对齐文档」）。用户 12-01 晚定：统一成网关的方案，以对齐文档为准。

| # | 对齐文档出处 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 1 | 第二部分 1；第三部分 1 | `channels` 的两列声明额度改成网关的列名：`rpm_limit` → `declared_rpm`，`tpm_start` → `declared_tpm_start`（bigint，默认 0）。不是新增一套：旧列改名，不并存。`declared_tpm`、`daily_usd_limit` 不变。号商接口的 JSON 字段名不变（仍是 `tpm_limit`、`tpm_start`、`rpm_limit`、`daily_usd_limit`），只有库里的列名变 | 第 2 节 |
| 2 | 第二部分 4；第三部分 2 | `key_stats` 加四列 `last_min_requests`、`last_min_rate_limited`、`last_min_errors`、`effective_tpm`（bigint，默认 0）。号商列表多出 `rpm_used_last_minute`（= `last_min_requests`）和 `effective_tpm`；汇总的 `capacity_tpm_current` 改为生效 key 的 `effective_tpm` 之和（某把 key 的 `effective_tpm` 为 0 时按 `tpm_limit × ramp_pct / 100` 算） | 第 5、7 节 |
| 3 | 第二部分 3；第三部分 3 | `pool_model_map` 加 `region`（varchar(64)，默认 `*` = 兜底），唯一约束改为 (`model`, `cloud_type`, `region`)。网关按 key 的区域查，查不到用 `*`。号商上 key 时的模型校验：该模型在该云类型下**任一区域**有启用行即通过 | 第 5、7 节 |
| 4 | 第二部分 1「号商在同一个编号上改凭证」；第三部分 5 | **禁止改凭证**。号商和管理员对供应商渠道 `PUT` 时，带非空 `key`、换 `type`、改 `aws_key_type` / `vertex_key_type` / `azure_resource`一律拒绝，`message` 以 `credential_immutable` 开头，提示「要换凭证请下线后重新上传」。改名称、备注、标签、模型、额度、其余设置照常。例外（12-03，变更记录第 15 条）：Azure 行的 `base_url` 可以改，只能改成另一个合法的 APIM 地址，不能清空（`invalid_base_url`）、不能与 `azure_resource` 形态互转（给资源名形态的行加 `base_url` 回 `credential_immutable`）。网关可以认定：同一个 `channels.id` 的 key 本身永远不变；Azure 行的地址（`base_url`）可能变，网关的配合：发现一行的 `base_url` 变了（全量读时与上一份比），把这把 key 的运行状态清掉，`key_stats` 记成 `pending`，重新过准入，通过前不接流量 | 第 2、4.1、7 节 |
| 5 | 第二部分 4「状态原因的取值」 | 已下线的状态名统一为 `removed`（原 `retired`）。号商列表、筛选参数、计数、汇总、`key_stats.state` 的取值都用 `removed`。状态原因的取值表列在第 5 节；New API 对表外的原因照原样透传给号商 | 第 2、5、7 节 |
| 6 | 第二部分 4「写法上的分歧」；第三部分 8 | `key_stats` 写法改为网关的：累计列各副本按增量累加（`SET x = key_stats.x + EXCLUDED.x`），「此刻的值」（`ramp_pct`、`effective_tpm`、`last_min_*`、`cooldown_until`）由单副本覆盖写；`at_ms` 改为「最后一次写入时间」，不再用来挡旧快照。New API 只读这张表，不受影响 | 第 5 节 |
| 7 | 第二部分 5 | 网关账号 `gateway_ro` 改名 `gateway_pool`（它对 `key_stats` 有写权限，`ro` 会误导）。授权内容不变，只多了新列 | 第 6 节 |
| 8 | 第一部分 1；第三部分 7 | 拉取方式改为推荐「每 5–10 秒全量读未下线的行」，读到 0 行当异常、保留上一份。`pool_rev` 保留，作为以后规模大了再用的备选 | 第 3 节 |
| 补 | 用户 12-01 夜评论「aws mantle 支持」 | AWS（`type` 33）的 `settings` 多收一个 `aws_api_type`：`invoke_model`（默认，空也按它）或 `mantle`，其它值拒绝。网关按它选 Bedrock InvokeModel 或 Bedrock Mantle 端点。它不是凭证的一部分：指纹不受它影响，号商可以改 | 第 2 节 |
| — | 第三部分 4「多把 key 塞一条记录」 | 无改动：PR #2 合入时已经是拆成一把一条（第 7 节「上 key」），不会建原版的多 key 渠道 | 第 7 节 |
| — | 第三部分 6「新列的授权」 | 并入第 7 条：第 6 节的 GRANT 块已含全部新列 | 第 6 节 |

## 变更记录（12-02，配额组）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 9 | 配额组方案（飞书 FX8edrFHeocU0yx8BUxcfr5incd；Corewise 文档第 6 节修订），用户 12-02 定上线 | 新增配额组：同一云账号的多把 key 共享配额。新表 `quota_groups`、`quota_group_limits`（New API 启动迁移建），`group_stats`（部署跑 `sql/02b_group_stats.sql` 建，网关写）；`channels` 加 `quota_group_id`（0 = 不在组，存量全是 0，行为不变）、`pool_region`（上 key 时从明文取的区域，不是密钥）；`pool_model_map` 加 `output_burndown`（默认 1）。网关账号补授权；上 key 多一种拒绝原因 `quota_group_mismatch`；号商汇总按组去重；网关怎么消费见第 5 节末「网关侧建议（未实现）」 | 第 1、2、5、6、7 节 |
| 10 | 用户 12-02 夜「还需要给网关服务授权可读账号指纹」 | `gateway_pool` 对 `quota_groups.account_fingerprint` 加列级 `SELECT`（网关用它识别同一云账号）。`name`、`account_label` 仍不给 | 第 1、5、6 节 |

## 变更记录（12-02 晚，放宽网关账号授权）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 11 | 用户 12-02 晚定：网关账号给所有读写授权，不控得太严格 | `gateway_pool` 由「`channels`、`quota_groups` 列级只读，`suppliers`、`pool_model_map`、`quota_group_limits` 只读，`key_stats`、`group_stats` 读写不能 `DELETE`，其它表无权限」改为 `public` 下全部表 `SELECT, INSERT, UPDATE, DELETE`、全部序列 `USAGE, SELECT, UPDATE`，并设默认权限：`newapi_app` 以后建的表和序列自动带同样授权，加列加表不用再补授权。`channels` 的行级策略保留，由 `FOR SELECT` 改为 `FOR ALL`：读、改、删都只作用于非候补的供应商渠道，插入的行也必须满足。仍不给 `TRUNCATE`、`REFERENCES`、`TRIGGER`、schema 的 `CREATE`、`BYPASSRLS`；`sql/01` 不变。约定上网关读写哪些表不变（第 1 节）。已部署的库：以 `newapi_app` 重跑 `sql/03_gateway_grants.sql` 即可，旧的列级授权留着无害、不用 `REVOKE`；再跑 `sql/90_verify.sql` 核对。相对之前唯一变差的一点：`gateway_pool` 现在能读写 `users`、`tokens`、`options` 等含凭据的表，网关账号的密码泄露等于整库泄露 | 第 1、2、3、6 节；`sql/03`、`sql/90` |

## 变更记录（12-03，号池请求日志 pool_request_logs）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 12 | 契约草案《号池请求日志 `pool_request_logs`：网关写、New API 读》（12-03） | 新表 `pool_request_logs`：网关每次在号池候选上真正向上游发了请求就写一行（一次尝试一行），保留 30 天；部署以 `newapi_app` 跑 `sql/02c_pool_request_logs.sql` 建（在 03 之前；03 的默认权限已覆盖 `newapi_app` 新建的表和序列，03 不改）。New API 不建、不迁移、不写，只读：号商 `GET /api/supplier/logs`、`/api/supplier/logs/stat`（自动按本家 `supplier_id` 过滤），管理员 `GET /api/pool/logs`、`/api/pool/logs/stat`（渠道读权限，可选 `supplier_id`）；表不存在时列表空、统计全 0。不进 New API 的 `logs` 表（那张表跟计费、用户额度绑定）。`sql/90` 加三项核对 | 第 1、5.2、7、8 节；`sql/02c`、`sql/90` |
| 13 | PR #45 的 CI 审查（12-03 晚）：网关批量写失败后整批重试，若 PG 已提交而确认丢失会写两遍 | `pool_request_logs` 加列 `log_id uuid`（可空）与唯一索引 `uidx_prl_log_id`；网关入队时每行生成固定的 `log_id`，重试沿用，`INSERT … ON CONFLICT (log_id) DO NOTHING`。已建好的表重跑 `sql/02c` 即补上（`ADD COLUMN IF NOT EXISTS`）。New API 读不受影响。`sql/90` 加一项核对 | 第 5.2 节；`sql/02c`、`sql/90` |

## 变更记录（12-03，号池消耗统计 pool_usage_hourly）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 14 | 《号池消耗统计（小时汇总表 + 导出）契约》（12-03，用户已批准开工；方案页 d7791e10036e0911、交互原型 v3 1e80d104f119cb9b） | 新表 `pool_usage_hourly`：按 整点 × key × 模型 × 来源 一行，部署以 `newapi_app` 跑 `sql/02d_pool_usage_hourly.sql` 建（02c 之后；03 的默认权限已覆盖，03 不改），不分区、保留 5 年、系统不做任何自动清理。New API 不建、不迁移；主节点每 5 分钟从 `pool_request_logs` 重算 `source = 0` 的行（水位与「数据更新到」存 `options` 表 `PoolUsageHourlyWatermark`、`PoolUsageHourlyLastRunAt`），`source = 1`（补录）永不覆盖。新接口只读：号商 `GET /api/supplier/usage`、`/api/supplier/usage/export`（本家），管理员 `GET /api/pool/usage`、`/api/pool/usage/export`（渠道读权限，可选 `supplier_id`）。表不存在时任务跳过、列表空、合计 0、导出只有表头。`sql/90` 加一项核对 | 第 1、5.3、7、8 节；`sql/02d`、`sql/90` |

## 变更记录（12-03，Azure APIM base_url）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 15 | 用户 12-03 定：平台支持给 Azure 类账号配 `base_url`，只收 `https://<name>.azure-api.net/cloud/v1/messages` 这种形态 | Azure（`type` 3）的供应商渠道多一种形态：上 key 时带 `base_url`（Azure API Management 地址，去首尾空白和末尾一个 `/` 后须匹配 `^https://[a-z0-9][a-z0-9-]{1,62}\.azure-api\.net/cloud/v1/messages$`，大小写敏感，否则整个请求拒绝，`message` 以 `invalid_base_url` 开头），存进 `channels.base_url`；这时 `settings.azure_resource` 不必填，带了也丢弃。不带 `base_url` 的 Azure 行与之前完全一样（`azure_resource` 必填，`base_url` 为空）。`PUT` 可以把 APIM 行的 `base_url` 改成另一个合法地址（不带或 `null` = 不改；不合格或清空回 `invalid_base_url`；管理员改地址要渠道敏感写权限），但两种形态不能互转：资源名形态的行带非空 `base_url` 回 `credential_immutable`；key 本身和 `type` 仍不能改。网关的配合：发现一行的 `base_url` 变了（全量读时与上一份比），把这把 key 的运行状态清掉，`key_stats` 记成 `pending`，重新过准入，通过前不接流量。其余类型照旧：传了也忽略，`base_url` 恒为空。号商与管理员的 key 列表、详情多返回 `base_url`。网关要读 Azure 行的 `base_url`：非空时用 `Ocp-Apim-Subscription-Key` 头把请求发到这个地址。不加列、不迁移（`base_url` 是原版就有的列） | 第 2、7 节 |

## 变更记录（12-07，重复上传时告诉号商已存在的是哪一把）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 22 | 12-07 corewise 号商重复上传被拒，只看到 `credential_unavailable`，自己找不到原来那把，我们也要查库才能回答 | `rejected` 里 `reason = credential_unavailable` 的项多两个字段：`existing_channel_id`、`existing_name`，是**本家**名下已持有这把凭证的那条未下线 key 的编号和名称（同一批里重复时，指向这一批刚建成的那条）。只查本家的行，不会指向别家的 key，也不带凭证片段；查不到或查询出错时两个字段都不出现，拒绝原因不变。其它原因的项没有这两个字段。号商页面和管理员页面在拒绝项下面显示「已存在的 Key：名称（ID）」和「在列表中查看」（清掉筛选、按 ID 搜）。**网关不用改**：只是号商接口的响应多了字段，表结构、授权、`key_stats` 都没动 | 第 4.1、7 节 |

## 变更记录（12-07，号池支持 OpenRouter 的 key，只给内部供应商）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 21 | 用户 12-07 定：先做能力，默认对供应商关闭，我们自己的内部账号可用 | 供应商渠道多一种类型：`20`（New API 原有的 `ChannelTypeOpenRouter`），云类型 `openrouter`。明文是一段以 `sk-or-` 开头、不含空白的 API key；没有 `settings`、没有区域（`pool_region = ''`，模型映射用 `region = '*'` 的行，`upstream_model` 写 OpenRouter 的模型标识，如 `anthropic/claude-opus-4.5`），`base_url` 恒为空（地址由网关写死）。`pool_model_map.cloud_type`、`quota_groups.cloud_type` 多一个合法值 `openrouter`。**谁能上**：内部供应商（`suppliers.is_internal = true`）的 key 一律接受，不看 `VENDOR_ALLOWED_CHANNEL_TYPES`；外部供应商的 key（号商自己上，或管理员替外部供应商上）整个请求拒绝，和其它不允许的类型同一个报错。`20` 不在 `VENDOR_ALLOWED_CHANNEL_TYPES` 的代码默认值里，部署清单也不加。要对号商放开：两个 Deployment 的这个变量加 `20`，网关的 `pool_store.openrouter_vendor_enabled` 改成 `true`，「添加 Key」的类型下拉放开。**为什么先不给号商**：OpenRouter 是聚合商，账号的主人能在后台挂私有端点（挂在同一个模型名下、对这个账号优先）和自带 key，请求实际去哪由账号设置和请求参数共同决定；网关在请求里写死 `provider.only: ["anthropic"]`、`allow_fallbacks: false`，但这一条还没有用真实账号验证过。**网关的配合**：`type = 20` 的行按 OpenRouter 形态解析，请求发到 `https://openrouter.ai/api/v1/messages`（Anthropic Messages 格式，`Authorization: Bearer`）；外部供应商的这类 key 在开关关着时只同步，不准入、不调度，`key_stats` 留在待验证、不写原因。不加列、不迁移。平台渠道（`supplier_id = 0`）的类型 `20` 是原版功能，不受影响 | 第 2、5、7 节 |

## 变更记录（12-07，每把 key 可以配一个出口代理；12-04，Vercel 类型先不放开）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 18 | 用户 12-07 定：内部、外部供应商统一成一个机制——号池里一把 key 一条记录，每把 key 可以配一个出口代理（跳板机）链接，配了就生效，可以不配，多把 key 可以配同一个。12-04 定过的「外部供应商的跳板机列表」（供应商一级的列表、按 key 哈希分配、上限 50 个、只有 root 能配）没有上线，整个去掉 | `channels.pool_egress` 对**所有**供应商渠道生效，不再只对内部供应商。**写入**：管理员接口和号商接口都能带 `channel.egress`，批量时同一个链接写到每一把上；格式不合格整个请求拒绝，`message` 以 `invalid_egress` 开头；没有别的出口相关错误码。号商接口多一条：主机必须是公网地址（回环、私有网段、链路本地的 IP，以及 `localhost`、`*.local`、`*.internal`、不带点的主机名都拒绝，同样以 `invalid_egress` 开头）；管理员可以填内网地址。管理员实际改变链接仍要渠道敏感写权限；号商改自己的 key 不需要额外权限。**读出**：号商和管理员的 key 列表每条都带 `has_egress` 和 `egress_host`（`协议://主机:端口`），任何接口都不返回链接本身。**网关怎么用**：列非空且解得开、格式对 → 这把 key 只走这个链接；列为空 → 走网关号池配置里的出口；列非空但解不开或格式不对 → 不调度，`state_reason` 写 `egress_invalid`，**不回落**到号池的出口。`egress_missing` 只剩一种情况：key 没填，而收它的号池也没有配出口（网关清单里只写了 `internal: true` 的池）。出口变了（填上、换掉、清空、口令变了）按「上游变了」处理：清运行态、回到待验证、重新准入。`suppliers` 表没有出口相关的列，也没有供应商一级的出口接口。和原版渠道的「代理」设置（`channels.setting` 里的 `proxy`）无关：供应商渠道的 `setting` 恒为空，那个字段明文存放、网关不读 | 第 2、5、7 节 |
| 19 | 用户 12-04 定：Vercel 先只带能力，不准入、不接流量，平台侧也拦 | 渠道类型 1001 不在 `VENDOR_ALLOWED_CHANNEL_TYPES` 的代码默认值里，两个 Deployment 的清单也改回 `"33,3,41,14"`：管理员和号商都建不了 Vercel 的 key。「添加 Key」的类型下拉不列 Vercel。云类型 `vercel`（模型映射、配额组）仍然接受。网关侧另有开关 `pool_store.vercel_enabled`（默认关）：关着时已有的 Vercel key 只同步，不准入、不调度 | 第 7 节 |

## 变更记录（12-03，内部供应商、key 的跳板机、Vercel）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 17 | 用户 12-03 定：允许多家内部供应商；内部 key 一把绑一个跳板机链接，没填不调度；号池支持 Vercel AI Gateway。**其中「跳板机只对内部 key 生效、外部 key 和号商接口带链接被拒」的部分已被第 18 条改掉，以第 18 条为准** | **两个新列**（New API 启动迁移加，都带默认值，不回填）：`suppliers.is_internal`（boolean，默认 `false`；迁移把 `code = 'internal'` 的那一家置 `true`，可重复执行）和 `channels.pool_egress`（varchar(2048)，默认 `''`）。**内部供应商**：`is_internal = true` 的供应商是我们自己的账号，只有 root 能在新建时指定，建好后不能改；号商账号不能绑到任何内部供应商（之前只拦 `internal` 这一个代号）。**`pool_egress`**：这把 key 的跳板机（出口代理）链接的**密文**，格式和密钥同 `key` 列（第 4 节，`enc:v1:…`）；明文是 `http` / `https` / `socks5` / `socks5h` 的代理链接，有主机，没有路径、查询串、片段（New API 写入前校验，规则同网关的 `ParseProxyURL`，并去掉首尾空白和末尾的 `/`）。**只对内部供应商的 key 生效**：New API 只接受管理员接口给内部供应商的 key 写它（外部供应商的 key 或号商接口带非空 `egress`，整个请求拒绝，`message` 以 `egress_not_allowed` 开头；格式不合格以 `invalid_egress` 开头）；网关对外部供应商的行不管这一列是什么值都不用、不解密，照旧走池的出口。内部供应商的 key：列非空且解得开、格式对 → 只走这个链接；为空 → 不调度，`key_stats.state_reason` 写 `egress_missing`；解不开或格式不对 → 不调度，写 `egress_invalid`。链接可改（管理员 `PUT` 带 `egress`；不带或 `null` = 不改，空串 = 清空），改了以后网关重新过准入。新建带链接和实际改变链接都要渠道敏感写权限。**任何接口都不返回链接本身**：管理员的 `GET /api/pool/keys` 每条多 `supplier_is_internal`、`has_egress`、`egress_host`（`协议://主机:端口`，不含账号口令；没填或解不开为 `''`），号商接口不带这三个字段。**Vercel**：新渠道类型 `1001`（`ChannelTypeVercelAIGateway`，我们自己的类型，不占上游的连续编号），云类型 `vercel`；明文是一段不含空白的 API key，没有 `settings`、没有区域（`pool_region = ''`，模型映射用 `region = '*'` 的行），`base_url` 恒为空（地址由网关写死，平台和号商都填不了）。`pool_model_map.cloud_type`、`quota_groups.cloud_type` 多一个合法值 `vercel`。平台渠道（`supplier_id = 0`）不能用 `1001`。部署：`VENDOR_ALLOWED_CHANNEL_TYPES` 要加上 `1001`（`deploy/vendor-iso/k8s` 两个 Deployment 已改成 `33,3,41,14,1001`）。不用改的：网关账号的授权（整表授权，新列直接读得到）、`pool_rev` 触发器（行级，任何列变化都递增）、`key_stats` 的结构 | 第 2、5、7 节 |

## 变更记录（12-05，Azure APIM 形态默认关闭）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 16 | 用户 12-05 定：平台只收能确认是官方资源的 key。APIM 是号商自己的网关，后端由号商在策略里指定，平台和网关都验证不了；先关掉，功能不下 | 新增环境变量 `VENDOR_AZURE_APIM_ENABLED`，默认 `false`。关着时：上 key 带 `base_url` 整个请求拒绝，`message` 以 `azure_apim_disabled` 开头；已有 APIM key 的 `PUT` 把地址改成另一个合法地址同样拒绝（地址不变、改别的字段照常）；格式不对、清空、给资源名形态加地址仍回原来的错误。`GET /api/status` 多一个 `vendor_azure_apim_enabled`，前端据此隐藏上 key 表单的 Base URL 栏、把编辑页的地址改成只读。表结构、`base_url` 列、第 15 条的校验规则都不变；设为 `true` 即恢复第 15 条的行为。网关侧有自己的开关 `pool_store.azure_apim_enabled`（默认 `false`）：关着时库里已有的 APIM key 不调度、不过准入，`key_stats` 写 `pending` + `apim_disabled`（之前是 `active` / `dead` 的也改成这个）；打开后这些 key 重新过准入 | 第三部分上 key、改 key |

## 变更记录（12-07，号池上游报错原文透传）

| # | 依据 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 20 | 方案《号池上游报错原文透传给号商》（12-07）：12-06 corewise 两次排障都要翻网关日志才能告诉号商原因 | 去掉「不放上游原文」的硬约束，改为：放上游原文（内容审核拦截类除外）；仍不放凭证、prompt、回复、调用方身份。`pool_request_logs` 加 `kind`（`request` / `admit`，准入测试也写一行）、`error_source`、`error_message`、`upstream_request_id`；`key_stats` 加 `state_detail`、`last_error_at`、`last_error_source`、`last_error_status`、`last_error_message`、`last_error_request_id`、`model_blocks`（jsonb）。分类列（`outcome`、`error_type`、`state_reason`）照旧，原文并排给。部署以 `newapi_app` 跑 `sql/02e_upstream_error_detail.sql`（带 `lock_timeout`，可重复执行），`sql/90` 加两项核对；`sql/02`、`sql/02c` 的建表语句同步带上新列（新库）。New API 读之前看列在不在：`key_stats` 的新列进「列不在就不读」的名单，`pool_request_logs` 缺列时新字段为空、`kind` 筛选条件忽略，所以 SQL、网关、New API 谁先上都安全。号商与管理员接口：请求日志多返回四个字段、多一个 `kind` 参数；key 列表、详情多返回 `state_detail`、`last_error_*`、`model_blocks`（只含未到期的条目） | 第 5、5.2、5.4、7 节；`sql/02`、`sql/02c`、`sql/02e`、`sql/90` |

**已部署库的迁移**（New API 新版本启动时自动做的，加上部署时要手工跑的）：

| 对象 | 谁做 | 怎么做 | 幂等 |
| --- | --- | --- | --- |
| `channels.rpm_limit`、`tpm_start` | New API 启动迁移，在 AutoMigrate **之前** | 旧列在、新列不在：`ALTER TABLE channels RENAME COLUMN rpm_limit TO declared_rpm`（`tpm_start` 同理），值和列级授权跟着列走。新旧都在（中间跑过不带这一步的版本）：把旧列非 0 的值补进仍为 0 的新列，旧列留着并打日志 | 是：旧列不在就什么都不做 |
| `pool_model_map.region` | New API 启动迁移（AutoMigrate） | 加列 `region varchar(64) NOT NULL DEFAULT '*'`，已有行都成为 `*` 兜底行；建唯一索引 `idx_pool_model_map_model_cloud_region` (`model`, `cloud_type`, `region`)；再删旧唯一索引 `idx_pool_model_map_model_cloud` | 是：索引按名字判断存在与否 |
| `key_stats` 四列 | 部署，以 `newapi_app` 跑 `deploy/vendor-iso/sql/02_key_stats.sql` | `CREATE TABLE IF NOT EXISTS` 之后接 `ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS ...`。New API 读 `key_stats` 前看这两列在不在，不在就当 0，所以先发 New API、后跑 02 也不会报错 | 是 |
| `channels.quota_group_id`、`pool_region`，`pool_model_map.output_burndown`，`quota_groups`、`quota_group_limits`（12-02） | New API 启动迁移（AutoMigrate） | 加列带默认值（`0`、`''`、`1`），不回填；建两张表 | 是 |
| `group_stats`（12-02） | 部署，以 `newapi_app` 跑 `sql/02b_group_stats.sql`，在 03 之前 | `CREATE TABLE IF NOT EXISTS`。New API 读之前看表在不在，不在时组的 `stats` 为空数组 | 是 |
| `pool_request_logs`（12-03） | 部署，以 `newapi_app` 跑 `sql/02c_pool_request_logs.sql`，在 03 之前（已跑过 12-02 晚版 03 的库，默认权限会给新表和序列自动授权，不用重跑 03；重跑也无害） | `CREATE TABLE IF NOT EXISTS` 加四个 `CREATE INDEX IF NOT EXISTS`。New API 读之前看表在不在，不在时日志列表空、统计全 0，所以先发 New API、后跑 02c 也不会报错 | 是 |
| `pool_request_logs`、`key_stats` 的上游原文列（12-07） | 部署，以 `newapi_app` 跑 `sql/02e_upstream_error_detail.sql`（02、02c 之后；表级授权自动覆盖新列，03 不用重跑） | 先 `SET lock_timeout = '3s'`，两张表各一个事务 `ADD COLUMN IF NOT EXISTS`（带常量默认值，PG 11 起只改元数据、不重写表）；等不到锁就报错退出，重跑即可。New API 读之前看列在不在，不在时新字段为空、`kind` 筛选忽略，所以先发 New API、后跑 02e 也不会报错 | 是 |
| `pool_usage_hourly`（12-03 消耗统计） | 部署，以 `newapi_app` 跑 `sql/02d_pool_usage_hourly.sql`，在 02c 之后（默认权限给新表自动授权，03 不用重跑） | `CREATE TABLE IF NOT EXISTS` 加一个 `CREATE INDEX IF NOT EXISTS`。New API 的汇总任务和接口先看表在不在，不在时任务跳过、接口返回空，所以先发 New API、后跑 02d 也不会报错；表建好后下一轮任务（≤ 5 分钟）首次回补 30 天 | 是 |
| `suppliers.is_internal`、`channels.pool_egress`（12-03 内部供应商，12-07 起所有 key 的出口） | New API 启动迁移（AutoMigrate 加列，之后 `UPDATE suppliers SET is_internal = true WHERE code = 'internal' AND is_internal = false`） | 加列带默认值（`false`、`''`），不回填 `pool_egress`。网关读之前要先看这两列各自在不在（平台和网关谁先发版都有可能） | 是 |
| 网关账号 | 部署 | 已经建过 `gateway_ro` 的库：用高权限账号 `ALTER ROLE gateway_ro RENAME TO gateway_pool;`（授权跟着角色走；PG 14 起默认的 SCRAM 密码改名后仍有效，MD5 密码会被清空、要重设），或者新建 `gateway_pool` 再对 `gateway_ro` 执行第 6 节 GRANT 的反向 REVOKE。然后以 `newapi_app` 重跑 `sql/03_gateway_grants.sql`（12-02 晚起是全表读写加默认权限，以后加列加表不用再补授权；变更记录第 11 条） | 03 可重复执行，跑过旧版 03 的库直接重跑 |

## 1. 表的归属

| 表 | 谁建 | 谁写 | 网关权限 |
| --- | --- | --- | --- |
| `channels` | New API 启动迁移（GORM AutoMigrate） | New API | 读写（约定只读）；行级只看、只改 `supplier_id > 0 AND pool_standby = false` 的行 |
| `suppliers` | New API 启动迁移 | New API（管理员接口） | 读写（约定只读） |
| `pool_model_map` | New API 启动迁移 | New API（管理员接口） | 读写（约定只读） |
| `pool_rev_seq`（序列）、`channels_pool_rev`（触发器） | New API 启动迁移 | 数据库自己 | 序列 `USAGE, SELECT, UPDATE`（约定上网关不直接用） |
| `uidx_channels_key_fingerprint_holder`、`uidx_channels_key_fingerprint_supplier`（部分唯一索引，第 4.1 节） | New API 启动迁移 | 数据库自己 | 无需权限 |
| `key_stats` | 部署时由 `newapi_app` 执行第 5 节 DDL（New API 代码不建、不迁移） | 网关 | 读写 |
| `quota_groups`（12-02） | New API 启动迁移 | New API（号商与管理员接口） | 读写（约定只读） |
| `quota_group_limits`（12-02） | New API 启动迁移 | New API | 读写（约定只读） |
| `group_stats`（12-02） | 部署时由 `newapi_app` 执行 `sql/02b_group_stats.sql`（New API 代码不建、不迁移） | 网关（New API 只在删组时删该组的行） | 读写 |
| `pool_request_logs`、序列 `pool_request_logs_id_seq`（12-03） | 部署时由 `newapi_app` 执行 `sql/02c_pool_request_logs.sql`（New API 代码不建、不迁移） | 网关（写入和 30 天清理；New API 只读） | 读写（约定只 `INSERT`、`SELECT`、`DELETE`）；序列 `USAGE, SELECT, UPDATE`（默认权限给的） |
| `pool_usage_hourly`（12-03） | 部署时由 `newapi_app` 执行 `sql/02d_pool_usage_hourly.sql`（New API 代码不建、不迁移） | New API 主节点的汇总任务（`source = 0`）；一次性补录脚本（`source = 1`）。系统不删任何行 | 读写（约定上网关不读不写） |
| 其它表（`users`、`tokens`、`options` 等 New API 自己的表） | New API 启动迁移 | New API | 读写（12-02 晚放宽后有权限；约定上网关不读不写） |

New API 读 `key_stats` 前先判断表是否存在；表不存在或某把 key 没有行时，号商看到的状态是 `pending`、数值是 0、时间是 `null`，渠道照常列出。

## 2. `channels`：网关用到的列

只有 `supplier_id > 0` 的行是号池的 key（下称「供应商渠道」）。New API 自己从不转发、测试、查询这些渠道：它们没有 abilities，不进渠道缓存的分组，`group` 固定为 `vendor-isolated`。候补行（`pool_standby = true`，第 4.1 节）被行级策略挡住，网关读不到；下表说的都是网关看得到的行。

| 列 | 类型 | 含义 |
| --- | --- | --- |
| `id` | bigint | key 的编号，等于 `key_stats.channel_id`。**同一个 `id` 的 key 本身永远不变**（New API 拒绝改凭证，第 7 节），换凭证 = 旧行下线 + 新行；Azure 行的地址（`base_url`）可能变（12-03，见下） |
| `supplier_id` | bigint | 所属供应商，`suppliers.id`；`> 0` |
| `type` | bigint | New API 渠道类型。`33` = AWS（`cloud_type=aws`），`3` = Azure（`cloud_type=azure`），`41` = GCP Vertex（`cloud_type=gcp`），`14` = Anthropic 原厂（`cloud_type=anthropic`），`1001` = Vercel AI Gateway（`cloud_type=vercel`，12-03），`20` = OpenRouter（`cloud_type=openrouter`，12-07，只有内部供应商的 key 可能是这个类型，变更记录第 21 条）。不会变 |
| `key` | text | **密文**，格式见第 4 节。明文格式见下面「明文格式」表。不会变 |
| `status` | bigint | `1` 启用；`2` 禁用（号商或管理员手动停用，或已下线）；供应商渠道不会出现 `3` |
| `models` | text | 逗号分隔的我们的模型名；号商上的 key 每个名字在 `pool_model_map` 里都有该 `cloud_type` 的启用行（任一 `region`） |
| `settings` | text | JSON，按类型只可能有这些键。AWS：`aws_key_type`（`ak_sk` / `api_key`，可空）、`aws_api_type`（`invoke_model` / `mantle`，可空，空 = `invoke_model`；12-01 之前上的 key 都没有这个键）。Azure：`azure_resource` 与 `base_url` 列二选一（12-03）——不带 `base_url` 时 `azure_resource` 必填（`^[a-z0-9][a-z0-9-]{1,62}$`），带 `base_url` 时没有 `azure_resource`；`api_version`（可空，`^\d{4}-\d{2}-\d{2}(-preview)?$`）。GCP：`vertex_key_type`（`json` / `api_key`，恒有值，号商不填时为 `json`）、`vertex_region`（可空，`^(global\|[a-z]+-[a-z]+[0-9]+)$`）。Anthropic：空。不存地址：AWS 由网关按 `aws_api_type` 选 Bedrock InvokeModel 或 Bedrock Mantle 端点，区域取 key 明文的末段；Azure 完整地址由网关用 `azure_resource` 拼（域名后缀由网关决定，例如 `https://<azure_resource>.openai.azure.com`，待网关确认），APIM 形态的 Azure 行直接用 `base_url`；GCP 由网关用 Google 官方端点和 `vertex_region` 拼；Anthropic 由网关固定为官方地址。`aws_key_type`、`vertex_key_type`、`azure_resource` 属于凭证，不会变；`aws_api_type`、`api_version`、`vertex_region` 可以改 |
| `base_url` | text | 12-03。只有 `type` 3（Azure）可能非空：Azure API Management（APIM）形态的完整地址，格式 `^https://[a-z0-9][a-z0-9-]{1,62}\.azure-api\.net/cloud/v1/messages$`（New API 已去首尾空白和末尾 `/`），这时 `settings` 没有 `azure_resource`。网关用 `Ocp-Apim-Subscription-Key` 头带 key 明文，把请求发到这个地址。空串 = 普通 Azure 形态，按 `azure_resource` 拼地址。其余类型恒为空串（New API 每次写入都清空）。可以变成另一个合法的 APIM 地址，但不会变空，空串的行也不会变成非空（两种形态不互转）。网关的配合：发现一行的 `base_url` 变了（全量读时与上一份比），把这把 key 的运行状态清掉，`key_stats` 记成 `pending`，重新过准入，通过前不接流量 |
| `declared_tpm` | bigint | 声明的每分钟 token 上限（号商看到的 `tpm_limit`）；`0` = 没声明 |
| `declared_tpm_start` | bigint | 声明的起步额度（号商看到的 `tpm_start`）；`0` = 没声明，网关按配置的比例算 |
| `declared_rpm` | bigint | 声明的每分钟请求数上限（号商看到的 `rpm_limit`）；`0` = 没声明 |
| `daily_usd_limit` | numeric(18,6) | 声明的每日金额上限（美元）；`0` = 没声明。MVP 只存不用 |
| `pool_rev` | bigint | 增量游标，见第 3 节（备选） |
| `pool_removed_at` | bigint | 下线时间（unix 秒）；`0` 表示未下线 |
| `created_time` | bigint | 上 key 的时间（unix 秒） |
| `quota_group_id` | bigint | 12-02。所属配额组 `quota_groups.id`；`0` = 不在组（存量全是 0），按单把 key 限流，行为不变。New API 保证：只会是同一家供应商的组，且云类型、AWS 调用方式、区域与组相符（第 7 节）。可变（号商改组、移出组）；下线的 key 保留原值 |
| `pool_region` | varchar(64) | 12-02。key 的区域，New API 上 key 时写：AWS 取明文末段，GCP 取 `settings.vertex_region`，Azure、Anthropic、Vercel 为 `''`。12-02 之前上的 key 为 `''`（不回填）。不是密钥；AWS 网关仍以明文末段为准 |
| `pool_egress` | varchar(2048) | 12-03 加，12-07 起对所有供应商渠道生效。这把 key 自己的出口代理（跳板机）链接的**密文**（第 4 节的格式和密钥），`''` = 没填。明文是 `http` / `https` / `socks5` / `socks5h` 的代理链接，可带账号口令，有主机，没有路径、查询串、片段。多把 key 可以是同一个链接（密文各不相同）。非空且合法 → 这把 key 只走这个链接；为空 → 走网关号池配置里的出口，号池也没有出口时不调度（`state_reason = egress_missing`）；非空但解不开或不合法 → 不调度（`egress_invalid`），不回落到号池的出口。可变（改链接、清空），变了重新准入。链接是凭证：日志、指标、`key_stats`、`pool_request_logs` 里不能出现 |

Azure 行的 `base_url` 网关要读（12-03，见上表）；其余类型的 `base_url` 恒为空，网关不用读。网关不需要 `setting`（代理）、`header_override`、`param_override`、`model_mapping` 等列；供应商渠道这些列本来也恒为空（New API 每次写入都清空）。`key_fingerprint`、`pool_standby` 网关也不需要：行级策略已按 `pool_standby` 过滤。12-02 晚起网关账号对 `channels` 是表级授权，这些列读得到，在查询里引用也不会报错（变更记录第 11 条）；上表之外的列不属于本契约，New API 可能改，网关不要依赖。

**明文格式**（New API 上 key 时逐把校验，不合格的拒绝，见第 7 节）

| `type` | 明文 | New API 的校验 |
| --- | --- | --- |
| `33` AWS | `apikey\|region` 或 `ak\|sk\|region` | 竖线分 2 或 3 段，都非空、无空白；末段形如 `us-east-1`；`aws_key_type` 有值时段数必须对应 |
| `3` Azure | API key | 非空、无空白 |
| `41` GCP，`vertex_key_type=json` | 服务账号 JSON，**New API 重写过**：只保留 `type`、`project_id`、`private_key_id`、`private_key`、`client_email`、`client_id`（可无）六个键，`token_uri`、`auth_uri`、证书地址、`universe_domain` 都不存 | JSON 对象；`type = service_account`；`project_id`、`private_key_id`、`private_key`（PEM 私钥）、`client_email` 非空 |
| `41` GCP，`vertex_key_type=api_key` | API key | 非空、无空白、不是 JSON |
| `14` Anthropic | API key | 以 `sk-ant-` 开头、无空白；`sk-ant-admin` 开头的管理 key 拒绝 |
| `1001` Vercel AI Gateway（12-03） | API key | 非空、无空白；不按前缀校验 |
| `20` OpenRouter（12-07） | API key | 以 `sk-or-` 开头、无空白 |

New API 存的明文去掉了首尾空白。

**判定规则**

| 条件 | 网关应视为 |
| --- | --- |
| `pool_removed_at > 0` | `removed`：永久下线，不再使用；`status` 一定是 `2`（触发器保证）。行保留，不物理删除 |
| 行第一次出现 | 新 key。可能是新上的，也可能是候补刚转正（第 4.1 节）；两者网关处理相同 |
| 之前读到过、这一轮全量读没读到（第 3 节推荐读法） | 已下线，同 `removed`。可见的行只会因下线而消失：持有行不会变回候补，凭证也不会被改 |
| `pool_removed_at = 0` 且 `status = 2` | 暂停：不分配流量，状态保留；号商重新启用后接着用，不重新准入 |
| `pool_removed_at = 0` 且 `status = 1` | 可用候选（是否 `active` 由网关自己的准入决定） |
| 所属 `suppliers.status = 2` | 建议整家暂停（New API 不改这家 key 的 `status`） |

## 3. 拉取方式

**推荐：每 5–10 秒全量读一次未下线的行。**

```sql
SELECT id, supplier_id, type, key, status, models, settings, declared_tpm, declared_tpm_start, declared_rpm,
       daily_usd_limit, pool_rev, pool_removed_at, created_time, COALESCE(base_url, '') AS base_url
FROM channels
WHERE pool_removed_at = 0;
```

- `base_url`（12-03，变更记录第 15 条）：只对 `type = 3`（Azure）的行使用，其余类型忽略（New API 写的恒为空串）。非空时网关要再按 `^https://[a-z0-9][a-z0-9-]{1,62}\.azure-api\.net/cloud/v1/messages$` 校验一遍，不匹配就不用这把 key（当配置异常告警），不要把请求发到别的地址。`COALESCE` 是因为原版的 `base_url` 列可空。

- 候补行（`pool_standby = true`）由行级策略挡掉，等价于「`pool_removed_at = 0` 且 `pool_standby = false`」。网关不用在 `WHERE` 里写 `pool_standby`（12-02 晚起写了也不报错，结果相同）。
- 读的行数只和在用的 key 数有关，不随下线的 key 增长；不会漏读。
- 下线的 key 靠「这一轮没读到」发现（第 2 节判定规则）。**读到 0 行当作异常**：保留上一份结果、告警，不能当成全部下线。查询报错同样保留上一份。
- 新 key、启停、改额度、改模型的生效延迟都是一个轮询间隔。

**备选：按 `pool_rev` 增量**（以后在用的 key 到上万把、全量读成了负担再换；列、序列、触发器、索引现在都在）

- 启动迁移在 PG 上创建序列 `pool_rev_seq` 和 `BEFORE INSERT OR UPDATE` 行级触发器 `channels_pool_rev`：对 `supplier_id > 0` 的行，**任何**插入和更新（号商或管理员的增、改、启停、下线，以及任何其他代码路径）都把 `pool_rev` 设为 `nextval('pool_rev_seq')`；同一触发器保证 `pool_removed_at > 0` 的行 `status` 恒为 `2`。多副本并发写时值仍全局单调。
- 平台渠道（`supplier_id = 0`）的 `pool_rev` 恒为 `0`。索引 `idx_channels_pool_rev`。
- `key_stats` 的写入不会改 `pool_rev`（不同的表）。
- SQLite 用 `MAX(pool_rev)+1` 的 AFTER 触发器退化实现（仅测试用）；MySQL 不支持供应商渠道，创建时直接报错。

```sql
-- 增量：cursor 为上次读到的最大 pool_rev
SELECT id, supplier_id, type, key, status, models, settings, declared_tpm, declared_tpm_start, declared_rpm,
       daily_usd_limit, pool_rev, pool_removed_at, created_time, COALESCE(base_url, '') AS base_url
FROM channels
WHERE pool_rev > $1
ORDER BY pool_rev
LIMIT 500;
```

`base_url` 的用法同全量读：只对 `type = 3` 的行使用，网关再按正则校验。

增量的代价：序列值在语句执行时分配、事务提交时才可见，一个先拿到较小值的事务可能比后拿到较大值的事务晚提交。所以用增量时网关要每次从 `cursor - 回看量`（例如 1000）重读并按 `id` 去重覆盖，并定期（例如每 10 分钟）做一次全量对账。

## 4. 凭证加密

| 项 | 约定 |
| --- | --- |
| 算法 | AES-256-GCM，12 字节随机 nonce，16 字节 tag，无附加认证数据（AAD 为空） |
| 存储格式 | `enc:v1:` + 标准 base64（带 `=` 填充）编码的 `nonce(12) ‖ ciphertext ‖ tag(16)` |
| 密钥 | 环境变量 `POOL_KEY_ENCRYPTION_KEY`：标准 base64 编码的 32 字节。New API 和网关配置同一把（同一个 k8s Secret，各自挂载） |
| 未配置 | New API 拒绝创建供应商 key，返回 `POOL_KEY_ENCRYPTION_KEY is not set: supplier keys cannot be stored`，不回退明文 |
| 实现 | New API：`common.EncryptPoolKey` / `common.DecryptPoolKey`（`common/pool_crypto.go`）。New API 自己不解密（它不转发），解密函数供测试与对照 |
| 换钥 | 前缀里的 `v1` 是格式版本。MVP 不做在线换钥；需要换时另定 `v2` 并双读 |

**测试向量**（`common/pool_crypto_test.go` 的 `TestPoolKeyVector` 校验同一组值，并已用 Python `cryptography` 的 AESGCM 独立复算一致。密钥是公开的测试值 `00 01 … 1f`，不是任何环境在用的密钥）

| 项 | 值 |
| --- | --- |
| 密钥（base64） | `AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=`（字节 `0x00`–`0x1f`） |
| nonce（hex） | `000102030405060708090a0b` |
| 明文 | `test-access-key\|test-secret\|us-east-1` |
| 存储值 | `enc:v1:AAECAwQFBgcICQoLM2elb+iEoXjoMuSm2owBEfez9EDdCDofSgKR+WgaLddgY9rRnvr7XtKmRJoF51qGT8FX8c0=` |

网关解密参考（Go）：

```go
func decryptPoolKey(key []byte, value string) (string, error) {
	const prefix = "enc:v1:"
	if len(key) != 32 || !strings.HasPrefix(value, prefix) {
		return "", errors.New("invalid encrypted supplier key")
	}
	sealed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(value, prefix))
	if err != nil || len(sealed) < 12+16 {
		return "", errors.New("invalid encrypted supplier key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plain, err := aead.Open(nil, sealed[:12], sealed[12:], nil)
	if err != nil {
		return "", errors.New("invalid encrypted supplier key") // 不要把密文或明文带进错误和日志
	}
	return string(plain), nil
}
```

明文只在网关进程内存里存在：不进日志、指标标签、错误信息、Redis。

### 4.1 重复凭证：先到先得 + 候补

同一把凭证可能被不止一家供应商上传。规则（12-01 定，方案 A）：

| 情况 | New API 的处理 |
| --- | --- |
| 同一家已上过这把（未下线，持有或候补都算），又上一次 | 拒绝，原因 `credential_unavailable`，并带上本家已有那条的 `existing_channel_id`、`existing_name`（12-07，变更记录第 22 条） |
| 别家已持有，这家再上 | 照常建行，`pool_standby = true`（候补）；号商看到 `pool_status = standby` |
| 没有任何未下线的持有者 | 照常建行，`pool_standby = false`（持有） |
| 持有者下线（软删除，号商或管理员） | 同一事务里把这把凭证**最早建的**（`id` 最小）候补转正：`pool_standby = false`，触发器给它新的 `pool_rev` |
| 任何一行改 key（`PUT` 带非空 `key`） | 拒绝（`credential_immutable`，第 7 节）。凭证只在上传时判定一次，之后一行的持有 / 候补身份只会因转正而变 |

**指纹**：`channels.key_fingerprint`（varchar(64)，带索引）= `hex(HMAC-SHA256(POOL_KEY_FINGERPRINT_KEY, 规范化凭证))`。`POOL_KEY_FINGERPRINT_KEY` 是标准 base64，解码后至少 32 字节；没配置或太短时 New API 拒绝创建供应商 key，不回退。不用不带密钥的散列：拿到库的人不能拿已知凭证去撞。规范化：

| 类型 | 规范化 |
| --- | --- |
| AWS、Azure、Anthropic、GCP `api_key` | 去首尾空白后的整串。AWS 的 `aws_api_type` 不参与：同一把 key 不论 InvokeModel 还是 Mantle 都算同一把 |
| GCP 服务账号 JSON | `client_email` + `\x00` + `private_key_id`（各自去首尾空白）。同一把 JSON 换排版、换键顺序，指纹相同 |

**并发兜底**：两个部分唯一索引（PG 和 SQLite 都建；MySQL 不支持供应商渠道）。New API 先查后写，写入撞索引时重新判定一次（最多 3 次），所以两家同时上同一把，只有一行持有，另一行是候补。

```sql
CREATE UNIQUE INDEX uidx_channels_key_fingerprint_holder ON channels (key_fingerprint)
    WHERE key_fingerprint <> '' AND pool_removed_at = 0 AND pool_standby = false;
CREATE UNIQUE INDEX uidx_channels_key_fingerprint_supplier ON channels (supplier_id, key_fingerprint)
    WHERE key_fingerprint <> '' AND pool_removed_at = 0;
```

**网关看到什么**：候补行被行级策略挡住，网关读不到，也就不会给它写 `key_stats`。转正时这一行开始出现在网关的全量读里（也带着新的 `pool_rev`），网关把它当新 key。持有者下线照常是 `removed`。只有「下线」释放凭证：网关把 key 判成 `dead` 不会让候补转正，要等持有者把它下掉。

**已知代价**：后来的那家看到 `standby`，就知道这把凭证别人也上过。这是方案 A 固有的，没有办法既让他照常上传又不让他知道。

## 5. `suppliers`、`pool_model_map`、`key_stats`

`suppliers` 和 `pool_model_map` 由 New API 启动迁移建（下列 DDL 是 PG 上的实际结构，供网关对照，不需要手工执行）：

```sql
CREATE TABLE suppliers (
    id          BIGSERIAL PRIMARY KEY,
    code        VARCHAR(64)  NOT NULL,           -- 内置供应商 code = 'internal'，启动时保证存在
    name        VARCHAR(128) NOT NULL DEFAULT '',
    target_tpm  BIGINT       NOT NULL DEFAULT 0, -- 我们希望这一家提供的容量，运营设置
    status      BIGINT       NOT NULL DEFAULT 1, -- 1 启用，2 停用
    is_internal BOOLEAN      NOT NULL DEFAULT false, -- 12-03：我们自己的账号，网关只在标了 internal 的号池里用它的 key。建好后不变
    created_at  BIGINT,                          -- unix 秒
    updated_at  BIGINT                           -- unix 秒
);
CREATE UNIQUE INDEX idx_suppliers_code ON suppliers (code);

CREATE TABLE pool_model_map (
    id             BIGSERIAL PRIMARY KEY,
    model          VARCHAR(255) NOT NULL,             -- 我们的模型名（channels.models 里的名字）
    cloud_type     VARCHAR(16)  NOT NULL,             -- aws / azure / gcp / anthropic / vercel / openrouter
    region         VARCHAR(64)  NOT NULL DEFAULT '*', -- 区域或区域组（us-east-1、europe-west4、eastus、eu…）；'*' = 兜底
    upstream_model VARCHAR(255) NOT NULL,             -- 该云、该区域上的模型或部署名
    enabled        BOOLEAN      NOT NULL DEFAULT true,
    output_burndown NUMERIC(6,2) NOT NULL DEFAULT 1   -- 12-02：1 个输出 token 折几个配额 token（管理员录入，0.01–100，最多两位小数）
);
CREATE UNIQUE INDEX idx_pool_model_map_model_cloud_region ON pool_model_map (model, cloud_type, region);
```

`pool_model_map` 的用法：网关按 key 的区域查（AWS 取 key 明文末段，GCP 取 `vertex_region`，Azure 取它自己知道的资源区域），查不到用 `region = '*'` 的行；只用 `enabled = true` 的行。`region` 的取值由管理员录入，New API 只校验格式（`*` 或 `^[a-z0-9][a-z0-9-]{0,63}$`），不校验是不是真实区域。New API 校验号商填的模型名时不看区域：该模型在该云类型下任一区域有启用行即通过。

`key_stats` 由部署以 `newapi_app` 身份执行（`deploy/vendor-iso/sql/02_key_stats.sql` 与下面一致，另带给已建好的表补列的 `ALTER`）：

```sql
CREATE TABLE IF NOT EXISTS key_stats (
    channel_id            BIGINT PRIMARY KEY,                       -- = channels.id
    state                 VARCHAR(16)  NOT NULL DEFAULT 'pending',  -- pending/active/cooling/dead/removed
    state_reason          VARCHAR(64)  NOT NULL DEFAULT '',         -- 只放分类（见下表）；上游原文在 state_detail（12-07）
    state_since           TIMESTAMPTZ  NOT NULL DEFAULT now(),
    active_at             TIMESTAMPTZ,                              -- 第一次进 active
    ended_at              TIMESTAMPTZ,                              -- 进 dead 或 removed
    cooldown_until        TIMESTAMPTZ,                              -- 此刻的值：冷却截止
    cooldown_count        BIGINT       NOT NULL DEFAULT 0,          -- 累计：进冷却的次数
    ramp_pct              INT          NOT NULL DEFAULT 0,          -- 此刻的值：当前台阶比例 0–100
    effective_tpm         BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：此刻实际可用的每分钟 token 上限（台阶与限流后自动调低叠加后）
    last_min_tokens       BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：上一分钟 token
    last_min_requests     BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：上一分钟请求数
    last_min_rate_limited BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：上一分钟被限流（429）的次数
    last_min_errors       BIGINT       NOT NULL DEFAULT 0,          -- 此刻的值：上一分钟其它错误的次数
    requests              BIGINT       NOT NULL DEFAULT 0,          -- 累计
    rate_limited          BIGINT       NOT NULL DEFAULT 0,          -- 累计
    errors_total          BIGINT       NOT NULL DEFAULT 0,          -- 累计：除限流外的其它错误次数
    input_tokens          BIGINT       NOT NULL DEFAULT 0,          -- 累计
    output_tokens         BIGINT       NOT NULL DEFAULT 0,          -- 累计
    cache_read_tokens     BIGINT       NOT NULL DEFAULT 0,          -- 累计
    cache_write_tokens    BIGINT       NOT NULL DEFAULT 0,          -- 累计
    list_cost_usd         NUMERIC(18,6) NOT NULL DEFAULT 0,         -- 累计：官方标价，不含折扣
    last_used_at          TIMESTAMPTZ,                              -- 最近一次被使用
    at_ms                 BIGINT       NOT NULL DEFAULT 0,          -- 最后一次写入的时间（毫秒）；不用来挡旧快照
    updated_at            TIMESTAMPTZ  NOT NULL DEFAULT now(),
    state_detail          TEXT         NOT NULL DEFAULT '',         -- 12-07：触发当前状态（冷却、判死）的那次失败的 error_message；回到生效时清空
    last_error_at         TIMESTAMPTZ,                              -- 12-07：最近一次失败的时间
    last_error_source     VARCHAR(16)  NOT NULL DEFAULT '',         -- 12-07：同 pool_request_logs.error_source（第 5.4 节）
    last_error_status     INT          NOT NULL DEFAULT 0,          -- 12-07：上游 HTTP 状态码，拿不到为 0
    last_error_message    TEXT         NOT NULL DEFAULT '',         -- 12-07：同 pool_request_logs.error_message（第 5.4 节）
    last_error_request_id VARCHAR(128) NOT NULL DEFAULT '',         -- 12-07：同 pool_request_logs.upstream_request_id
    model_blocks          JSONB        NOT NULL DEFAULT '{}'::jsonb -- 12-07：按模型临时停用，键是我们的模型名，格式见第 5.4 节
);
```

12-07 之前建的表由 `sql/02e_upstream_error_detail.sql` 补最后七列（第 5.4 节）。

**状态与原因**（网关写 `state`、`state_reason`；New API 照下表显示）

| `state` | 含义 | `state_reason` |
| --- | --- | --- |
| `pending` | 待验证（还没进过准入，或这把 key 还没有 `key_stats` 行） | 空；`egress_invalid`（这把 key 填的出口代理链接解不开或格式不对）、`egress_missing`（没填出口代理，而收它的网关号池也没有配出口），这两种都不调度；`quota_group_mismatch`（进了配额组但不能按组调度）；`apim_disabled`（12-05：Azure APIM 形态被网关的 `pool_store.azure_apim_enabled` 关掉，不调度、不过准入，开关打开后重新过准入） |
| `active` | 生效 | 空 |
| `cooling` | 冷却，到 `cooldown_until` 自动恢复 | `rate_limited`（限流）、`daily_limit`（每日额度，长冷却）、`upstream_errors`（连续上游错误） |
| `dead` | 已死亡 | `banned`（被封）、`unauthorized`（凭证无效）、`billing`（欠费）、`model_unavailable`（没开通模型）、`admission_failed`（准入没过）、`cooling_exhausted`（多次冷却后仍不可用）、`unsupported_type`（不支持的形态） |
| `removed` | 已下线 | `removed` |

- New API 对 `pool_removed_at > 0` 的 key 一律显示 `removed`，不管 `key_stats.state`；网关还没写 `removed` 时原因显示 `removed`，`ended_at` 用 `pool_removed_at` 兜底。
- `state` 是表外的值时显示 `pending`；`state_reason` 不做映射，**原样透传**给号商（表外的原因也照原样给）。
- 候补（`standby`）是 New API 自己的状态，不在 `key_stats` 里（网关看不到候补行）。

**写入语义**

| 列 | 谁写、何时 | 怎么写 |
| --- | --- | --- |
| 状态列：`state`、`state_reason`、`state_since`、`active_at`（首次）、`ended_at` | 状态变化时即时写，任一副本 | 按 `channel_id` upsert，只更新这几列和 `at_ms`、`updated_at` |
| 累计列：`requests`、`rate_limited`、`errors_total`、四段 token、`list_cost_usd`、`cooldown_count`、`last_used_at` | 各副本每 30 秒写自己这段时间攒下的增量，只写有变化的 key；正常退出前先刷完 | `SET x = key_stats.x + EXCLUDED.x`；`last_used_at` 取两者较大。写失败的那批留着下次一起写。进程崩溃最多丢 30 秒增量（号商参考用，不是账单） |
| 此刻的值：`ramp_pct`、`effective_tpm`、`last_min_tokens`、`last_min_requests`、`last_min_rate_limited`、`last_min_errors`、`cooldown_until` | 每 30 秒由一个抢到锁的副本从 Redis 读出来写 | 覆盖写 |
| `at_ms`、`updated_at` | 上面每种写入都带 | `at_ms` = 这次写入的时间（毫秒），`updated_at = now()`。不做 `WHERE key_stats.at_ms <= ...` 条件 |

累计值在 key 死亡或下线后保留，不清零。网关发现 key 下线（第 2 节判定规则）后把 `state` 写成 `removed`、`state_reason` 写成 `removed`、`ended_at` 写成下线时间。

```sql
-- 状态即时写（任一副本）
INSERT INTO key_stats (channel_id, state, state_reason, state_since, active_at, ended_at, at_ms, updated_at)
VALUES ($1, $2, $3, now(), $4, $5, $6, now())
ON CONFLICT (channel_id) DO UPDATE SET
    state = EXCLUDED.state, state_reason = EXCLUDED.state_reason, state_since = EXCLUDED.state_since,
    active_at = COALESCE(key_stats.active_at, EXCLUDED.active_at),
    ended_at = EXCLUDED.ended_at, at_ms = EXCLUDED.at_ms, updated_at = now();

-- 累计值按增量加（各副本每 30 秒；$2–$10 是本副本这段时间的增量）
INSERT INTO key_stats (channel_id, requests, rate_limited, errors_total, input_tokens, output_tokens,
    cache_read_tokens, cache_write_tokens, list_cost_usd, cooldown_count, last_used_at, at_ms, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, now())
ON CONFLICT (channel_id) DO UPDATE SET
    requests = key_stats.requests + EXCLUDED.requests,
    rate_limited = key_stats.rate_limited + EXCLUDED.rate_limited,
    errors_total = key_stats.errors_total + EXCLUDED.errors_total,
    input_tokens = key_stats.input_tokens + EXCLUDED.input_tokens,
    output_tokens = key_stats.output_tokens + EXCLUDED.output_tokens,
    cache_read_tokens = key_stats.cache_read_tokens + EXCLUDED.cache_read_tokens,
    cache_write_tokens = key_stats.cache_write_tokens + EXCLUDED.cache_write_tokens,
    list_cost_usd = key_stats.list_cost_usd + EXCLUDED.list_cost_usd,
    cooldown_count = key_stats.cooldown_count + EXCLUDED.cooldown_count,
    last_used_at = GREATEST(key_stats.last_used_at, EXCLUDED.last_used_at),
    at_ms = EXCLUDED.at_ms, updated_at = now();

-- 此刻的值覆盖写（单副本，每 30 秒）
INSERT INTO key_stats (channel_id, ramp_pct, effective_tpm, last_min_tokens, last_min_requests,
    last_min_rate_limited, last_min_errors, cooldown_until, at_ms, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
ON CONFLICT (channel_id) DO UPDATE SET
    ramp_pct = EXCLUDED.ramp_pct, effective_tpm = EXCLUDED.effective_tpm,
    last_min_tokens = EXCLUDED.last_min_tokens, last_min_requests = EXCLUDED.last_min_requests,
    last_min_rate_limited = EXCLUDED.last_min_rate_limited, last_min_errors = EXCLUDED.last_min_errors,
    cooldown_until = EXCLUDED.cooldown_until, at_ms = EXCLUDED.at_ms, updated_at = now();
```

`key_stats` 里不放凭证、业务模型编号、场景、用户、prompt、回复。上游错误原文（12-07 起）只放在 `state_detail`、`last_error_message`、`model_blocks` 的 `message` 里，规则同第 5.4 节（内容审核拦截类不放原文）。

12-07 新列的写法（网关实现，以网关为准）：状态变化时连同 `state`、`state_reason` 写 `state_detail`（回到 `active` 时清空）；每次失败按 key 合并、只留最新一条，由后台写 `last_error_*`，不在请求路径上等 PG；`model_blocks` 停用时 `model_blocks || jsonb_build_object(模型, 条目)`，这把 key 上这个模型成功一次就 `model_blocks - 模型`。

### 5.1 配额组（12-02）

`quota_groups` 和 `quota_group_limits` 由 New API 启动迁移建（下列 DDL 是 PG 上的实际结构，供网关对照，不需要手工执行）。一个组 = 一家供应商的一个云账号（在一个区域，或 `*` 不限区域）；组内 key 共享组的额度，key 自己的 `declared_*` 照常生效，两者取更严。

```sql
CREATE TABLE quota_groups (
    id                  BIGSERIAL     PRIMARY KEY,
    supplier_id         BIGINT        NOT NULL,                -- = suppliers.id；号商只看得到、只改得了本家的组
    name                VARCHAR(64)   NOT NULL,                -- 同一家内唯一（网关不用）
    cloud_type          VARCHAR(16)   NOT NULL,                -- aws / azure / gcp / anthropic / vercel / openrouter
    region              VARCHAR(64)   NOT NULL DEFAULT '*',    -- '*' = 不限区域；否则组内 key 都是这个区域
    aws_api_type        VARCHAR(16)   NOT NULL DEFAULT '',     -- aws 组：invoke_model / mantle（恒有值）；其它云 ''
    account_fingerprint VARCHAR(64)   NOT NULL DEFAULT '',     -- 账号标识的 HMAC（New API 本期不写，空串 = 未知）；网关用它识别同账号
    account_label       VARCHAR(128)  NOT NULL DEFAULT '',     -- 号商填的显示名（网关不用）
    declared_tpm        BIGINT        NOT NULL DEFAULT 0,      -- 每个模型的默认每分钟 token 上限；0 = 没声明
    declared_tpm_start  BIGINT        NOT NULL DEFAULT 0,      -- 起步额度；0 = 没声明
    declared_rpm        BIGINT        NOT NULL DEFAULT 0,      -- 每个模型的默认每分钟请求数上限；0 = 没声明
    declared_tpd        BIGINT        NOT NULL DEFAULT 0,      -- 每日 token（跨模型，输出按 output_burndown 加权）；0 = 没声明
    daily_usd_limit     NUMERIC(18,6) NOT NULL DEFAULT 0,      -- 每日美元上限；0 = 没声明
    status              BIGINT        NOT NULL DEFAULT 1,      -- 1 启用，2 停用（组内 key 全停）
    created_at          BIGINT,                                -- unix 秒
    updated_at          BIGINT                                 -- unix 秒
);
CREATE UNIQUE INDEX uq_quota_groups_supplier_name ON quota_groups (supplier_id, name);
CREATE INDEX idx_quota_groups_supplier_id ON quota_groups (supplier_id);
CREATE INDEX idx_quota_groups_account_fingerprint ON quota_groups (account_fingerprint);

CREATE TABLE quota_group_limits (
    group_id     BIGINT       NOT NULL,                        -- = quota_groups.id
    model        VARCHAR(255) NOT NULL,                        -- 我们的模型名
    declared_tpm BIGINT       NOT NULL DEFAULT 0,              -- 这个模型的每分钟 token 上限，覆盖组的 declared_tpm；0 = 没声明
    declared_rpm BIGINT       NOT NULL DEFAULT 0,              -- 同上，每分钟请求数
    PRIMARY KEY (group_id, model)
);
```

| 情况 | 网关应视为 |
| --- | --- |
| `channels.quota_group_id = 0` | 不在组，行为与 12-02 之前完全相同 |
| `quota_group_id > 0` 且读到了该组 | 进组：组桶与 key 桶同时限流，取更严；key 的 `declared_tpm = 0` 表示只受组限制 |
| `quota_group_id > 0` 但组读不到，或组与 key 不匹配（`supplier_id`、云类型、`aws_api_type`、区域不符） | 不调度这把 key（New API 不会写出这种行，出现即异常） |
| 组 `status = 2` | 组内 key 全部暂停接流量 |
| 某模型在 `quota_group_limits` 有行 | 该模型用这一行的 `declared_tpm` / `declared_rpm`（`0` 回落到组的值）；没有行用组的值 |

`group_stats` 由部署以 `newapi_app` 身份执行（`deploy/vendor-iso/sql/02b_group_stats.sql` 与下面一致）：

```sql
CREATE TABLE IF NOT EXISTS group_stats (
    group_id              BIGINT        NOT NULL,                  -- = quota_groups.id
    model                 VARCHAR(255)  NOT NULL DEFAULT '*',      -- 我们的模型名；'*' = 全组（跨模型的日额度、组状态）
    ep                    VARCHAR(16)   NOT NULL DEFAULT 'rt',     -- rt = InvokeModel / 原厂等，mantle = Bedrock Mantle
    state                 VARCHAR(16)   NOT NULL DEFAULT 'active', -- active / cooling / disabled
    state_reason          VARCHAR(64)   NOT NULL DEFAULT '',       -- 只放分类（见下表），不放上游原文
    state_since           TIMESTAMPTZ   NOT NULL DEFAULT now(),
    cooldown_until        TIMESTAMPTZ,                             -- 此刻的值：冷却截止
    cooldown_count        BIGINT        NOT NULL DEFAULT 0,        -- 累计：进冷却的次数
    ramp_pct              INT           NOT NULL DEFAULT 0,        -- 此刻的值：当前台阶比例 0–100
    effective_tpm         BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：此刻实际可用的每分钟 token 上限
    last_min_tokens       BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：上一分钟加权 token
    last_min_requests     BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：上一分钟请求数
    last_min_rate_limited BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：上一分钟被限流（429）的次数
    last_min_errors       BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：上一分钟其它错误的次数
    day_tokens            BIGINT        NOT NULL DEFAULT 0,        -- 此刻的值：当日（UTC）加权 token
    day_usd               NUMERIC(18,6) NOT NULL DEFAULT 0,        -- 此刻的值：当日美元（官方标价）
    at_ms                 BIGINT        NOT NULL DEFAULT 0,        -- 最后一次写入的时间（毫秒）
    updated_at            TIMESTAMPTZ   NOT NULL DEFAULT now(),
    PRIMARY KEY (group_id, model, ep)
);
```

- 一行 = 一个组 × 一个模型（`*` = 全组）× 一个端点。累计用量不在这里：New API 对 `key_stats` 按 `channels.quota_group_id` 求和给号商看。
- 写法同 `key_stats`：`state`、`state_reason`、`state_since` 状态变化时即时写；`cooldown_count` 按增量累加；其余「此刻的值」由单副本每 30 秒覆盖写；每次写入带 `at_ms`、`updated_at = now()`。New API 只读，`state`、`state_reason` 原样显示。
- 汇总的 `capacity_tpm_current` 用组的 `model = '*'`、`ep` = 组的端点（`aws_api_type = mantle` 为 `mantle`，其余 `rt`）那一行的 `effective_tpm`。

| `state` | 含义 | `state_reason` |
| --- | --- | --- |
| `active` | 生效 | 空 |
| `cooling` | 冷却，到 `cooldown_until` 自动恢复 | `rate_limited`（组 × 模型的普通 429）、`daily_limit`（组每日额度 / TPD 429，整组） |
| `disabled` | 停用 | `group_disabled`（`quota_groups.status = 2`）、`banned_alert`（组内 key 被封后对组告警）等；表外的原因原样透传 |

**网关侧建议（未实现，网关仓库实现时以网关为准）**

- 组桶与 key 桶在同一个 Lua 脚本里原子同扣，两个上限取更严，不分两步扣。
- 普通 429：冷却到「组 × 模型」，key 不再累计连续冷却次数（不因组被限流把 key 判死）；TPD（每日 token）429：整组冷却到次日。
- 封号、凭证无效仍按单把 key 判死，只对组告警。
- 组读不到、组停用、组与 key 不匹配（见上表）时不调度该 key。
- 记账口径：组桶按「输入 + 缓存写 + 输出 × `output_burndown`」计 token（`output_burndown` 取 `pool_model_map` 该模型该云该区域那一行，缺省 1）。

### 5.2 号池请求日志 `pool_request_logs`（12-03）

目的：号商（主要是 Corewise）在「使用日志」页看到自己每把 key 被网关用的每一次请求，页面与 New API 经典版使用日志一致。不进 New API 的 `logs` 表（那张表跟计费、用户额度绑定，混进去会污染账单和统计）。

由部署以 `newapi_app` 身份执行（`deploy/vendor-iso/sql/02c_pool_request_logs.sql` 与下面一致；在 03 之前；New API 代码不建、不迁移）：

```sql
CREATE TABLE IF NOT EXISTS pool_request_logs (
    id                 bigserial PRIMARY KEY,
    log_id             uuid,                               -- 网关入队时为每行生成，重试沿用同一个；唯一索引 + ON CONFLICT DO NOTHING 防重试重复写
    created_at         timestamptz  NOT NULL,              -- 这次尝试开始的时间
    request_id         varchar(64)  NOT NULL DEFAULT '',   -- 网关请求 ID（同一请求的多次尝试相同）
    attempt            integer      NOT NULL DEFAULT 1,    -- 本请求里第几次尝试（从 1 起）
    channel_id         bigint       NOT NULL,              -- = channels.id（key 编号，不是 key 值）
    supplier_id        bigint       NOT NULL,              -- 写入时这把 key 的 channels.supplier_id（网关快照里的）
    quota_group_id     bigint       NOT NULL DEFAULT 0,    -- 写入时的 channels.quota_group_id，0 = 不在组
    pool               varchar(64)  NOT NULL DEFAULT '',   -- 号池名
    model              varchar(128) NOT NULL DEFAULT '',   -- 我们的模型名（号池候选上的 model）
    upstream_model     varchar(160) NOT NULL DEFAULT '',   -- 发给上游的模型标识（pool_model_map 查出来的）
    stream             boolean      NOT NULL DEFAULT false,
    outcome            varchar(32)  NOT NULL,              -- pool.Outcome：ok / rate_limited / auth_failed / billing / upstream / client_error / banned / model_unavailable / daily_limit / model_legacy ...
    error_type         varchar(48)  NOT NULL DEFAULT '',   -- 网关错误分类（provider.CallError.Type/Reason），只放分类；原文在 error_message（12-07）
    upstream_status    integer      NOT NULL DEFAULT 0,    -- 上游 HTTP 状态码，拿不到为 0
    latency_ms         integer      NOT NULL DEFAULT 0,    -- 这次尝试总耗时
    ttft_ms            integer      NOT NULL DEFAULT 0,    -- 流式首字耗时；非流式 0
    input_tokens       bigint       NOT NULL DEFAULT 0,    -- 未命中缓存的输入
    output_tokens      bigint       NOT NULL DEFAULT 0,
    cache_read_tokens  bigint       NOT NULL DEFAULT 0,
    cache_write_tokens bigint       NOT NULL DEFAULT 0,
    list_cost_usd      double precision NOT NULL DEFAULT 0, -- 与 key_stats.list_cost_usd 同一价表算的官方标价，不是账单
    finish_reason      varchar(32)  NOT NULL DEFAULT '',
    kind                varchar(16)  NOT NULL DEFAULT 'request', -- 12-07：request 真实流量；admit 准入测试
    error_source        varchar(16)  NOT NULL DEFAULT '',        -- 12-07：成功为空；取值见第 5.4 节
    error_message       text         NOT NULL DEFAULT '',        -- 12-07：上游原文或业务层的说明，见第 5.4 节
    upstream_request_id varchar(128) NOT NULL DEFAULT ''         -- 12-07：上游响应头里的请求 ID，拿不到为空
);
CREATE INDEX IF NOT EXISTS idx_prl_supplier_time ON pool_request_logs (supplier_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_prl_channel_time  ON pool_request_logs (channel_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_prl_time          ON pool_request_logs (created_at);
CREATE INDEX IF NOT EXISTS idx_prl_request       ON pool_request_logs (request_id);

ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS log_id uuid;
CREATE UNIQUE INDEX IF NOT EXISTS uidx_prl_log_id ON pool_request_logs (log_id);
```

授权：`sql/03_gateway_grants.sql` 的默认权限（第 6 节两句 `ALTER DEFAULT PRIVILEGES`）已覆盖 `newapi_app` 新建的表和序列，所以 `gateway_pool` 自动有这张表的 `SELECT, INSERT, UPDATE, DELETE` 和 `pool_request_logs_id_seq` 的 `USAGE, SELECT, UPDATE`，03 不改；`sql/90_verify.sql` 核对表存在且 owner 为 `newapi_app`、`gateway_pool` 对它有 `INSERT, SELECT, DELETE`、对序列有 `USAGE`。

12-07 之前建的表由 `sql/02e_upstream_error_detail.sql` 补最后四列（第 5.4 节）。

**不写的东西（硬约束）**：key 值或任何凭据片段、prompt / 回复、调用方身份（caller、sticky key、用户 ID、token 名）。上游错误原文 12-07 起要写（`error_message`），但内容审核拦截类不写原文（上游会回显用户输入），见第 5.4 节。

**网关怎么写**（网关仓库实现，以网关为准）

- 每次号池候选上的尝试，只要真的向上游发了请求（`outcome != unused`）就写一行；占了名额但没发请求的（`unused`）、池耗尽没挑出 key 的不写。12-07 起准入测试的每次测试也写一行，`kind = 'admit'`。
- 异步：请求路径上只入内存队列（满了丢最新的，计数进指标 `llmgw_pool_request_log_dropped_total`），后台每 2 秒或攒满 500 行用一条 `INSERT ... SELECT FROM unnest(...)` 写入；写失败的批次重试 1 次后丢弃并计数，不挡请求；正常退出前先刷完。
- 表不存在（SQLSTATE 42P01）时只告警一次、之后静默丢弃，表建好后自动恢复（每分钟重试一次）。
- 保留 30 天：抢到 `key_stats` 覆盖写那把锁的副本每 10 分钟删一批 `created_at < now() - interval '30 days'`（每批 `LIMIT 5000` 用 `ctid IN (SELECT ...)`，循环到删不满为止）。
- 开关：pool_store 配置 `request_logs.enabled`，默认 true；`retention_days` 默认 30。

New API 怎么读见第 7 节「号池请求日志」。

### 5.3 号池消耗统计 `pool_usage_hourly`（12-03）

目的：号商和管理员按小时或按天（北京时间）看、导出每把 key 的请求数、token 和官方标价金额。明细 `pool_request_logs` 只留 30 天，这张表留 5 年；补录（明细之前的历史，来自监控指标按小时拆分）也进这张表。

由部署以 `newapi_app` 身份执行（`deploy/vendor-iso/sql/02d_pool_usage_hourly.sql` 与下面一致；在 02c 之后；New API 代码不建、不迁移）：

```sql
CREATE TABLE IF NOT EXISTS pool_usage_hourly (
    hour_start         timestamptz  NOT NULL,              -- 整点（UTC 存储；按北京时间合天在查询时做）
    channel_id         bigint       NOT NULL,              -- key = channels.id
    model              varchar(128) NOT NULL DEFAULT '',   -- pool_request_logs.model（我们的模型名）
    source             smallint     NOT NULL DEFAULT 0,    -- 0 = 日志汇总（定时任务写，会被重算覆盖）；1 = 补录（一次性脚本写，任务永不覆盖）
    supplier_id        bigint       NOT NULL,
    quota_group_id     bigint       NOT NULL DEFAULT 0,
    cloud_type         varchar(32)  NOT NULL DEFAULT '',   -- 汇总时从 channels 取（New API 判云类型的现有函数）
    region             varchar(64)  NOT NULL DEFAULT '',   -- 汇总时从 channels.pool_region 取
    requests           bigint       NOT NULL DEFAULT 0,
    success            bigint       NOT NULL DEFAULT 0,    -- outcome = 'ok'
    rate_limited       bigint       NOT NULL DEFAULT 0,    -- outcome = 'rate_limited'
    errors             bigint       NOT NULL DEFAULT 0,    -- 其余 outcome
    input_tokens       bigint       NOT NULL DEFAULT 0,
    output_tokens      bigint       NOT NULL DEFAULT 0,
    cache_read_tokens  bigint       NOT NULL DEFAULT 0,
    cache_write_tokens bigint       NOT NULL DEFAULT 0,
    list_cost_usd      double precision NOT NULL DEFAULT 0, -- = sum(pool_request_logs.list_cost_usd)，官方标价，不在 New API 里重算
    updated_at         timestamptz  NOT NULL DEFAULT now(),
    PRIMARY KEY (hour_start, channel_id, model, source)
);
CREATE INDEX IF NOT EXISTS idx_puh_supplier_hour ON pool_usage_hourly (supplier_id, hour_start);
```

不分区；保留 5 年；**系统不做任何自动清理**（要清由人工删）。授权：03 的默认权限已覆盖 `newapi_app` 新建的表，03 不改；`sql/90_verify.sql` 核对表存在且 owner 为 `newapi_app`。

**汇总任务**（New API，`model/pool_usage_hourly.go` 的 `RefreshPoolUsageHourly`，`service/pool_usage_hourly_task.go` 起）

- 只在主节点跑（`common.IsMasterNode`，即 `NODE_TYPE` 不是 `slave`），启动时跑一次，之后每 5 分钟一次；同一进程上一轮没跑完时跳过这一轮。PG 上每个事务开头 `pg_try_advisory_xact_lock(8101816765911495521)`（常量 `0x706f6f6c5f757361`），拿不到就结束这一轮、不写水位（多个主节点不会同时汇总）；SQLite 不加锁。MySQL 不支持，任务跳过、接口返回空。
- 范围 `[from, to)`：`to` = 当前整点 + 1 小时（含进行中的小时）；`from` = min(当前整点 − 3 小时, 水位)，且不早于 now − 30 天（向上取整到整点：明细保留期内还完整的最早一小时，避免用被网关删掉一半的明细覆盖已经汇总好的整小时）。没有水位（首次）时 `from` = now − 30 天（同样取整）。范围超过 1 天时按天分批，每批一个事务。
- 每批一个事务：`DELETE FROM pool_usage_hourly WHERE source = 0 AND hour_start >= from AND hour_start < to`，再 `INSERT … SELECT` 从 `pool_request_logs`（`created_at` 在 `[from, to)`）按 (`date_trunc('hour', created_at, 'UTC')`, `channel_id`, `model`) 汇总：`requests` = 行数，`success` = `outcome = 'ok'`，`rate_limited` = `outcome = 'rate_limited'`，`errors` = 其余，token 与 `list_cost_usd` 求和；`supplier_id`、`quota_group_id` 取该组最新一行（`created_at DESC, id DESC`）的值；`cloud_type` 由 `channels.type` 按 New API 判云类型的函数（`model.PoolCloudType`：33 → `aws`、3 → `azure`、41 → `gcp`、14 → `anthropic`）换算，`region` = `channels.pool_region`，渠道不在了都是 `''`。`source = 1` 的行永不动。
- 全部批次成功后写 `options`：`PoolUsageHourlyWatermark` = `to − 3h`、`PoolUsageHourlyLastRunAt` = 本轮开始时间（都是 unix 秒）。直接写 `options` 表，不走 `UpdateOption`（不触发全节点重载配置）；接口直接从表里读，任何节点看到的都一样。
- 失败（任一批）只打日志，水位不动，下轮从同一水位重来；不影响其它功能。`pool_usage_hourly` 或 `pool_request_logs` 不存在时什么都不做。
- 补录脚本（不在 New API 里）写 `source = 1` 的行，同一 (整点, key, 模型) 可以与 `source = 0` 的行并存；接口把两者相加，来源标 `mixed`。

New API 怎么读见第 7 节「号池消耗统计」。

### 5.4 上游报错原文（12-07）

目的：号商在自己的面板上看到每次失败的尝试、每把 key 当前状态的原因，都附模型方返回的原文和上游请求 ID，拿去找云厂商不用再经过我们。分类（`outcome`、`error_type`、`state_reason`）照旧，调度和统计靠它；原文**并排**给，不改写、不翻译。

`error_source`（`pool_request_logs.error_source`、`key_stats.last_error_source`）：

| 取值 | 含义 |
| --- | --- |
| 空 | 成功 |
| `upstream` | 上游回了错误响应 |
| `stream` | 流式中途上游发来错误事件 |
| `timeout` | 业务层超时断开 |
| `canceled` | 业务层取消 |
| `network` | 连接上游失败 |

`error_message`（`pool_request_logs.error_message`、`key_stats.last_error_message`、`state_detail`）：

| `error_source` | 内容 |
| --- | --- |
| `upstream` / `stream` | 上游响应体原文，压成一行，抹掉形似密钥的片段，最多 4096 字符。内容审核拦截类固定写 `内容审核拦截，原文不提供` |
| `timeout` | `业务层超时断开：发出请求后 15000 ms 内未收到首个 token`；`业务层超时断开：首个 token 之后 30000 ms 内无新数据`；`业务层超时断开：单次请求超过 40000 ms`。能判断时追加 `（已收到上游响应头）` 或 `（未收到上游响应头）`。数字取当次实际生效的上限 |
| `canceled` | `业务层取消请求` |
| `network` | `连接上游失败：<底层错误>`，去掉代理地址、主机名、IP、端口和口令，只留错误本身（如 `connection refused`、`TLS handshake timeout`、`EOF`） |

措辞不暴露内部架构：一律称「业务层」，不出现网关、Backend、跳板机、出口地址这些词。原文里不能出现凭证：网关写入前统一抹掉这把 key 的全部 secret 和形似密钥的片段。

`upstream_request_id`（`key_stats.last_error_request_id` 同）：上游响应头里按顺序取第一个非空的 `x-amzn-requestid`、`x-amzn-request-id`、`request-id`、`apim-request-id`、`x-ms-request-id`、`x-request-id`、`x-vercel-id`；错误响应体里带了 `request_id` 字段的也取（Anthropic 的 `req_…`）。拿不到为空。

`model_blocks`（`key_stats`，jsonb，默认 `{}`）：按模型临时停用，键是我们的模型名。

```json
{
  "claude-opus-5-5": {
    "since": "2026-12-06T09:14:15Z",
    "until": "2026-12-09T09:34:14Z",
    "reason": "model_legacy",
    "status": 400,
    "message": "{\"message\":\"model: \\\"claude-opus-5-5\\\" is suspended for this organization until 2026-12-09T09:34:14Z. The suspension is temporary.\"}"
  }
}
```

- `since`、`until` 是 RFC 3339 时间。`reason`：`model_legacy`（上游说这个账号暂时用不了这个模型）或 `repeated_400`（同一模型连续 4xx 到阈值）。`status` 是上游 HTTP 状态码，`message` 同 `error_message`。
- `until` 是网关这一次停用的到期时间（`model_legacy` 1 小时、`repeated_400` 用 `reject_cooldown`），不是原文里上游给的时间；原文里的时间看 `message`。
- 这把 key 上这个模型成功一次，网关就删掉这一条；到期的条目网关不删。New API 只返回 `until` 晚于当前时间的条目，不做清理。

部署以 `newapi_app` 跑（`deploy/vendor-iso/sql/02e_upstream_error_detail.sql` 与下面一致）。网关账号是表级授权，新列自动可读写，03 不用重跑。PG 11 起加带常量默认值的列只改表元数据、不重写表，但加列要短暂拿排他锁，网关一直在写这两张表，所以先设 `lock_timeout`：等不到锁就报错退出，不会把网关的写入堵住；报错就重跑一遍。整段可以重复执行。不加索引：按 `kind`、`error_source` 筛选都会同时带 `supplier_id` / `channel_id` 和时间范围，走现有索引。

```sql
-- 02e：号池上游报错原文透传（2026-12-07）。可重复执行。
SET lock_timeout = '3s';

BEGIN;
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS kind                varchar(16)  NOT NULL DEFAULT 'request';
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS error_source        varchar(16)  NOT NULL DEFAULT '';
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS error_message       text         NOT NULL DEFAULT '';
ALTER TABLE pool_request_logs ADD COLUMN IF NOT EXISTS upstream_request_id varchar(128) NOT NULL DEFAULT '';
COMMIT;

BEGIN;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS state_detail          text         NOT NULL DEFAULT '';
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_at         timestamptz;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_source     varchar(16)  NOT NULL DEFAULT '';
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_status     integer      NOT NULL DEFAULT 0;
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_message    text         NOT NULL DEFAULT '';
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS last_error_request_id varchar(128) NOT NULL DEFAULT '';
ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS model_blocks          jsonb        NOT NULL DEFAULT '{}'::jsonb;
COMMIT;

RESET lock_timeout;
```

跑完 `sql/90_verify.sql` 的 `pool_request_logs 02e columns`、`key_stats 02e columns` 两项应一致。发布顺序：两边谁先上都安全（网关每次同步探测列在不在；New API 见第 7 节），建议跑 SQL → 发网关 → 发 New API。不回填历史数据。

## 6. 角色与授权

| 角色 | 用途 | 权限 |
| --- | --- | --- |
| `newapi_app` | New API 连接用，拥有全部表（含 `key_stats`、`pool_rev_seq`） | owner；不受行级策略影响 |
| `gateway_pool` | 网关连接用（12-01 前叫 `gateway_ro`） | 12-02 晚起：`public` 下全部表 `SELECT, INSERT, UPDATE, DELETE`、全部序列 `USAGE, SELECT, UPDATE`，以后 `newapi_app` 新建的表和序列自动带同样的授权（默认权限）；`channels` 保留行级策略，读、改、删、插都只限非候补的供应商渠道。不给 `TRUNCATE`、`REFERENCES`、`TRIGGER`、schema 的 `CREATE`、`BYPASSRLS`。网关按约定只读、只写哪些表见第 1 节，权限上不再拦。见下 |

```sql
-- 以 newapi_app（表 owner）执行；New API 启动迁移完成、key_stats 和 group_stats 建好之后
GRANT USAGE ON SCHEMA public TO gateway_pool;

-- 12-02 晚用户定：网关账号对库里全部表可读写，不再按表按列收紧；以后加表加列不用再补授权
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO gateway_pool;
GRANT USAGE, SELECT, UPDATE ON ALL SEQUENCES IN SCHEMA public TO gateway_pool;
-- 以后新建的表和序列自动带同样的授权（只对执行这两句的角色之后建的对象生效，所以必须以建表的 newapi_app 执行）
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO gateway_pool;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT, UPDATE ON SEQUENCES TO gateway_pool;

-- channels 的行过滤保留：这是数据约定，不是权限收紧。网关的全量读语句不带这个条件，靠它只看到非候补的供应商渠道
-- （owner newapi_app 不受影响）。FOR ALL：读、改、删都只作用于这批行，新插入的行也要满足这个条件
ALTER TABLE channels ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS gateway_supplier_rows ON channels;
CREATE POLICY gateway_supplier_rows ON channels FOR ALL TO gateway_pool USING (supplier_id > 0 AND pool_standby = false);
```

行级策略的前提是 New API 用表 owner（`newapi_app`）连接：owner 不受策略约束。如果 New API 改用非 owner 角色连接，开启 RLS 后它会读不到任何渠道，必须先给该角色补策略（或 `BYPASSRLS`）。策略只写了 `USING`，`FOR ALL` 时它同时当 `WITH CHECK` 用：网关 `INSERT` 或把一行 `UPDATE` 成平台渠道、候补渠道都会被拒。

表级授权覆盖表的全部列，New API 以后加列（GORM AutoMigrate）网关自动可读写；`newapi_app` 以后新建的表和序列靠默认权限自动可读写，都不用补授权。默认权限只认建对象的角色：如果改由别的角色建表，要以那个角色再执行一遍上面两句 `ALTER DEFAULT PRIVILEGES`。

## 7. New API 侧接口（号商与管理员）

号商：普通用户 + `vendor_channel:manage` 授权 + `users.supplier_id` 绑定到一家非内部（`is_internal = false`，12-03 起按这个标记判断，不再只看代号 `internal`）的供应商；令牌用原版访问令牌（带 `vendor_channel:manage` scope 或旧版令牌）。

| 接口 | 谁 | 说明 |
| --- | --- | --- |
| `GET /api/channel/`、`GET /api/channel/search`、`GET /api/channel/:id` | 号商 | 只看本家 key。每项带 `base_url`（12-03；只有 APIM 形态的 Azure key 非空，管理员 `GET /api/pool/keys` 同）。参数 `pool_status=pending\|active\|cooling\|dead\|removed\|standby`、`include_removed=false`（默认 `true`，已下线的照常列出）、`status`、`type`、`tag`。列表响应除 `type_counts` 外带 `pool_status_counts`（同一筛选条件下各 `pool_status` 的数量，六个键都有） |
| `POST /api/channel/`（`mode`=`single`/`batch`/`multi_to_single`） | 号商 | 上 key，见下面「上 key」；`models` 为空时取映射表里该云在任一区域有启用行的全部模型 |
| `PUT /api/channel/` | 号商 | 改 name/remark/models/tag/tpm_limit（或 declared_tpm）/tpm_start/rpm_limit/daily_usd_limit/settings/quota_group_id（12-02；`0` = 移出组，校验同上 key，用 `pool_region`、不解密；不符时整个请求拒绝，`message` 以 `quota_group_mismatch` 或 `quota_group_not_found` 开头；key 已在组里时改 `settings` 也要仍与组相符；GCP 改 `vertex_region` 同时改 `pool_region`）；已下线的 key 不能改。**不能改凭证**：带非空 `key`、`type` 与原值不同、`settings` 改了 `aws_key_type` / `vertex_key_type` / `azure_resource`、给没有 `base_url` 的 Azure key（资源名形态）带非空 `base_url`（12-03），整个请求拒绝，`message` 为 `credential_immutable: …（要换凭证请下线后重新上传）`。`key` 为空串视为没改（前端原样回存表单）。**Azure 的 `base_url`**（12-03，先去首尾空白和末尾一个 `/`）：不带、JSON `null` 或与库里相同 = 没改；有 `base_url` 的 key 带了另一个合法地址就改成它；不合格或为空（不允许清空、转回资源名形态）整个请求拒绝，`message` 以 `invalid_base_url` 开头；资源名形态的 key 带空串或 `null` 照常（带非空值不论合不合格都回 `credential_immutable`）、`base_url` 仍为空；非 Azure key 的 `base_url` 忽略。APIM 形态的 Azure key 改 `settings` 时不用带 `azure_resource`，带了也丢弃。`settings` 里 `aws_api_type`、`api_version`、`vertex_region` 可以改 |
| `DELETE /api/channel/:id`、`POST /api/channel/batch` | 号商 | 下 key（软删除） |
| `POST /api/channel/status/batch`、`POST /api/channel/tag/enabled\|disabled`、`PUT /api/channel/tag` | 号商 | 启停、按标签操作；已下线的 key 不会被重新启用 |
| `POST /api/channel/:id/status`（`{"status":1\|2}`） | 号商 | 单个 key 启停，与 `POST /api/channel/status/batch` 同语义：只认本家 key（别家、平台渠道、不存在的都回 `record not found`），已下线的 key 不会被重新启用；响应同原版管理员接口，`data` 为状态是否有变化（`true`/`false`） |
| `GET /api/supplier/summary` | 号商 | 本家汇总（需求 3.3） |
| `GET /api/supplier/models` | 号商 | 12-07。key 的 `models` 能填哪些名字：按云类型列出映射表里在任一区域有启用行的模型名，如 `{"aws":["claude-opus-5-5"],"azure":[…]}`；没有启用行的云类型不出现。只给名字，不给上游模型标识。页面上「添加 Key」「编辑 Key」的模型多选用它 |
| `POST /api/channel/`（管理员） | 管理员 | `channel.supplier_id` 不填 = `internal`；填供应商 id = 该家；显式 `0` = 原版平台渠道（New API 自己转发；不能用类型 `1001`）。12-07：任何供应商的 key 都可带 `channel.egress`（出口代理链接，选填），批量时同一个链接写到每一把上；格式不合格回 `invalid_egress`，整个请求拒绝。号商的 `POST` / `PUT` 同样可带，规则相同，另外主机必须是公网地址（否则也回 `invalid_egress`）；`PUT` 不带或 `null` = 不改，空串 = 清空 |
| `PUT /api/channel/`（管理员，供应商渠道） | 管理员 | 与号商同样的规则，同样不能改凭证；改 `settings`、把 APIM 形态 Azure key 的 `base_url` 实际改成另一个合法地址（12-03）、实际改变 `quota_group_id`（进组、换组、移出）、实际改变 key 的 `egress`（12-07 起任何供应商的 key；不带或 `null` = 不改，空串 = 清空，解密后与库里的比）还要渠道敏感写权限；会被拒的 `base_url`（不合格、清空、给资源名形态的 key 加）不看权限，与号商回同样的错误 |
| `GET/POST /api/pool/suppliers`、`PUT /api/pool/suppliers/:id` | 管理员 | 供应商列表、新建、改 name/target_tpm/status。12-03：列表每项带 `is_internal`；新建可带 `is_internal`，只有 root 能传 `true`；`PUT` 带与现值不同的 `is_internal` 被拒绝 |
| `POST /api/pool/supplier_users` | root | `{"user_id","supplier_id"}` 绑定号商账号（`0` 解绑；不能绑任何内部供应商） |
| `GET/POST /api/pool/model_map`、`PUT/DELETE /api/pool/model_map/:id` | 管理员 | 模型映射 CRUD。新建 `{"model","cloud_type","region","upstream_model","enabled","output_burndown"}`，`region` 不填或空 = `*`；`output_burndown` 不填 = 1，须在 0.01–100 之间且最多两位小数（numeric(6,2)，不四舍五入，不符就拒绝）；(`model`, `cloud_type`, `region`) 重复时拒绝。改只允许 `upstream_model`、`enabled`、`output_burndown`；要改 `model`、`cloud_type`、`region` 就删了重建 |
| `GET /api/supplier/quota_groups`、`GET /api/supplier/quota_groups/:id` | 号商 | 12-02。列本家的配额组（见下面「配额组」）。别家的组一律回 `quota_group_not_found` |
| `POST /api/supplier/quota_groups`、`PUT/DELETE /api/supplier/quota_groups/:id` | 号商 | 建组（`supplier_id` 取登录身份，请求体里的不读）、改组、删组 |
| `POST /api/supplier/quota_groups/:id/keys` | 号商 | `{"add":[key id…],"remove":[key id…]}` 关联 / 解除，全部通过才写 |
| `GET /api/pool/quota_groups?supplier_id=`、`GET/PUT/DELETE /api/pool/quota_groups/:id`、`POST /api/pool/quota_groups`、`POST /api/pool/quota_groups/:id/keys` | 管理员 | 同号商接口，可跨家看、改（读要渠道读权限，写要渠道敏感写权限）；`POST` 必须带 `supplier_id`（可以是 `internal`）；key 仍只能关联同一家的组 |
| `GET /api/pool/keys` | 管理员 | 12-03。只读，跨家看号商 key 的状态和消耗（渠道读权限），见下面「管理员看号商 key」 |
| `GET /api/supplier/logs`、`GET /api/supplier/logs/stat` | 号商 | 12-03。只读，本家 key 的号池请求日志和统计（自动按本家 `supplier_id` 过滤），见下面「号池请求日志」 |
| `GET /api/pool/logs`、`GET /api/pool/logs/stat` | 管理员 | 12-03。只读，跨家看号池请求日志和统计（渠道读权限，可选 `supplier_id`），见下面「号池请求日志」 |
| `GET /api/supplier/usage`、`GET /api/supplier/usage/export` | 号商 | 12-03。只读，本家 key 的消耗统计与 CSV 导出（自动按本家 `supplier_id` 过滤），见下面「号池消耗统计」 |
| `GET /api/pool/usage`、`GET /api/pool/usage/export` | 管理员 | 12-03。只读，跨家看消耗统计与导出（渠道读权限，可选 `supplier_id`），见下面「号池消耗统计」 |

**上 key**（`POST /api/channel/`）

- `single` 取一把；`batch` 和 `multi_to_single` 都拆成一把一条：GCP 服务账号按 JSON 数组拆（每个元素一把，元素可以是对象或 JSON 字符串），其余按换行拆；空行、空元素跳过。不会建原版的多 key 渠道。
- 一次最多 `VENDOR_MAX_KEYS_PER_REQUEST` 把（默认 500，按跳过空项后的数量算），超过时整个请求拒绝。
- 整个请求拒绝的情况：类型不在 `VENDOR_ALLOWED_CHANNEL_TYPES`（默认 `33,3,41,14`；报错里列出允许的类型。12-07：内部供应商的 key 另外允许 `20` OpenRouter，不看这个变量）、Azure 的 `base_url` 不合格（12-03，`message` 以 `invalid_base_url` 开头，见下）、settings 不合格（例如 `aws_api_type` 不是 `invoke_model` / `mantle`，报错以 `invalid_format:` 开头）、模型不在映射表、额度为负、GCP 批量不是 JSON 数组、加密或指纹密钥没配置、超过上限。
- 其余逐把处理：合格的建成，不合格的进 `rejected`。`reason` 只有四种：`invalid_format`（格式不对）、`unsupported_type`（凭证合法但不是我们收的种类：GCP 的 `type` 不是 `service_account`、Anthropic 管理 key）、`credential_unavailable`（第 4.1 节的重复）、`quota_group_mismatch`（12-02：这把 key 与请求指定的配额组不符，见下）。任何报错和原因里都不出现凭证的片段。
- 12-02：`channel.quota_group_id` 可选，`> 0` 时把建成的 key 放进这个组。组不是这家的（或不存在）时整个请求拒绝，`message` 以 `quota_group_not_found` 开头。每把 key 要与组相符，否则进 `rejected`（`quota_group_mismatch`）：云类型相同；AWS 的 `aws_api_type` 相同；组 `region = '*'`，或等于 key 的区域（AWS 明文末段、GCP `vertex_region`；Azure、Anthropic 没有区域，只能进 `*` 组）。建成的 key 同时写 `pool_region`。
- 12-05：`VENDOR_AZURE_APIM_ENABLED` 不为 `true` 时（默认），Azure 带合法 `base_url` 的请求整个拒绝，`message` 以 `azure_apim_disabled` 开头（变更记录第 16 条）；下一条说的是开关打开时的行为。
- 12-03：`channel.base_url` 可选，只对 Azure（`type` 3）生效，其余类型传了也忽略、存空串。Azure 先去首尾空白和末尾一个 `/`，为空 = 没填（普通形态，`settings.azure_resource` 必填）；非空时须匹配 `^https://[a-z0-9][a-z0-9-]{1,62}\.azure-api\.net/cloud/v1/messages$`（大小写敏感；不收 `http`、其它域名、端口、userinfo、query、其它路径、大写主机名），否则整个请求拒绝，`message` 为 `invalid_base_url: base_url must look like https://<name>.azure-api.net/cloud/v1/messages`；匹配时存进 `channels.base_url`，`settings.azure_resource` 不必填、带了也丢弃，`api_version` 照旧校验。一个请求里的多把 key 共用同一个 `base_url`。
- 额度字段 `tpm_limit`（或 `declared_tpm`）、`tpm_start`、`rpm_limit`、`daily_usd_limit` 可选，非负；`daily_usd_limit` 小于 `1e12`（numeric(18,6) 能存的范围；配额组同此规则）。分别存进 `declared_tpm`、`declared_tpm_start`、`declared_rpm`、`daily_usd_limit` 列。

```json
{"success": true, "message": "", "data": {
  "ids": [8812], "id": 8812,
  "results": [{"input_index": 0, "channel_id": 8812}],
  "rejected": [{"input_index": 1, "reason": "invalid_format"},
               {"input_index": 2, "reason": "credential_unavailable", "existing_channel_id": 8790, "existing_name": "aws-east-01"}]
}}
```

12-07：`credential_unavailable` 的项带 `existing_channel_id`、`existing_name`，指向本家已持有这把凭证的那条未下线 key（变更记录第 22 条）；其它原因没有这两个字段。

只建成一把时带 `id`（原版形状），多把时没有。一把都没建成时 `success` 为 `false`，`message` 为 `no key was added; see data.rejected`，`data` 照样带 `ids: []`、`results: []`、`rejected`。

号商列表每把 key 的字段（需求 3.2）与来源：

| 字段 | 来源 |
| --- | --- |
| `id`、`name`、`remark`、`type`、`status`、`models`、`tag`、`settings` | `channels` |
| `cloud_type` | `channels.type`：`33`→`aws`，`3`→`azure`，`41`→`gcp`，`14`→`anthropic`，`1001`→`vercel`，`20`→`openrouter` |
| `aws_api_type` | 仅 AWS：`settings.aws_api_type`，没有时为 `invoke_model`；其它类型不返回这个字段 |
| `pool_status` | `pool_removed_at > 0` → `removed`；否则 `pool_standby = true` → `standby`；否则 `key_stats.state`，无行或表外取值为 `pending` |
| `pool_reason` | `key_stats.state_reason`，原样透传；下线且网关尚未写 `removed` 时为 `removed` |
| `cooling_until` | `key_stats.cooldown_until`，仅 `cooling` 时返回 |
| `created_at` | `channels.created_time` |
| `activated_at`、`ended_at`、`last_used_at` | `key_stats.active_at`、`ended_at`（无则取 `pool_removed_at`）、`last_used_at` |
| `alive_seconds` | 从 `activated_at` 到 `ended_at` 或现在；未生效为 0 |
| `cooling_count`、`ramp_percent`、`tpm_used_last_minute` | `cooldown_count`、`ramp_pct`、`last_min_tokens` |
| `effective_tpm` | `key_stats.effective_tpm` |
| `rpm_used_last_minute` | `key_stats.last_min_requests` |
| `tpm_limit` | `channels.declared_tpm` |
| `tpm_start`、`rpm_limit`、`daily_usd_limit` | `channels.declared_tpm_start`、`declared_rpm`、`daily_usd_limit` |
| `requests_total`、`rate_limited_total`、`errors_total` | `requests`、`rate_limited`、`errors_total` |
| `input/output/cache_read/cache_write_tokens_total` | 四段 token 列 |
| `usd_total` | `list_cost_usd` |
| `quota_group_id`、`quota_group_name`、`pool_region` | 12-02：`channels.quota_group_id`（0 = 不在组）、组的 `name`（不在组为空）、`channels.pool_region` |
| `state_detail` | 12-07：`key_stats.state_detail`，只在 `pool_status` 等于 `key_stats.state` 时返回（New API 显示成下线、候补的 key 为空串） |
| `last_error_at`、`last_error_source`、`last_error_status`、`last_error_message`、`last_error_request_id` | 12-07：`key_stats` 同名列（最近一次出错，第 5.4 节） |
| `model_blocks` | 12-07：`key_stats.model_blocks` 里 `until` 晚于当前时间的条目，按模型名排序的数组 `[{"model","since","until","reason","status","message"}]`（时间为 unix 秒）；没有时为 `[]` |
| `has_egress`、`egress_host` | 12-07：这把 key 有没有自己的出口代理（`channels.pool_egress` 非空），以及它的 `协议://主机:端口`（不含账号口令；没填或解不开为 `''`）。链接本身任何接口都不返回 |

时间字段都是 unix 秒，未知为 `null`。任何响应都不含 `key`（明文或密文）。`key_stats` 是 12-01 之前建的、还没有 `effective_tpm`、`last_min_requests` 两列时，这两个字段为 0；还没跑 02e 时 12-07 的字段为空串、0、`null` 或 `[]`。

**配额组**（12-02，`/api/supplier/quota_groups`、`/api/pool/quota_groups`）

- 组的字段：`id`、`supplier_id`、`name`（必填，同一家内唯一，≤ 64 字节）、`cloud_type`（必填）、`region`（不填 = `*`）、`aws_api_type`（只有 aws 组有，不填 = `invoke_model`）、`account_label`、`declared_tpm`、`declared_tpm_start`、`declared_rpm`、`declared_tpd`、`daily_usd_limit`（均非负）、`status`（1 / 2，不填 = 1）、`limits`（`[{"model","declared_tpm","declared_rpm"}]`，`PUT` 带上就整体替换）。`account_fingerprint` 不出现在任何响应里。
- 响应里每个组另带：`key_count`（组内未下线的 key 数，候补也算）、`key_declared_tpm_sum`（这些 key 的 `tpm_limit` 之和）、`stats`（该组全部 `group_stats` 行，字段同第 5.1 节列名，时间为 unix 秒；表不存在时为 `[]`）、`usage`（组内全部 key、含已下线的 `key_stats` 累计值之和：`requests_total`、`rate_limited_total`、`errors_total`、四段 `*_tokens_total`、`usd_total`）。
- `PUT`：`cloud_type`、`region`、`aws_api_type` 只能在组内没有未下线 key 时改，否则 `quota_group_not_empty`；其余字段随时可改。
- `DELETE`：组内还有未下线 key 时拒绝，`message` 以 `quota_group_not_empty` 开头；否则删组、它的 `limits` 和 `group_stats` 行。已下线的 key 保留原 `quota_group_id`。
- 关联（`POST …/:id/keys`）：`add` 里每把要是组所属供应商的未下线 key（别家的、不存在的、已下线的回 `quota_group_mismatch: key <id> is not a listed key of the group's supplier`），且与组相符（同上 key 的规则，区域用 `pool_region`，不解密；`pool_region = ''` 的存量 key 只能进 `*` 组）；已在别的组的 key 移过来。`remove` 里每把要是这个组的未下线 key。任何一把不符整个请求不写。成功返回 `{"added": n, "removed": n}`（实际改了的行数）。
- 错误 `message` 前缀：`quota_group_not_found`（组不存在或不是这家的）、`quota_group_mismatch`（key 与组不符）、`quota_group_not_empty`（组里还有 key）。

汇总 `GET /api/supplier/summary` 的口径：

| 字段 | 口径 |
| --- | --- |
| `keys` | 本家全部 key 按 `pool_status` 计数；键为 `pending`、`active`、`cooling`、`dead`、`removed`、`standby` |
| `capacity_tpm_declared` | `pool_status = active` 且 `status = 1` 的 key（下称「计入的 key」）：不在组的逐把加 `tpm_limit`；同一个启用组的计入的 key 只算一次，加 `min(组 declared_tpm, Σ tpm_limit)`（组内 `tpm_limit = 0` 的 key 只受组限，视为无穷大；组 `declared_tpm = 0` 时加 Σ）；停用组的 key 不计入（12-02） |
| `keys_without_limit` | 计入的 key 里 `tpm_limit = 0` 的数量，但所在组有 `declared_tpm` 的不算。这些 key 按 0 计入声明容量，会让 `gap_tpm` 偏大 |
| `capacity_tpm_current` | 不在组的逐把加此刻容量：`effective_tpm > 0` 取 `effective_tpm`，否则取 `tpm_limit × ramp_percent / 100`（整数除）。每个启用组加一次：网关写了组的 `effective_tpm`（`group_stats` 中 `model = '*'`、本组端点那一行）时取 `min(组 effective_tpm, Σ 组内 key 此刻容量)`，否则取 `min(组 declared_tpm, Σ)`（组 `declared_tpm = 0` 时取 Σ） |
| `tpm_used_last_minute` | 本家全部 key 的 `tpm_used_last_minute` 之和 |
| `utilization` | `tpm_used_last_minute / capacity_tpm_current`；分母为 0 时为 0 |
| `target_tpm` | `suppliers.target_tpm` |
| `gap_tpm` | `max(0, target_tpm − capacity_tpm_declared)` |
| `need_more_keys` | `gap_tpm > 0` |
| `last_24h.added` | `created_at` 在近 24 小时内的 key 数（含已下线的） |
| `last_24h.died` / `avg_alive_seconds` | `pool_status = dead` 且 `ended_at` 在近 24 小时内的 key 数，及其 `alive_seconds` 的平均值 |

**管理员看号商 key**（12-03，`GET /api/pool/keys`）

- 只列供应商渠道（`supplier_id > 0`，含 `internal`），平台渠道（`supplier_id = 0`）任何参数下都不出现。权限：管理员 + 渠道读（`authz.ChannelRead`）；普通用户、号商回 403。
- 参数：`supplier_id`（不填 = 所有供应商；填了须是正整数，否则请求拒绝）、`p` / `page_size`（项目通用分页）、`status`（渠道状态，正整数按值精确匹配，如 `1` 启用、`2` 手动停用）、`pool_status`（`pending|active|cooling|dead|removed|standby`）、`include_removed`（默认 `false`，不列已下线的；`pool_status=removed` 时视为 `true`）、`keyword`（按 `name` 模糊匹配，或等于 `id`）。按 `id` 倒序。
- `items` 每条是号商列表的 key 字段（上表）再加 `supplier_id`、`supplier_code`、`supplier_name`、`supplier_is_internal`；不含 `key`（明文或密文），也不含出口代理链接本身。
- `summary` 覆盖同一筛选条件下的全部 key（不分页）：`keys_total`、`pool_status_counts`（六个键都有）、`usd_total`（`key_stats.list_cost_usd` 之和），以及 `suppliers`（按 `supplier_id` 升序，每家同样四项加 `supplier_id`、`supplier_code`、`supplier_name`；没有 key 的供应商不出现）。

```json
{"success": true, "message": "", "data": {
  "items": [{"id": 4, "name": "vendor", "pool_status": "active", "usd_total": 2, "supplier_id": 3, "supplier_code": "supplier-b", "supplier_name": "B", "...": "其余同号商列表"}],
  "total": 3, "page": 1, "page_size": 100,
  "summary": {
    "keys_total": 3, "usd_total": 3.75,
    "pool_status_counts": {"pending": 0, "active": 2, "cooling": 1, "dead": 0, "removed": 0, "standby": 0},
    "suppliers": [{"supplier_id": 2, "supplier_code": "supplier-a", "supplier_name": "A", "keys_total": 2, "usd_total": 1.75,
      "pool_status_counts": {"pending": 0, "active": 1, "cooling": 1, "dead": 0, "removed": 0, "standby": 0}},
      {"supplier_id": 3, "supplier_code": "supplier-b", "supplier_name": "B", "keys_total": 1, "usd_total": 2,
      "pool_status_counts": {"pending": 0, "active": 1, "cooling": 0, "dead": 0, "removed": 0, "standby": 0}}]
  }
}}
```

**号池请求日志**（12-03，`/api/supplier/logs[/stat]`、`/api/pool/logs[/stat]`，读第 5.2 节的 `pool_request_logs`）

- 权限：号商接口要 `vendor_channel:manage`（`authz.VendorChannelManage`）且账号绑定了非内部的供应商，自动按当前用户的 `supplier_id` 过滤，传了别家的 `channel_id` 只会查不到，`supplier_id` 参数忽略；管理员接口要渠道读（`authz.ChannelRead`，与 `GET /api/pool/keys` 一致）。未登录 401，没权限 403。
- 查询参数（四个接口相同）：

| 参数 | 含义 | 缺省与校验 |
| --- | --- | --- |
| `p` | 页码，从 1 起 | 1；小于 1 按 1 |
| `page_size` | 每页条数 | 20；最大 100，超过按 100；`0` 或负数按 20 |
| `start_timestamp`、`end_timestamp` | unix 秒，两端都含 | 都不填（或填 `0`）= 最近 24 小时；只填 `start` = 到现在；只填 `end` = `end` 前 24 小时。跨度最大 31 天，超过或 `start > end` 时请求拒绝，`message` 以 `invalid_time_range` 开头 |
| `channel_id` | 精确匹配 | 正整数 |
| `model_name` | 精确匹配 `model` 或 `upstream_model` | |
| `quota_group_id` | 精确匹配 | 非负整数；`0` 只查不在组的尝试 |
| `type` | `all` / `success`（`outcome = 'ok'`）/ `error`（其它 outcome） | `all` |
| `outcome` | 精确匹配 | |
| `request_id` | 精确匹配 | |
| `kind` | 12-07：`request`（真实流量）/ `admit`（准入测试） | 不填 = 全部；其它值请求拒绝（`invalid_parameter`）；表还没有 `kind` 列（02e 没跑）时忽略这个条件 |
| `supplier_id` | 只管理员 | 正整数 |

  数字参数格式不对时请求拒绝，`message` 以 `invalid_parameter` 开头。
- 列表返回按 `created_at DESC, id DESC`：

```json
{"success": true, "message": "", "data": {
  "items": [{"id": 101, "created_at": 1764720000, "request_id": "req-1", "attempt": 1,
    "channel_id": 8812, "channel_name": "corewise-1", "supplier_id": 3, "supplier_name": "Corewise",
    "quota_group_id": 7, "quota_group_name": "acct-east", "pool": "claude", "model": "claude-x",
    "upstream_model": "us.anthropic.claude-x", "stream": true, "outcome": "ok", "error_type": "",
    "upstream_status": 200, "latency_ms": 2300, "ttft_ms": 400, "input_tokens": 1200, "output_tokens": 300,
    "cache_read_tokens": 800, "cache_write_tokens": 0, "list_cost_usd": 0.0123, "finish_reason": "end_turn",
    "kind": "request", "error_source": "", "error_message": "", "upstream_request_id": ""}],
  "total": 1, "page": 1, "page_size": 20
}}
```

  `created_at` 是 unix 秒。`kind`、`error_source`、`error_message`、`upstream_request_id`（12-07）取第 5.4 节同名列；表还没有这几列时 `kind` 为 `request`、其余为空串。`channel_name`、`quota_group_name`、`supplier_name` 由 New API 关联 `channels`、`quota_groups`、`suppliers` 得到，查不到为空串；号商的关联只在本家的 key 和组里找。`supplier_name` 只有管理员接口返回，号商接口的项里没有这个字段。
- 统计返回 `{"success": true, "message": "", "data": {"list_cost_usd": x, "requests": n, "rpm": r, "tpm": t}}`：`list_cost_usd`（求和）、`requests`（行数）按同样的筛选条件（含时间范围）；`rpm`、`tpm` 是同样筛选条件、忽略时间范围下，`created_at` 在最近 60 秒内的行数和 token 数（`input_tokens + output_tokens + cache_read_tokens + cache_write_tokens`）。
- 表不存在（02c 还没跑）时：列表 `items` 为 `[]`、`total` 为 0，统计全 0，不报错。

**号池消耗统计**（12-03，`/api/supplier/usage[/export]`、`/api/pool/usage[/export]`，读第 5.3 节的 `pool_usage_hourly`）

- 权限同「号池请求日志」：号商要 `vendor_channel:manage` 且绑定了非内部的供应商，强制本家（按 `pool_usage_hourly.supplier_id` 过滤，别家的 `channel_id` 查不到，`supplier_id` 参数忽略，key 名、组名只在本家找）；管理员要渠道读（`authz.ChannelRead`）。未登录 401，没权限 403。
- 查询参数（四个接口相同，管理员多 `supplier_id`）：

| 参数 | 取值 | 缺省与校验 |
| --- | --- | --- |
| `start_timestamp`、`end_timestamp` | unix 秒，左闭右开 | 必填，必须整点；`granularity=day` 时还必须是北京时间 0 点。`end <= start` 时 `invalid_time_range` |
| `granularity` | `hour` / `day` | `day`。`hour` 最多 31 天，`day` 最多 366 天，超了 `invalid_time_range` |
| `tz` | `+08:00` | 只接受这个值（不填同它；没编码的 `+` 读成空格，也接受） |
| `channel_ids` | 逗号分隔的正整数 | 空 = 全部；最多 1000 个 |
| `dim` | `key` / `group` / `all` | `key` |
| `split_model` | `true` / `false` | `false` |
| `include_zero` | `true` / `false` | `false`；只对 `dim=key` 生效 |
| `quota_group_id` | 非负整数 | `0` 只查不在组的行 |
| `model`、`cloud_type`、`region` | 精确匹配 | |
| `p`、`page_size` | 页码、每页行数 | `1`、`50`；`page_size` 最大 200，`0` 或负数按 50；只影响列表，不影响导出 |
| `supplier_id` | 只管理员 | 正整数 |

  其它参数不合法时 `message` 以 `invalid_parameter` 开头。
- 时段：`hour` 为每个整点；`day` 为北京时间的自然日（PG：`date_trunc('day', hour_start AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'`；SQLite 用 +8 小时的固定偏移，两者一致：中国不用夏令时）。UTC 15:00–16:00 的数据归入北京时间次日。
- 每行是 (时段, `dim` 的主键[, 模型]) 的合计；同一 (整点, key, 模型) 的 `source = 0` 与 `source = 1` 行相加。`dim=key` 行的 `quota_group_id`、`cloud_type`、`region` 取该 key 在这个时段最后一个小时的值；`dim=group` 按 `pool_usage_hourly.quota_group_id`（汇总时的组）分组，`key_count` 是该组该时段有消耗的不同 key 数；`dim=all` 只按时段。
- 列表返回：

```json
{"success": true, "message": "", "data": {
  "items": [{"period_start": 1764604800, "period_end": 1764691200,
    "channel_id": 8812, "channel_name": "corewise-1", "quota_group_id": 7, "quota_group_name": "acct-east",
    "cloud_type": "aws", "region": "us-east-1",
    "requests": 120, "success": 110, "rate_limited": 6, "errors": 4,
    "input_tokens": 120000, "output_tokens": 30000, "cache_read_tokens": 80000, "cache_write_tokens": 0,
    "list_cost_usd": 1.2345, "source": "log", "in_progress": false}],
  "total": 1, "page": 1, "page_size": 50,
  "group_totals": [{"channel_id": 8812, "requests": 120, "success": 110, "rate_limited": 6, "errors": 4,
    "input_tokens": 120000, "output_tokens": 30000, "cache_read_tokens": 80000, "cache_write_tokens": 0, "list_cost_usd": 1.2345}],
  "totals": {"requests": 120, "success": 110, "rate_limited": 6, "errors": 4, "input_tokens": 120000, "output_tokens": 30000,
    "cache_read_tokens": 80000, "cache_write_tokens": 0, "list_cost_usd": 1.2345, "success_rate": 0.9166666666666666},
  "updated_at": 1764720300,
  "supplier_name": "Corewise",
  "health": {"lag_seconds": 120, "zero_cost_hours": 0}
}}
```

  - `items` 排序：`dim` 主键（`channel_id` / `quota_group_id`）↑、`period_start` ↑、`model` ↑。`channel_id`、`channel_name`、`quota_group_id`、`quota_group_name`、`cloud_type`、`region` 只在 `dim=key` 出现；`dim=group` 有 `quota_group_id`、`quota_group_name`、`key_count`；`model` 只在 `split_model=true` 时出现。名字查不到为空串。
  - `source`：`log`（只有 `source = 0`）、`backfill`（只有 `source = 1`）、`mixed`（两者都有）、`none`（`include_zero` 补的零行）。`in_progress` = `period_end` > 现在。
  - `include_zero=true`（仅 `dim=key`）：整段没有任何行的 key 各给一行全 0，`period_start`/`period_end` 是整段的起止，`source` 为 `none`，排在它的 `channel_id` 位置；哪些 key 按当前 `channels`：本家（管理员不填 `supplier_id` 时为全部供应商渠道 `supplier_id > 0`）、`channel_ids`、`quota_group_id`、`cloud_type`（换算成渠道类型）、`region`（`pool_region`）筛选，`model` 不参与；`split_model` 时零行的 `model` 为 `''`。零行计入 `total` 和 `group_totals`。
  - `total` 是整段的总行数（含零行）；`group_totals`：`dim=key` 每把 key 的整段小计（数值字段 + `channel_id`，按 `channel_id` ↑，含零行的 key），`dim=group` 每组的小计（数值字段 + `quota_group_id`），`dim=all` 为 `[]`；`totals` 整段合计，`success_rate` = `success / requests`（0–1），没有请求时为 `null`。
  - `updated_at` = `PoolUsageHourlyLastRunAt`（任务还没成功跑过时为 `null`）。
  - 只有管理员接口有 `supplier_name`（填了 `supplier_id` 时为该家名称，否则 `null`）与 `health`：`lag_seconds` = 现在 − `PoolUsageHourlyLastRunAt`（没有时 `null`），`zero_cost_hours` = 同一筛选下 token 之和 > 0 且 `list_cost_usd` 之和 = 0 的 (整点, key) 数（提示漏配价格）。
- 导出 `…/usage/export`：同参数（`p`、`page_size` 不起作用），整段全部行、不分页、不含小计与合计行，顺序与列表相同（Key ID ↑、时间 ↑）。`Content-Type: text/csv; charset=utf-8`，正文以 UTF-8 BOM 开头，CRLF 换行。`Content-Disposition: attachment; filename="<ASCII 名>"; filename*=UTF-8''<RFC 5987 编码>`，文件名 `<supplier_code>_<按天|按小时>_<时段>_UTC+8.csv`（ASCII 名把粒度写成 `day` / `hour`）：两端都是北京时间 0 点时 `<时段>` = `YYYYMMDD-YYYYMMDD`（结束日含当天），否则 `YYYYMMDDTHHMM-YYYYMMDDTHHMM`（结束在 0 点时写前一天的 `T2400`，与原型 v3 一致）；`supplier_code` 为号商本家或管理员 `supplier_id` 那家的 code，管理员不填为 `all`。列（`dim=key`）：时段开始(北京时间)、时段结束、Key ID、Key 名称、配额组、云类型、区域、[模型]、请求数、成功、限流、失败、输入token、输出token、缓存读token、缓存写token、金额USD(官方标价)、数据来源；`dim=group` 把 Key 那五列换成 配额组、Key 数，`dim=all` 没有这几列。时间写 `YYYY-MM-DD HH:MM`（北京时间），时段结束用次日 `00:00` 而不是 `24:00`；配额组写组名，不在组写 `无`，组名查不到写 `#<id>`；金额保留 6 位小数；数据来源 `实时` / `补录` / `实时+补录` / `无消耗`。Key 名称、配额组名、模型、区域以 `=`、`+`、`-`、`@`、制表符或回车开头时前面加一个 `'`，防止表格软件把号商起的名字当公式执行（列表接口里的名字不变）；ASCII 文件名里字母、数字和 `._+-` 以外的字符换成 `_`。
- 表不存在（02d 还没跑）时：列表 `items`、`group_totals` 为 `[]`，`total` 为 0，`totals` 全 0（`success_rate` 为 `null`）；导出只有表头。

## 8. 验证记录

- `router/vendor_channel_test.go` 的 `TestVendorChannelIsolation` 在 SQLite 和 PostgreSQL 16（一次性容器）上都通过；`key_stats` 用的是从本文第 5 节读出的 DDL 原文。
- `router/vendor_pool_dedupe_test.go`：第 4.1 节的规则在 SQLite 和 PG 16 上都通过；`TestVendorKeyConcurrentUploads` 在 PG 上让两家各 4 个请求同时上同一把，5 轮都只有一行持有。
- `router/vendor_pool_align_test.go`（12-01 夜，对齐网关）：改凭证被拒（号商和管理员；`key`、`type`、`aws_key_type`、`vertex_key_type`、`azure_resource`），改名称、备注、标签、额度、`aws_api_type` 照常；`removed` 命名；`effective_tpm`、`rpm_used_last_minute` 与 `capacity_tpm_current` 新算法；旧版 `key_stats`（没有新列）照常列出；`pool_model_map` 的 `region` 默认 `*`、三列唯一、号商校验跨区域；旧库升级（`rpm_limit`、`tpm_start` 改名，`region` 补列、旧唯一索引替换）重复启动幂等。PG 上 `TestGatewayPoolGrants` 从本文读出第 6 节的 GRANT 块原样执行，以 `gateway_pool` 身份：用第 3 节推荐的全量读读到持有行、读不到候补和平台渠道，读得到 `declared_rpm`、`declared_tpm_start`，读不到 `base_url`、`key_fingerprint`、`pool_standby`（在 `WHERE` 里引用也被拒），第 5 节三条写入语句原文（参数代入）执行后累计列按增量相加、此刻的值被覆盖，`DELETE key_stats` 被拒（列级与 `DELETE` 两项 12-02 晚起改了，见本节末条）。
- `deploy/vendor-iso/sql/01`–`03`、`90`、`91`、`92` 在 PG 16 一次性容器上从空库跑通（见该目录文件头与 PR 描述）。
- 12-02 配额组：`router/quota_group_test.go` 在 SQLite 和 PG 16 上都通过（号商只见本家组；关联校验云类型、`aws_api_type`、区域、别家 key、已下线 key 全拒且不部分写入；删非空组被拒；上 key `quota_group_mismatch`；`PUT` 改组与移出；`output_burndown` 校验；`group_stats` 不存在时组列表照常）。PG 上 `TestGatewayPoolQuotaGroupGrants` 以 `gateway_pool` 身份：读得到 `channels.quota_group_id`、`pool_region` 和 `quota_groups` 的 12 列（含 `account_fingerprint`）、`quota_group_limits`，读得到 `account_fingerprint`，读不到 `name`、`account_label`（`WHERE` 里引用也被拒），能写 `group_stats`、不能 `DELETE`（12-02 晚起改了，见本节末条）。`TestGatewayGrantsSQLMatchesContract` 保证 `sql/03`、`sql/02b` 与本文第 6、5.1 节逐条一致。`TestSupplierPoolUpgradeMigration` 从 main@0e3745625 的结构（无配额组）升级并重复启动，幂等。`sql/02`、`02b`、`03` 在 PG 16 上重复执行两遍无报错，`90` 的配额组各项一致。
- 12-02 晚放宽网关账号授权（变更记录第 11 条）：`go test ./router/ -run 'Vendor|Pool|Quota|Gateway'` 在 SQLite 和 PG 16 一次性容器上都通过。PG 上以 `gateway_pool` 身份：`TestGatewayPoolGrants` 读得到 `channels` 的 `base_url`、`key_fingerprint`、`pool_standby`（`WHERE` 里写 `pool_standby` 也照常，结果仍只有持有行），读得到 `users`；`DELETE key_stats` 成功；能 `UPDATE`、`DELETE` 可见的供应商渠道，对平台渠道和候补渠道 `UPDATE`、`DELETE` 影响 0 行，`INSERT` 平台渠道或候补渠道、把可见行改成平台渠道都被行级策略拒绝（这几条写在事务里，跑完回滚）；owner 之后新建的表（带 `BIGSERIAL`）不补授权就能增删改查；`TRUNCATE`、在 `public` 下 `CREATE TABLE` 仍被拒。`TestGatewayPoolQuotaGroupGrants` 读得到 `quota_groups` 全列，能改 `quota_groups`、删 `quota_group_limits`、`DELETE group_stats`。`TestGatewayRoleSeesNoStandbyKey` 读得到 `channels` 全列、仍看不到候补和平台渠道。负向对照：从第 6 节代码块和 `sql/03` 去掉 `GRANT ... ON ALL TABLES` 后上面三个测试变红，装回后恢复。旧库升级：同一容器建库 `newapi`（owner `newapi_app`）、New API 启动迁移后按 01、02、02b、旧版 03（ee8b35699）执行，新版 90 报 4 项不一致（缺表授权、缺序列授权、默认权限未设、策略仍是 `SELECT`）；再跑新版 03，新版 90 的 16 行全部一致，重跑 03 后仍一致；91、92 以 `gateway_pool` 跑通；按 RUNBOOK 的回滚语句收紧并重跑旧版 03，旧版 90 的 26 行全部一致。
- 12-03 号池请求日志（变更记录第 12 条）：`router/pool_request_logs_test.go` 在 SQLite 和 PG 16 一次性容器上都通过，表用的是从本文第 5.2 节读出的 DDL 原文（SQLite 上把 `bigserial PRIMARY KEY` 换成 `INTEGER PRIMARY KEY AUTOINCREMENT`、`timestamptz` 换成 `TIMESTAMP`）。覆盖：表不存在时列表空、统计全 0；号商只看到本家（别家的 `channel_id` 查不到，`supplier_id` 参数忽略，关联名字只在本家找）；管理员看全部、`supplier_id` 过滤、`supplier_name` 只在管理员接口出现；`channel_id`、`model_name`（`model` 或 `upstream_model`）、`quota_group_id`（含 `0`）、`type`、`outcome`、`request_id` 逐个与组合；时间范围默认 24 小时、两端都含、31 天上限；`created_at DESC, id DESC`；`page_size` 默认 20、上限 100；统计的求和、计数与最近 60 秒的 `rpm`、`tpm`（忽略时间范围、其它筛选照常）；未登录 401、没权限 403。`TestPoolRequestLogsSQLMatchesContract` 保证 `sql/02c` 与第 5.2 节逐条一致。同一容器另建库 `newapi`（owner `newapi_app`，只建最小的 `channels`、`suppliers`）：跑 03 后 90 的三项新核对为 `missing`；跑 02c（重复两遍，第二遍只有 already exists NOTICE）后三项一致，没有重跑 03；`SET ROLE gateway_pool` 后用 `INSERT ... SELECT FROM unnest(...)` 写两行、`SELECT`、按第 5.2 节的 `ctid IN (SELECT ... LIMIT 5000)` 删掉 30 天前的那行都成功。
- 12-03 号池消耗统计（变更记录第 14 条）：`router/pool_usage_hourly_test.go` 在 SQLite 和 PG 16 一次性容器上都通过（PG 上另以会话时区 `Asia/Kolkata`（+05:30）重跑一遍，结果相同），表用的是从本文第 5.3 节读出的 DDL 原文（SQLite 上把 `timestamptz` 换成 `TIMESTAMP`、`now()` 换成 `CURRENT_TIMESTAMP`）。汇总任务：两张表任一不存在时跳过、不写 `options`；首次从 now − 30 天（取整到整点）跑到当前小时 + 1，按天分批，汇总表逐行与 Go 里按同一规则算的期望值一致（`supplier_id`、`quota_group_id` 取最新一行，`cloud_type`、`region` 来自 `channels`，渠道不在了为空）；水位 = `to − 3h`、`LastRunAt` = 本轮时间；重跑结果不变；回看 3 小时内的晚到数据被收进、更早的不收，把水位拨回 10 小时（模拟停机）后收进；水位早于 30 天时从 30 天起；30 天前的明细永不进表；`source = 1` 的行不被覆盖；某批失败时整批回滚（删掉的行还在）、水位与 `LastRunAt` 不动，下一轮从同一水位补上；PG 上另一个连接持有 advisory 锁时本轮跳过、不写 `options`。接口：号商只见本家（别家的 `channel_ids` 查不到、`supplier_id` 参数忽略）；管理员看全部、`supplier_id` 过滤，`supplier_name`、`health`（`lag_seconds`、`zero_cost_hours`）只在管理员接口出现；`hour` / `day` 两种粒度、`dim=key|group|all`、`split_model` 的每一行与按汇总表算的期望值逐行一致，`totals` 与直接对 `pool_request_logs`（加 `source = 1` 的行）求和一致；UTC 15:30 归入北京时间前一天、UTC 16:30 归入当天；`group_totals`、`totals` 与行求和一致，`success_rate`；`source` 四种取值；`in_progress`；`include_zero` 的零行位置、计数与分页（`page_size` 取 1–4 逐页拼起来与一页全取相同），平台渠道不出现；`model`、`quota_group_id`（含 0）、`cloud_type`、`region`、`channel_ids` 筛选；`page_size` 默认 50、上限 200；整点、北京时间 0 点、31 / 366 天上限、`tz`、`dim`、布尔值、`channel_ids` 个数等校验；导出的表头（三种 `dim`、`split_model`）、BOM、行数、顺序、逐格内容、结束时间写次日 `00:00`、文件名（按天；按小时含 `T2400`；RFC 5987 编码；管理员不填 `supplier_id` 为 `all`）、公式前缀；未登录 401、没权限 403。`TestPoolUsageHourlySQLMatchesContract` 保证 `sql/02d` 与第 5.3 节逐条一致。同一容器另建库 `newapi`（owner `newapi_app`）：以 `newapi_app` 跑 02d 两遍（第二遍只有 already exists NOTICE），90 的新核对项 `pool_usage_hourly exists, owner` 为 `newapi_app`。
- 12-03 Azure APIM `base_url`（变更记录第 15 条）：`router/vendor_azure_base_url_test.go`、`controller/supplier_credential_test.go` 的 `TestSupplierBaseURL` 在 SQLite 上通过（本条未在 PG 上跑）。覆盖：Azure 带合法 `base_url` 不带 `azure_resource` 建成、带了 `azure_resource`（含不合格的）丢弃；首尾空白与末尾 `/` 规范化；`http`、其它域名、`.azure-api.net.evil.com`、其它路径、query、fragment、端口、userinfo、大写主机名、多级子域、单字符名整个请求拒绝（`invalid_base_url`，批量也一把不建）；Azure 不带 `base_url`（含空串、只有 `/`）仍要 `azure_resource`；AWS、Anthropic 带了也存空串（`PUT` 也不写）；`PUT` 不带 `base_url` 或带 `null` 保留、带相同值（含空白和末尾 `/`）通过、带另一个合法地址改成新值且 `pool_rev` 增加；带空串 / 只有 `/` / 不合格值回 `invalid_base_url`，给资源名形态的 Azure key 加回 `credential_immutable`，号商与管理员都一样，被拒时不写；`key`、`type`、`azure_resource` 仍不能改；管理员建 APIM key 与 `PUT`（没有渠道敏感写权限的管理员改成另一个合法地址被拒、原样回存与会被拒的值不看权限，root 改成功）；`PUT` 响应与之后的 `GET` 返回新地址；号商列表、详情、`PUT` 响应和管理员 `GET /api/pool/keys` 都带 `base_url`。
- 12-07 OpenRouter（变更记录第 21 条）：`router/pool_egress_vercel_test.go` 的 `TestOpenRouterSupplierKeys`、`controller/supplier_credential_test.go` 的 key 格式用例在 SQLite 上通过；没有在 PostgreSQL、MySQL 上跑，也没有用真实的 OpenRouter key 验证过。
- 12-07 上游报错原文（变更记录第 20 条）：`router/pool_request_logs_test.go` 的 `TestPoolUpstreamErrorDetail` 在 SQLite 和 PG 16 一次性容器上都通过，两张表用本文第 5、5.2 节的 DDL 原文建好后删掉 12-07 的列，模拟 02e 之前的库（SQLite 上去掉 `::jsonb`）。覆盖：`sql/02e` 与第 5.4 节逐条一致、`sql/90` 含两项新核对；没有新列时请求日志照常列出（`kind` 为 `request`、其余为空，`kind=admit` 条件忽略），`key_stats` 照常读；跑 02e（PG 上原样跑两遍，第二遍只有 already exists NOTICE；SQLite 上去掉 `IF NOT EXISTS`、`lock_timeout` 跑一遍）后日志返回 `kind`、`error_source`、`error_message`、`upstream_request_id`；`kind` 筛选号商只见本家（别家的 `channel_id`、`supplier_id` 参数都查不到别家的准入测试），管理员看全部、可加 `supplier_id`，非法 `kind` 回 `invalid_parameter`；号商列表和 `GET /api/pool/keys` 带 `state_detail`、`last_error_*`、`model_blocks`，到期的 `model_blocks` 条目不返回，号商看不到别家 key 的原文，下线后 `state_detail` 为空、`last_error_*` 保留。同一容器另建库：跑 02、02c 后删几列，再跑 02e 两遍，`sql/90` 的两项新核对一致。
- 12-03 内部供应商、Vercel，12-07 每把 key 的出口代理（变更记录第 17、18 条）：`router/pool_egress_vercel_test.go`、`controller/supplier_credential_test.go` 的 `TestSupplierEgress`、`TestSupplierEgressOfAVendorIsPublic` 在 SQLite 上通过；`router/` 的号池用例（`Vendor|Pool|Quota|Gateway|InternalSuppliers|SupplierKeyEgress|Vercel`）在 PG 16 一次性容器上通过。MySQL 未跑。覆盖：迁移给 `internal` 打标记且可重复执行；只有 root 能建内部供应商、`is_internal` 不能改、号商绑不上内部供应商；内部和外部供应商的 key 带链接建、批量、改、清空，多把 key 用同一个链接；号商给自己的 key 填、换、清空，填内网地址被拒；管理员没有敏感写权限改不了链接；任何响应都没有链接、口令和密文；Vercel 类型上 key、模型映射、配额组，平台渠道用 `1001` 被拒。

# 供应商号池：New API 与网关的 PG 契约

> 2026-12-01，随 PR #2（`feat/vendor-isolation`）落地。
> 本文是 New API（号池平台）和 tipsy-llm-gateway（网关）之间唯一的接口约定。两边**没有任何 HTTP 接口**，全部经同一个 PostgreSQL 库交换数据：
>
> - 网关只读 `channels`（列级授权 + 行级策略，只看得到供应商渠道的指定列）、`suppliers`、`pool_model_map`；
> - 网关只写 `key_stats`；
> - New API 读 `key_stats` 给号商看，从不写它。
>
> 平台部署在独立 VPC 的独立集群，PG 也在隔离区。本文所有 DDL、GRANT 和 upsert 语句都在 PostgreSQL 16 一次性容器里实跑过（见第 8 节）。

## 1. 表的归属

| 表 | 谁建 | 谁写 | 网关权限 |
| --- | --- | --- | --- |
| `channels` | New API 启动迁移（GORM AutoMigrate） | New API | 列级 `SELECT`，行级只看 `supplier_id > 0` |
| `suppliers` | New API 启动迁移 | New API（管理员接口） | `SELECT` |
| `pool_model_map` | New API 启动迁移 | New API（管理员接口） | `SELECT` |
| `pool_rev_seq`（序列）、`channels_pool_rev`（触发器） | New API 启动迁移 | 数据库自己 | 无需权限 |
| `key_stats` | 部署时由 `newapi_app` 执行第 5 节 DDL（New API 代码不建、不迁移） | 网关 | `SELECT, INSERT, UPDATE` |

New API 读 `key_stats` 前先判断表是否存在；表不存在或某把 key 没有行时，号商看到的状态是 `pending`、数值是 0、时间是 `null`，渠道照常列出。

## 2. `channels`：网关可读的列

只有 `supplier_id > 0` 的行是号池的 key（下称「供应商渠道」）。New API 自己从不转发、测试、查询这些渠道：它们没有 abilities，不进渠道缓存的分组，`group` 固定为 `vendor-isolated`。

| 列 | 类型 | 含义 |
| --- | --- | --- |
| `id` | bigint | key 的编号，等于 `key_stats.channel_id` |
| `supplier_id` | bigint | 所属供应商，`suppliers.id`；`> 0` |
| `type` | bigint | New API 渠道类型。`33` = AWS（`cloud_type=aws`），`3` = Azure（`cloud_type=azure`） |
| `key` | text | **密文**，格式见第 4 节。明文格式沿用 New API：AWS 为 `apikey\|region` 或 `ak\|sk\|region`；Azure 为 API key |
| `status` | bigint | `1` 启用；`2` 禁用（号商或管理员手动停用，或已下线）；供应商渠道不会出现 `3` |
| `models` | text | 逗号分隔的我们的模型名；号商上的 key 每个名字都在 `pool_model_map` 里且 `cloud_type` 匹配 |
| `settings` | text | JSON，只可能有这三个键：`aws_key_type`（`ak_sk` / `api_key`，可空）、`azure_resource`（Azure 必填，`^[a-z0-9][a-z0-9-]{1,62}$`）、`api_version`（Azure 可空，`^\d{4}-\d{2}-\d{2}(-preview)?$`）。不存地址：Azure 完整地址由网关用 `azure_resource` 拼（域名后缀由网关决定，例如 `https://<azure_resource>.openai.azure.com`，待网关确认） |
| `declared_tpm` | bigint | 声明的每分钟 token 上限（号商看到的 `tpm_limit`） |
| `pool_rev` | bigint | 增量游标，见第 3 节 |
| `pool_removed_at` | bigint | 下线时间（unix 秒）；`0` 表示未下线 |
| `created_time` | bigint | 上 key 的时间（unix 秒） |

网关读不到 `base_url`、`setting`（代理）、`header_override`、`param_override`、`model_mapping` 等列；供应商渠道这些列本来也恒为空（New API 每次写入都清空）。

**判定规则**

| 条件 | 网关应视为 |
| --- | --- |
| `pool_removed_at > 0` | `retired`：永久下线，不再使用；`status` 一定是 `2`（触发器保证）。行保留，不物理删除 |
| `pool_removed_at = 0` 且 `status = 2` | 暂停：不分配流量，但不是 retired；号商可以重新启用 |
| `pool_removed_at = 0` 且 `status = 1` | 可用候选（是否 `active` 由网关自己的准入决定） |
| 所属 `suppliers.status = 2` | 建议整家暂停（New API 不改这家 key 的 `status`） |

## 3. 增量游标 `pool_rev`

- 启动迁移在 PG 上创建序列 `pool_rev_seq` 和 `BEFORE INSERT OR UPDATE` 行级触发器 `channels_pool_rev`：对 `supplier_id > 0` 的行，**任何**插入和更新（号商或管理员的增、改、启停、下线，以及任何其他代码路径）都把 `pool_rev` 设为 `nextval('pool_rev_seq')`；同一触发器保证 `pool_removed_at > 0` 的行 `status` 恒为 `2`。多副本并发写时值仍全局单调。
- 平台渠道（`supplier_id = 0`）的 `pool_rev` 恒为 `0`。索引 `idx_channels_pool_rev`。
- `key_stats` 的写入不会改 `pool_rev`（不同的表）。
- SQLite 用 `MAX(pool_rev)+1` 的 AFTER 触发器退化实现（仅测试用）；MySQL 不支持供应商渠道，创建时直接报错。

**网关拉取建议**

```sql
-- 增量：cursor 为上次读到的最大 pool_rev
SELECT id, supplier_id, type, key, status, models, settings, declared_tpm,
       pool_rev, pool_removed_at, created_time
FROM channels
WHERE pool_rev > $1
ORDER BY pool_rev
LIMIT 500;
```

注意：序列值在语句执行时分配、事务提交时才可见，一个先拿到较小值的事务可能比后拿到较大值的事务晚提交。New API 的写事务都很短，但网关仍应：每次增量从 `cursor - 回看量`（例如 1000）或「上次游标 - 若干秒内的值」重读并按 `id` 去重覆盖；并定期（例如每 10 分钟）做一次全量对账。

## 4. 凭证加密

| 项 | 约定 |
| --- | --- |
| 算法 | AES-256-GCM，12 字节随机 nonce，16 字节 tag，无附加认证数据（AAD 为空） |
| 存储格式 | `enc:v1:` + 标准 base64（带 `=` 填充）编码的 `nonce(12) ‖ ciphertext ‖ tag(16)` |
| 密钥 | 环境变量 `POOL_KEY_ENCRYPTION_KEY`：标准 base64 编码的 32 字节。New API 和网关配置同一把（同一个 k8s Secret，各自挂载） |
| 未配置 | New API 拒绝创建或改写供应商 key，返回 `POOL_KEY_ENCRYPTION_KEY is not set: supplier keys cannot be stored`，不回退明文 |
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

## 5. `suppliers`、`pool_model_map`、`key_stats`

`suppliers` 和 `pool_model_map` 由 New API 启动迁移建（下列 DDL 是 PG 上的实际结构，供网关对照，不需要手工执行）：

```sql
CREATE TABLE suppliers (
    id          BIGSERIAL PRIMARY KEY,
    code        VARCHAR(64)  NOT NULL UNIQUE,    -- 内置供应商 code = 'internal'，启动时保证存在
    name        VARCHAR(128) NOT NULL DEFAULT '',
    target_tpm  BIGINT       NOT NULL DEFAULT 0, -- 我们希望这一家提供的容量，运营设置
    status      BIGINT       NOT NULL DEFAULT 1, -- 1 启用，2 停用
    created_at  BIGINT,                          -- unix 秒
    updated_at  BIGINT                           -- unix 秒
);

CREATE TABLE pool_model_map (
    id             BIGSERIAL PRIMARY KEY,
    model          VARCHAR(255) NOT NULL,        -- 我们的模型名（channels.models 里的名字）
    cloud_type     VARCHAR(16)  NOT NULL,        -- aws / azure
    upstream_model VARCHAR(255) NOT NULL,        -- 该云上的模型或部署名
    enabled        BOOLEAN      NOT NULL DEFAULT true,
    UNIQUE (model, cloud_type)
);
```

`key_stats` 由部署以 `newapi_app` 身份执行（以网关 `internal/pool/key_stats.sql` 为基础，加了 `errors_total`、`last_used_at`、`at_ms`）：

```sql
CREATE TABLE IF NOT EXISTS key_stats (
    channel_id         BIGINT PRIMARY KEY,                       -- = channels.id
    state              VARCHAR(16)  NOT NULL DEFAULT 'pending',  -- pending/active/cooling/dead/retired
    state_reason       VARCHAR(64)  NOT NULL DEFAULT '',         -- 只放分类（rate_limited/auth_failed/billing/unsupported_type…），不放上游原文
    state_since        TIMESTAMPTZ  NOT NULL DEFAULT now(),
    active_at          TIMESTAMPTZ,                              -- 第一次进 active
    ended_at           TIMESTAMPTZ,                              -- 进 dead 或 retired
    cooldown_until     TIMESTAMPTZ,
    cooldown_count     BIGINT       NOT NULL DEFAULT 0,
    ramp_pct           INT          NOT NULL DEFAULT 0,          -- 当前台阶比例 0–100
    last_min_tokens    BIGINT       NOT NULL DEFAULT 0,          -- 上一分钟 token
    requests           BIGINT       NOT NULL DEFAULT 0,
    rate_limited       BIGINT       NOT NULL DEFAULT 0,
    errors_total       BIGINT       NOT NULL DEFAULT 0,          -- 除限流外的其它错误次数
    input_tokens       BIGINT       NOT NULL DEFAULT 0,
    output_tokens      BIGINT       NOT NULL DEFAULT 0,
    cache_read_tokens  BIGINT       NOT NULL DEFAULT 0,
    cache_write_tokens BIGINT       NOT NULL DEFAULT 0,
    list_cost_usd      NUMERIC(18,6) NOT NULL DEFAULT 0,         -- 官方标价，不含折扣
    last_used_at       TIMESTAMPTZ,                              -- 最近一次被使用
    at_ms              BIGINT       NOT NULL DEFAULT 0,          -- 累计值快照时间（毫秒）；旧快照不覆盖新的
    updated_at         TIMESTAMPTZ  NOT NULL DEFAULT now()
);
```

**状态取值**：`pending`（待验证）、`active`（生效）、`cooling`（冷却，到 `cooldown_until` 自动恢复）、`dead`（已死亡，`state_reason` 写原因）、`retired`（已下线）。New API 对 `pool_removed_at > 0` 的 key 一律显示 `retired`，不管 `key_stats.state`；其它未知取值显示 `pending`。

**写入语义**

| 写什么 | 何时 | 怎么写 |
| --- | --- | --- |
| 状态列：`state`、`state_reason`、`state_since`、`active_at`（首次）、`ended_at`、`cooldown_until` | 状态变化时即时写，任一副本 | 按 `channel_id` upsert，只更新状态列 |
| 累计列：`cooldown_count`、`ramp_pct`、`last_min_tokens`、`requests`、`rate_limited`、`errors_total`、四段 token、`list_cost_usd`、`last_used_at`、`at_ms` | 每 30 秒，单副本（抢 Redis 锁）从 Redis 汇总后写；只写这段时间有变化的 key | 写**绝对值**，带 `at_ms`；`WHERE key_stats.at_ms <= EXCLUDED.at_ms`，旧快照不覆盖新快照 |

累计值在 key 死亡或下线后保留，不清零。网关看到 `pool_removed_at > 0` 后把 `state` 写成 `retired`、`ended_at` 写成下线时间（New API 在网关写入前用 `pool_removed_at` 兜底显示 `ended_at`）。

```sql
-- 状态即时写
INSERT INTO key_stats (channel_id, state, state_reason, state_since, active_at, ended_at, cooldown_until, updated_at)
VALUES ($1, $2, $3, now(), $4, $5, $6, now())
ON CONFLICT (channel_id) DO UPDATE SET
    state = EXCLUDED.state, state_reason = EXCLUDED.state_reason, state_since = EXCLUDED.state_since,
    active_at = COALESCE(key_stats.active_at, EXCLUDED.active_at),
    ended_at = EXCLUDED.ended_at, cooldown_until = EXCLUDED.cooldown_until, updated_at = now();

-- 累计值每 30 秒写绝对值
INSERT INTO key_stats (channel_id, cooldown_count, ramp_pct, last_min_tokens, requests, rate_limited, errors_total,
    input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, list_cost_usd, last_used_at, at_ms, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, now())
ON CONFLICT (channel_id) DO UPDATE SET
    cooldown_count = EXCLUDED.cooldown_count, ramp_pct = EXCLUDED.ramp_pct, last_min_tokens = EXCLUDED.last_min_tokens,
    requests = EXCLUDED.requests, rate_limited = EXCLUDED.rate_limited, errors_total = EXCLUDED.errors_total,
    input_tokens = EXCLUDED.input_tokens, output_tokens = EXCLUDED.output_tokens,
    cache_read_tokens = EXCLUDED.cache_read_tokens, cache_write_tokens = EXCLUDED.cache_write_tokens,
    list_cost_usd = EXCLUDED.list_cost_usd, last_used_at = EXCLUDED.last_used_at,
    at_ms = EXCLUDED.at_ms, updated_at = now()
WHERE key_stats.at_ms <= EXCLUDED.at_ms;
```

`key_stats` 里不放凭证、业务模型编号、场景、用户、上游错误原文。

## 6. 角色与授权

| 角色 | 用途 | 权限 |
| --- | --- | --- |
| `newapi_app` | New API 连接用，拥有全部表（含 `key_stats`、`pool_rev_seq`） | owner；不受行级策略影响 |
| `gateway_ro` | 网关连接用 | 见下 |

```sql
-- 以 newapi_app（表 owner）执行；New API 首次启动迁移完成、key_stats 建好之后
GRANT USAGE ON SCHEMA public TO gateway_ro;

-- channels：只给列，不给 base_url / setting / header_override 等
GRANT SELECT (id, supplier_id, type, key, status, models, settings, declared_tpm,
              pool_rev, pool_removed_at, created_time) ON channels TO gateway_ro;
-- 行级：网关只看得到供应商渠道（owner newapi_app 不受影响）
ALTER TABLE channels ENABLE ROW LEVEL SECURITY;
CREATE POLICY gateway_supplier_rows ON channels FOR SELECT TO gateway_ro USING (supplier_id > 0);

GRANT SELECT ON suppliers, pool_model_map TO gateway_ro;
GRANT SELECT, INSERT, UPDATE ON key_stats TO gateway_ro;
```

行级策略的前提是 New API 用表 owner（`newapi_app`）连接：owner 不受策略约束。如果 New API 改用非 owner 角色连接，开启 RLS 后它会读不到任何渠道，必须先给该角色补策略（或 `BYPASSRLS`）。

New API 以后加列（GORM AutoMigrate）不会自动授权给 `gateway_ro`，网关要读新列时需要补一条列级 GRANT。

## 7. New API 侧接口（号商与管理员）

号商：普通用户 + `vendor_channel:manage` 授权 + `users.supplier_id` 绑定到一家非 `internal` 的供应商；令牌用原版访问令牌（带 `vendor_channel:manage` scope 或旧版令牌）。

| 接口 | 谁 | 说明 |
| --- | --- | --- |
| `GET /api/channel/`、`GET /api/channel/search`、`GET /api/channel/:id` | 号商 | 只看本家 key。参数 `pool_status=pending\|active\|cooling\|dead\|retired`、`include_removed=false`（默认 `true`，已下线的照常列出）、`status`、`type`、`tag` |
| `POST /api/channel/`（`mode`=`single`/`batch`） | 号商 | 上 key；`models` 为空时取映射表里该云的全部启用模型 |
| `PUT /api/channel/` | 号商 | 改 name/remark/key/models/tag/tpm_limit（或 declared_tpm）/settings/type；已下线的 key 不能改 |
| `DELETE /api/channel/:id`、`POST /api/channel/batch` | 号商 | 下 key（软删除） |
| `POST /api/channel/status/batch`、`POST /api/channel/tag/enabled\|disabled`、`PUT /api/channel/tag` | 号商 | 启停、按标签操作；已下线的 key 不会被重新启用 |
| `GET /api/supplier/summary` | 号商 | 本家汇总（需求 3.3） |
| `POST /api/channel/`（管理员） | 管理员 | `channel.supplier_id` 不填 = `internal`；填供应商 id = 该家；显式 `0` = 原版平台渠道（New API 自己转发） |
| `GET/POST /api/pool/suppliers`、`PUT /api/pool/suppliers/:id` | 管理员 | 供应商列表、新建、改 name/target_tpm/status |
| `POST /api/pool/supplier_users` | root | `{"user_id","supplier_id"}` 绑定号商账号（`0` 解绑；不能绑 `internal`） |
| `GET/POST /api/pool/model_map`、`PUT/DELETE /api/pool/model_map/:id` | 管理员 | 模型映射 CRUD（改只允许 `upstream_model`、`enabled`） |

号商列表每把 key 的字段（需求 3.2）与来源：

| 字段 | 来源 |
| --- | --- |
| `id`、`name`、`remark`、`type`、`status`、`models`、`tag`、`settings` | `channels` |
| `cloud_type` | `channels.type`：`33`→`aws`，`3`→`azure` |
| `pool_status` | `pool_removed_at > 0` → `retired`；否则 `key_stats.state`，无行为 `pending` |
| `pool_reason` | `key_stats.state_reason`；下线且网关尚未写 `retired` 时为 `removed` |
| `cooling_until` | `key_stats.cooldown_until`，仅 `cooling` 时返回 |
| `created_at` | `channels.created_time` |
| `activated_at`、`ended_at`、`last_used_at` | `key_stats.active_at`、`ended_at`（无则取 `pool_removed_at`）、`last_used_at` |
| `alive_seconds` | 从 `activated_at` 到 `ended_at` 或现在；未生效为 0 |
| `cooling_count`、`ramp_percent`、`tpm_used_last_minute` | `cooldown_count`、`ramp_pct`、`last_min_tokens` |
| `tpm_limit` | `channels.declared_tpm` |
| `requests_total`、`rate_limited_total`、`errors_total` | `requests`、`rate_limited`、`errors_total` |
| `input/output/cache_read/cache_write_tokens_total` | 四段 token 列 |
| `usd_total` | `list_cost_usd` |

时间字段都是 unix 秒，未知为 `null`。任何响应都不含 `key`（明文或密文）。

汇总 `GET /api/supplier/summary` 的口径：

| 字段 | 口径 |
| --- | --- |
| `keys` | 本家全部 key 按 `pool_status` 计数，`retired` 记在 `removed` |
| `capacity_tpm_declared` | `pool_status = active` 且 `status = 1` 的 key 的 `tpm_limit` 之和 |
| `capacity_tpm_current` | 同一批 key 的 `tpm_limit × ramp_percent / 100`（整数除）之和 |
| `tpm_used_last_minute` | 本家全部 key 的 `tpm_used_last_minute` 之和 |
| `utilization` | `tpm_used_last_minute / capacity_tpm_current`；分母为 0 时为 0 |
| `target_tpm` | `suppliers.target_tpm` |
| `gap_tpm` | `max(0, target_tpm − capacity_tpm_declared)` |
| `need_more_keys` | `gap_tpm > 0` |
| `last_24h.added` | `created_at` 在近 24 小时内的 key 数（含已下线的） |
| `last_24h.died` / `avg_alive_seconds` | `pool_status = dead` 且 `ended_at` 在近 24 小时内的 key 数，及其 `alive_seconds` 的平均值 |

## 8. 验证记录

- `router/vendor_channel_test.go` 的 `TestVendorChannelIsolation` 在 SQLite 和 PostgreSQL 16（一次性容器）上都通过；PG 那一轮执行的是本文第 5 节的 `key_stats` DDL 原文。
- 第 5 节的两条 upsert 以 `gateway_ro` 身份实跑：状态写入保留首次 `active_at`；`at_ms` 更小的累计快照不覆盖已有值。
- 第 6 节的 GRANT 与行级策略在同一 PG 16 容器上实跑：`gateway_ro` 只看得到 `supplier_id > 0` 的行；`SELECT base_url` 报 `permission denied for table channels`；读 `users` 被拒；`UPDATE channels` 被拒。

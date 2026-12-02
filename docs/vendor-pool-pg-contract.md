# 供应商号池：New API 与网关的 PG 契约

> 2026-12-01，随 PR #2（`feat/vendor-isolation`）落地；同日晚加入重复凭证的先到先得与候补（第 4.1 节）、GCP 与 Anthropic 两种云、三个额度字段；**同日夜按网关侧对齐文档（谷佳骏，12-01 晚）统一成网关的方案**，见下面「变更记录」。
> 本文是 New API（号池平台）和 tipsy-llm-gateway（网关）之间唯一的接口约定。两边**没有任何 HTTP 接口**，全部经同一个 PostgreSQL 库交换数据：
>
> - 网关只读 `channels`（列级授权 + 行级策略，只看得到非候补的供应商渠道的指定列）、`suppliers`、`pool_model_map`；
> - 网关只写 `key_stats`；
> - New API 读 `key_stats` 给号商看，从不写它。
>
> 平台部署在独立 VPC 的独立集群，PG 也在隔离区。本文所有 DDL、GRANT 和写入语句都在 PostgreSQL 16 一次性容器里实跑过（见第 8 节）。

## 变更记录（12-01 晚，对齐网关）

依据：网关侧对齐文档《对齐：网关侧用到的 PG 表，和与明星方案的差异》（下称「对齐文档」）。用户 12-01 晚定：统一成网关的方案，以对齐文档为准。

| # | 对齐文档出处 | 改了什么 | 本文位置 |
| --- | --- | --- | --- |
| 1 | 第二部分 1；第三部分 1 | `channels` 的两列声明额度改成网关的列名：`rpm_limit` → `declared_rpm`，`tpm_start` → `declared_tpm_start`（bigint，默认 0）。不是新增一套：旧列改名，不并存。`declared_tpm`、`daily_usd_limit` 不变。号商接口的 JSON 字段名不变（仍是 `tpm_limit`、`tpm_start`、`rpm_limit`、`daily_usd_limit`），只有库里的列名变 | 第 2 节 |
| 2 | 第二部分 4；第三部分 2 | `key_stats` 加四列 `last_min_requests`、`last_min_rate_limited`、`last_min_errors`、`effective_tpm`（bigint，默认 0）。号商列表多出 `rpm_used_last_minute`（= `last_min_requests`）和 `effective_tpm`；汇总的 `capacity_tpm_current` 改为生效 key 的 `effective_tpm` 之和（某把 key 的 `effective_tpm` 为 0 时按 `tpm_limit × ramp_pct / 100` 算） | 第 5、7 节 |
| 3 | 第二部分 3；第三部分 3 | `pool_model_map` 加 `region`（varchar(64)，默认 `*` = 兜底），唯一约束改为 (`model`, `cloud_type`, `region`)。网关按 key 的区域查，查不到用 `*`。号商上 key 时的模型校验：该模型在该云类型下**任一区域**有启用行即通过 | 第 5、7 节 |
| 4 | 第二部分 1「号商在同一个编号上改凭证」；第三部分 5 | **禁止改凭证**。号商和管理员对供应商渠道 `PUT` 时，带非空 `key`、换 `type`、改 `aws_key_type` / `vertex_key_type` / `azure_resource` 一律拒绝，`message` 以 `credential_immutable` 开头，提示「要换凭证请下线后重新上传」。改名称、备注、标签、模型、额度、其余设置照常。网关可以认定：同一个 `channels.id` 的凭证永远不变 | 第 2、4.1、7 节 |
| 5 | 第二部分 4「状态原因的取值」 | 已下线的状态名统一为 `removed`（原 `retired`）。号商列表、筛选参数、计数、汇总、`key_stats.state` 的取值都用 `removed`。状态原因的取值表列在第 5 节；New API 对表外的原因照原样透传给号商 | 第 2、5、7 节 |
| 6 | 第二部分 4「写法上的分歧」；第三部分 8 | `key_stats` 写法改为网关的：累计列各副本按增量累加（`SET x = key_stats.x + EXCLUDED.x`），「此刻的值」（`ramp_pct`、`effective_tpm`、`last_min_*`、`cooldown_until`）由单副本覆盖写；`at_ms` 改为「最后一次写入时间」，不再用来挡旧快照。New API 只读这张表，不受影响 | 第 5 节 |
| 7 | 第二部分 5 | 网关账号 `gateway_ro` 改名 `gateway_pool`（它对 `key_stats` 有写权限，`ro` 会误导）。授权内容不变，只多了新列 | 第 6 节 |
| 8 | 第一部分 1；第三部分 7 | 拉取方式改为推荐「每 5–10 秒全量读未下线的行」，读到 0 行当异常、保留上一份。`pool_rev` 保留，作为以后规模大了再用的备选 | 第 3 节 |
| 补 | 用户 12-01 夜评论「aws mantle 支持」 | AWS（`type` 33）的 `settings` 多收一个 `aws_api_type`：`invoke_model`（默认，空也按它）或 `mantle`，其它值拒绝。网关按它选 Bedrock InvokeModel 或 Bedrock Mantle 端点。它不是凭证的一部分：指纹不受它影响，号商可以改 | 第 2 节 |
| — | 第三部分 4「多把 key 塞一条记录」 | 无改动：PR #2 合入时已经是拆成一把一条（第 7 节「上 key」），不会建原版的多 key 渠道 | 第 7 节 |
| — | 第三部分 6「新列的授权」 | 并入第 7 条：第 6 节的 GRANT 块已含全部新列 | 第 6 节 |

**已部署库的迁移**（New API 新版本启动时自动做的，加上部署时要手工跑的）：

| 对象 | 谁做 | 怎么做 | 幂等 |
| --- | --- | --- | --- |
| `channels.rpm_limit`、`tpm_start` | New API 启动迁移，在 AutoMigrate **之前** | 旧列在、新列不在：`ALTER TABLE channels RENAME COLUMN rpm_limit TO declared_rpm`（`tpm_start` 同理），值和列级授权跟着列走。新旧都在（中间跑过不带这一步的版本）：把旧列非 0 的值补进仍为 0 的新列，旧列留着并打日志 | 是：旧列不在就什么都不做 |
| `pool_model_map.region` | New API 启动迁移（AutoMigrate） | 加列 `region varchar(64) NOT NULL DEFAULT '*'`，已有行都成为 `*` 兜底行；建唯一索引 `idx_pool_model_map_model_cloud_region` (`model`, `cloud_type`, `region`)；再删旧唯一索引 `idx_pool_model_map_model_cloud` | 是：索引按名字判断存在与否 |
| `key_stats` 四列 | 部署，以 `newapi_app` 跑 `deploy/vendor-iso/sql/02_key_stats.sql` | `CREATE TABLE IF NOT EXISTS` 之后接 `ALTER TABLE key_stats ADD COLUMN IF NOT EXISTS ...`。New API 读 `key_stats` 前看这两列在不在，不在就当 0，所以先发 New API、后跑 02 也不会报错 | 是 |
| 网关账号 | 部署 | 已经建过 `gateway_ro` 的库：用高权限账号 `ALTER ROLE gateway_ro RENAME TO gateway_pool;`（授权跟着角色走；PG 14 起默认的 SCRAM 密码改名后仍有效，MD5 密码会被清空、要重设），或者新建 `gateway_pool` 再对 `gateway_ro` 执行第 6 节 GRANT 的反向 REVOKE。然后以 `newapi_app` 重跑 `sql/03_gateway_grants.sql` 补新列授权 | 03 可重复执行 |

## 1. 表的归属

| 表 | 谁建 | 谁写 | 网关权限 |
| --- | --- | --- | --- |
| `channels` | New API 启动迁移（GORM AutoMigrate） | New API | 列级 `SELECT`，行级只看 `supplier_id > 0 AND pool_standby = false` |
| `suppliers` | New API 启动迁移 | New API（管理员接口） | `SELECT` |
| `pool_model_map` | New API 启动迁移 | New API（管理员接口） | `SELECT` |
| `pool_rev_seq`（序列）、`channels_pool_rev`（触发器） | New API 启动迁移 | 数据库自己 | 无需权限 |
| `uidx_channels_key_fingerprint_holder`、`uidx_channels_key_fingerprint_supplier`（部分唯一索引，第 4.1 节） | New API 启动迁移 | 数据库自己 | 无需权限 |
| `key_stats` | 部署时由 `newapi_app` 执行第 5 节 DDL（New API 代码不建、不迁移） | 网关 | `SELECT, INSERT, UPDATE` |

New API 读 `key_stats` 前先判断表是否存在；表不存在或某把 key 没有行时，号商看到的状态是 `pending`、数值是 0、时间是 `null`，渠道照常列出。

## 2. `channels`：网关可读的列

只有 `supplier_id > 0` 的行是号池的 key（下称「供应商渠道」）。New API 自己从不转发、测试、查询这些渠道：它们没有 abilities，不进渠道缓存的分组，`group` 固定为 `vendor-isolated`。候补行（`pool_standby = true`，第 4.1 节）被行级策略挡住，网关读不到；下表说的都是网关看得到的行。

| 列 | 类型 | 含义 |
| --- | --- | --- |
| `id` | bigint | key 的编号，等于 `key_stats.channel_id`。**同一个 `id` 的凭证永远不变**（New API 拒绝改凭证，第 7 节），换凭证 = 旧行下线 + 新行 |
| `supplier_id` | bigint | 所属供应商，`suppliers.id`；`> 0` |
| `type` | bigint | New API 渠道类型。`33` = AWS（`cloud_type=aws`），`3` = Azure（`cloud_type=azure`），`41` = GCP Vertex（`cloud_type=gcp`），`14` = Anthropic 原厂（`cloud_type=anthropic`）。不会变 |
| `key` | text | **密文**，格式见第 4 节。明文格式见下面「明文格式」表。不会变 |
| `status` | bigint | `1` 启用；`2` 禁用（号商或管理员手动停用，或已下线）；供应商渠道不会出现 `3` |
| `models` | text | 逗号分隔的我们的模型名；号商上的 key 每个名字在 `pool_model_map` 里都有该 `cloud_type` 的启用行（任一 `region`） |
| `settings` | text | JSON，按类型只可能有这些键。AWS：`aws_key_type`（`ak_sk` / `api_key`，可空）、`aws_api_type`（`invoke_model` / `mantle`，可空，空 = `invoke_model`；12-01 之前上的 key 都没有这个键）。Azure：`azure_resource`（必填，`^[a-z0-9][a-z0-9-]{1,62}$`）、`api_version`（可空，`^\d{4}-\d{2}-\d{2}(-preview)?$`）。GCP：`vertex_key_type`（`json` / `api_key`，恒有值，号商不填时为 `json`）、`vertex_region`（可空，`^(global\|[a-z]+-[a-z]+[0-9]+)$`）。Anthropic：空。不存地址：AWS 由网关按 `aws_api_type` 选 Bedrock InvokeModel 或 Bedrock Mantle 端点，区域取 key 明文的末段；Azure 完整地址由网关用 `azure_resource` 拼（域名后缀由网关决定，例如 `https://<azure_resource>.openai.azure.com`，待网关确认）；GCP 由网关用 Google 官方端点和 `vertex_region` 拼；Anthropic 由网关固定为官方地址。`aws_key_type`、`vertex_key_type`、`azure_resource` 属于凭证，不会变；`aws_api_type`、`api_version`、`vertex_region` 可以改 |
| `declared_tpm` | bigint | 声明的每分钟 token 上限（号商看到的 `tpm_limit`）；`0` = 没声明 |
| `declared_tpm_start` | bigint | 声明的起步额度（号商看到的 `tpm_start`）；`0` = 没声明，网关按配置的比例算 |
| `declared_rpm` | bigint | 声明的每分钟请求数上限（号商看到的 `rpm_limit`）；`0` = 没声明 |
| `daily_usd_limit` | numeric(18,6) | 声明的每日金额上限（美元）；`0` = 没声明。MVP 只存不用 |
| `pool_rev` | bigint | 增量游标，见第 3 节（备选） |
| `pool_removed_at` | bigint | 下线时间（unix 秒）；`0` 表示未下线 |
| `created_time` | bigint | 上 key 的时间（unix 秒） |

网关读不到 `base_url`、`setting`（代理）、`header_override`、`param_override`、`model_mapping` 等列；供应商渠道这些列本来也恒为空（New API 每次写入都清空）。`key_fingerprint`、`pool_standby` 两列也不授权给网关：网关不需要它们，行级策略已按 `pool_standby` 过滤。没有授权的列不能出现在网关查询的任何位置（包括 `WHERE`），否则整条语句报 `permission denied`。

**明文格式**（New API 上 key 时逐把校验，不合格的拒绝，见第 7 节）

| `type` | 明文 | New API 的校验 |
| --- | --- | --- |
| `33` AWS | `apikey\|region` 或 `ak\|sk\|region` | 竖线分 2 或 3 段，都非空、无空白；末段形如 `us-east-1`；`aws_key_type` 有值时段数必须对应 |
| `3` Azure | API key | 非空、无空白 |
| `41` GCP，`vertex_key_type=json` | 服务账号 JSON，**New API 重写过**：只保留 `type`、`project_id`、`private_key_id`、`private_key`、`client_email`、`client_id`（可无）六个键，`token_uri`、`auth_uri`、证书地址、`universe_domain` 都不存 | JSON 对象；`type = service_account`；`project_id`、`private_key_id`、`private_key`（PEM 私钥）、`client_email` 非空 |
| `41` GCP，`vertex_key_type=api_key` | API key | 非空、无空白、不是 JSON |
| `14` Anthropic | API key | 以 `sk-ant-` 开头、无空白；`sk-ant-admin` 开头的管理 key 拒绝 |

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
       daily_usd_limit, pool_rev, pool_removed_at, created_time
FROM channels
WHERE pool_removed_at = 0;
```

- 候补行（`pool_standby = true`）由行级策略挡掉，等价于「`pool_removed_at = 0` 且 `pool_standby = false`」。网关没有 `pool_standby` 列的权限，**不能**在 `WHERE` 里写它，写了整条语句报 `permission denied`。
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
       daily_usd_limit, pool_rev, pool_removed_at, created_time
FROM channels
WHERE pool_rev > $1
ORDER BY pool_rev
LIMIT 500;
```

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
| 同一家已上过这把（未下线，持有或候补都算），又上一次 | 拒绝，原因 `credential_unavailable` |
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
    created_at  BIGINT,                          -- unix 秒
    updated_at  BIGINT                           -- unix 秒
);
CREATE UNIQUE INDEX idx_suppliers_code ON suppliers (code);

CREATE TABLE pool_model_map (
    id             BIGSERIAL PRIMARY KEY,
    model          VARCHAR(255) NOT NULL,             -- 我们的模型名（channels.models 里的名字）
    cloud_type     VARCHAR(16)  NOT NULL,             -- aws / azure / gcp / anthropic
    region         VARCHAR(64)  NOT NULL DEFAULT '*', -- 区域或区域组（us-east-1、europe-west4、eastus、eu…）；'*' = 兜底
    upstream_model VARCHAR(255) NOT NULL,             -- 该云、该区域上的模型或部署名
    enabled        BOOLEAN      NOT NULL DEFAULT true
);
CREATE UNIQUE INDEX idx_pool_model_map_model_cloud_region ON pool_model_map (model, cloud_type, region);
```

`pool_model_map` 的用法：网关按 key 的区域查（AWS 取 key 明文末段，GCP 取 `vertex_region`，Azure 取它自己知道的资源区域），查不到用 `region = '*'` 的行；只用 `enabled = true` 的行。`region` 的取值由管理员录入，New API 只校验格式（`*` 或 `^[a-z0-9][a-z0-9-]{0,63}$`），不校验是不是真实区域。New API 校验号商填的模型名时不看区域：该模型在该云类型下任一区域有启用行即通过。

`key_stats` 由部署以 `newapi_app` 身份执行（`deploy/vendor-iso/sql/02_key_stats.sql` 与下面一致，另带给已建好的表补列的 `ALTER`）：

```sql
CREATE TABLE IF NOT EXISTS key_stats (
    channel_id            BIGINT PRIMARY KEY,                       -- = channels.id
    state                 VARCHAR(16)  NOT NULL DEFAULT 'pending',  -- pending/active/cooling/dead/removed
    state_reason          VARCHAR(64)  NOT NULL DEFAULT '',         -- 只放分类（见下表），不放上游原文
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
    updated_at            TIMESTAMPTZ  NOT NULL DEFAULT now()
);
```

**状态与原因**（网关写 `state`、`state_reason`；New API 照下表显示）

| `state` | 含义 | `state_reason` |
| --- | --- | --- |
| `pending` | 待验证（还没进过准入，或这把 key 还没有 `key_stats` 行） | 空 |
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

`key_stats` 里不放凭证、业务模型编号、场景、用户、上游错误原文。

## 6. 角色与授权

| 角色 | 用途 | 权限 |
| --- | --- | --- |
| `newapi_app` | New API 连接用，拥有全部表（含 `key_stats`、`pool_rev_seq`） | owner；不受行级策略影响 |
| `gateway_pool` | 网关连接用（12-01 前叫 `gateway_ro`） | 读 `channels` 的 14 列（行级只看非候补的供应商渠道）、`suppliers`、`pool_model_map`；读写 `key_stats`（`SELECT, INSERT, UPDATE`，不能 `DELETE`）。见下 |

```sql
-- 以 newapi_app（表 owner）执行；New API 首次启动迁移完成、key_stats 建好之后
GRANT USAGE ON SCHEMA public TO gateway_pool;

-- channels：只给列，不给 base_url / setting / header_override / key_fingerprint / pool_standby 等
GRANT SELECT (id, supplier_id, type, key, status, models, settings, declared_tpm, declared_tpm_start, declared_rpm,
              daily_usd_limit, pool_rev, pool_removed_at, created_time) ON channels TO gateway_pool;
-- 行级：网关只看得到非候补的供应商渠道（owner newapi_app 不受影响）
ALTER TABLE channels ENABLE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS gateway_supplier_rows ON channels;
CREATE POLICY gateway_supplier_rows ON channels FOR SELECT TO gateway_pool USING (supplier_id > 0 AND pool_standby = false);

GRANT SELECT ON suppliers, pool_model_map TO gateway_pool;
-- key_stats：表级读写（含第 5 节全部列，含 12-01 新加的四列），不给 DELETE
GRANT SELECT, INSERT, UPDATE ON key_stats TO gateway_pool;
```

行级策略的前提是 New API 用表 owner（`newapi_app`）连接：owner 不受策略约束。如果 New API 改用非 owner 角色连接，开启 RLS 后它会读不到任何渠道，必须先给该角色补策略（或 `BYPASSRLS`）。

New API 以后加列（GORM AutoMigrate）不会自动授权给 `gateway_pool`，网关要读新列时需要补一条列级 GRANT。列改名（`ALTER TABLE ... RENAME COLUMN`）时列级授权跟着列走，不用重授。`key_stats` 是表级授权，加列自动可读写。

## 7. New API 侧接口（号商与管理员）

号商：普通用户 + `vendor_channel:manage` 授权 + `users.supplier_id` 绑定到一家非 `internal` 的供应商；令牌用原版访问令牌（带 `vendor_channel:manage` scope 或旧版令牌）。

| 接口 | 谁 | 说明 |
| --- | --- | --- |
| `GET /api/channel/`、`GET /api/channel/search`、`GET /api/channel/:id` | 号商 | 只看本家 key。参数 `pool_status=pending\|active\|cooling\|dead\|removed\|standby`、`include_removed=false`（默认 `true`，已下线的照常列出）、`status`、`type`、`tag`。列表响应除 `type_counts` 外带 `pool_status_counts`（同一筛选条件下各 `pool_status` 的数量，六个键都有） |
| `POST /api/channel/`（`mode`=`single`/`batch`/`multi_to_single`） | 号商 | 上 key，见下面「上 key」；`models` 为空时取映射表里该云在任一区域有启用行的全部模型 |
| `PUT /api/channel/` | 号商 | 改 name/remark/models/tag/tpm_limit（或 declared_tpm）/tpm_start/rpm_limit/daily_usd_limit/settings；已下线的 key 不能改。**不能改凭证**：带非空 `key`、`type` 与原值不同、`settings` 改了 `aws_key_type` / `vertex_key_type` / `azure_resource`，整个请求拒绝，`message` 为 `credential_immutable: …（要换凭证请下线后重新上传）`。`key` 为空串视为没改（前端原样回存表单）。`settings` 里 `aws_api_type`、`api_version`、`vertex_region` 可以改 |
| `DELETE /api/channel/:id`、`POST /api/channel/batch` | 号商 | 下 key（软删除） |
| `POST /api/channel/status/batch`、`POST /api/channel/tag/enabled\|disabled`、`PUT /api/channel/tag` | 号商 | 启停、按标签操作；已下线的 key 不会被重新启用 |
| `POST /api/channel/:id/status`（`{"status":1\|2}`） | 号商 | 单个 key 启停，与 `POST /api/channel/status/batch` 同语义：只认本家 key（别家、平台渠道、不存在的都回 `record not found`），已下线的 key 不会被重新启用；响应同原版管理员接口，`data` 为状态是否有变化（`true`/`false`） |
| `GET /api/supplier/summary` | 号商 | 本家汇总（需求 3.3） |
| `POST /api/channel/`（管理员） | 管理员 | `channel.supplier_id` 不填 = `internal`；填供应商 id = 该家；显式 `0` = 原版平台渠道（New API 自己转发） |
| `PUT /api/channel/`（管理员，供应商渠道） | 管理员 | 与号商同样的规则，同样不能改凭证；改 `settings` 还要渠道敏感写权限 |
| `GET/POST /api/pool/suppliers`、`PUT /api/pool/suppliers/:id` | 管理员 | 供应商列表、新建、改 name/target_tpm/status |
| `POST /api/pool/supplier_users` | root | `{"user_id","supplier_id"}` 绑定号商账号（`0` 解绑；不能绑 `internal`） |
| `GET/POST /api/pool/model_map`、`PUT/DELETE /api/pool/model_map/:id` | 管理员 | 模型映射 CRUD。新建 `{"model","cloud_type","region","upstream_model","enabled"}`，`region` 不填或空 = `*`；(`model`, `cloud_type`, `region`) 重复时拒绝。改只允许 `upstream_model`、`enabled`；要改 `model`、`cloud_type`、`region` 就删了重建 |

**上 key**（`POST /api/channel/`）

- `single` 取一把；`batch` 和 `multi_to_single` 都拆成一把一条：GCP 服务账号按 JSON 数组拆（每个元素一把，元素可以是对象或 JSON 字符串），其余按换行拆；空行、空元素跳过。不会建原版的多 key 渠道。
- 一次最多 `VENDOR_MAX_KEYS_PER_REQUEST` 把（默认 500，按跳过空项后的数量算），超过时整个请求拒绝。
- 整个请求拒绝的情况：类型不在 `VENDOR_ALLOWED_CHANNEL_TYPES`（默认 `33,3,41,14`；报错里列出允许的类型）、settings 不合格（例如 `aws_api_type` 不是 `invoke_model` / `mantle`，报错以 `invalid_format:` 开头）、模型不在映射表、额度为负、GCP 批量不是 JSON 数组、加密或指纹密钥没配置、超过上限。
- 其余逐把处理：合格的建成，不合格的进 `rejected`。`reason` 只有三种：`invalid_format`（格式不对）、`unsupported_type`（凭证合法但不是我们收的种类：GCP 的 `type` 不是 `service_account`、Anthropic 管理 key）、`credential_unavailable`（第 4.1 节的重复）。任何报错和原因里都不出现凭证的片段。
- 额度字段 `tpm_limit`（或 `declared_tpm`）、`tpm_start`、`rpm_limit`、`daily_usd_limit` 可选，非负；`daily_usd_limit` 不超过 `1e12`。分别存进 `declared_tpm`、`declared_tpm_start`、`declared_rpm`、`daily_usd_limit` 列。

```json
{"success": true, "message": "", "data": {
  "ids": [8812], "id": 8812,
  "results": [{"input_index": 0, "channel_id": 8812}],
  "rejected": [{"input_index": 1, "reason": "invalid_format"}, {"input_index": 2, "reason": "credential_unavailable"}]
}}
```

只建成一把时带 `id`（原版形状），多把时没有。一把都没建成时 `success` 为 `false`，`message` 为 `no key was added; see data.rejected`，`data` 照样带 `ids: []`、`results: []`、`rejected`。

号商列表每把 key 的字段（需求 3.2）与来源：

| 字段 | 来源 |
| --- | --- |
| `id`、`name`、`remark`、`type`、`status`、`models`、`tag`、`settings` | `channels` |
| `cloud_type` | `channels.type`：`33`→`aws`，`3`→`azure`，`41`→`gcp`，`14`→`anthropic` |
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

时间字段都是 unix 秒，未知为 `null`。任何响应都不含 `key`（明文或密文）。`key_stats` 是 12-01 之前建的、还没有 `effective_tpm`、`last_min_requests` 两列时，这两个字段为 0。

汇总 `GET /api/supplier/summary` 的口径：

| 字段 | 口径 |
| --- | --- |
| `keys` | 本家全部 key 按 `pool_status` 计数；键为 `pending`、`active`、`cooling`、`dead`、`removed`、`standby` |
| `capacity_tpm_declared` | `pool_status = active` 且 `status = 1` 的 key 的 `tpm_limit` 之和 |
| `keys_without_limit` | 同一批 key 里 `tpm_limit = 0` 的数量。这些 key 按 0 计入声明容量，会让 `gap_tpm` 偏大 |
| `capacity_tpm_current` | 同一批 key 每把的此刻容量之和：`effective_tpm > 0` 取 `effective_tpm`，否则取 `tpm_limit × ramp_percent / 100`（整数除） |
| `tpm_used_last_minute` | 本家全部 key 的 `tpm_used_last_minute` 之和 |
| `utilization` | `tpm_used_last_minute / capacity_tpm_current`；分母为 0 时为 0 |
| `target_tpm` | `suppliers.target_tpm` |
| `gap_tpm` | `max(0, target_tpm − capacity_tpm_declared)` |
| `need_more_keys` | `gap_tpm > 0` |
| `last_24h.added` | `created_at` 在近 24 小时内的 key 数（含已下线的） |
| `last_24h.died` / `avg_alive_seconds` | `pool_status = dead` 且 `ended_at` 在近 24 小时内的 key 数，及其 `alive_seconds` 的平均值 |

## 8. 验证记录

- `router/vendor_channel_test.go` 的 `TestVendorChannelIsolation` 在 SQLite 和 PostgreSQL 16（一次性容器）上都通过；`key_stats` 用的是从本文第 5 节读出的 DDL 原文。
- `router/vendor_pool_dedupe_test.go`：第 4.1 节的规则在 SQLite 和 PG 16 上都通过；`TestVendorKeyConcurrentUploads` 在 PG 上让两家各 4 个请求同时上同一把，5 轮都只有一行持有。
- `router/vendor_pool_align_test.go`（12-01 夜，对齐网关）：改凭证被拒（号商和管理员；`key`、`type`、`aws_key_type`、`vertex_key_type`、`azure_resource`），改名称、备注、标签、额度、`aws_api_type` 照常；`removed` 命名；`effective_tpm`、`rpm_used_last_minute` 与 `capacity_tpm_current` 新算法；旧版 `key_stats`（没有新列）照常列出；`pool_model_map` 的 `region` 默认 `*`、三列唯一、号商校验跨区域；旧库升级（`rpm_limit`、`tpm_start` 改名，`region` 补列、旧唯一索引替换）重复启动幂等。PG 上 `TestGatewayPoolGrants` 从本文读出第 6 节的 GRANT 块原样执行，以 `gateway_pool` 身份：用第 3 节推荐的全量读读到持有行、读不到候补和平台渠道，读得到 `declared_rpm`、`declared_tpm_start`，读不到 `base_url`、`key_fingerprint`、`pool_standby`（在 `WHERE` 里引用也被拒），第 5 节三条写入语句原文（参数代入）执行后累计列按增量相加、此刻的值被覆盖，`DELETE key_stats` 被拒。
- `deploy/vendor-iso/sql/01`–`03`、`90`、`91`、`92` 在 PG 16 一次性容器上从空库跑通（见该目录文件头与 PR 描述）。

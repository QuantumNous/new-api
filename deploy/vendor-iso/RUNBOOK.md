# 供应商平台隔离区 · 上线 runbook（2026-12-01 晚）

> **12-01 夜对齐网关**：网关账号 `gateway_ro` 改名 `gateway_pool`，已下线状态 `retired` 改名 `removed`，channels 授权列改为 14 列（含改名后的 `declared_tpm_start`、`declared_rpm`），见 PG 契约「变更记录」。本文正文已随之改名，附录 D 的实测记录保留当时的名字。
>
> **12-02**：代码已全部合入 main，镜像从 **main** 构建（不再用 `feat/vendor-isolation`，它缺 PR #4）；号商域名先用 `vendor-test.fantacy.live`。下文提到 `feat/vendor-isolation` / `3330f3a` 的地方都按 main 理解。
>
> **12-03**：号商域名改用正式域名 `vendor.newapi2.com`，旧域名 `vendor-test.fantacy.live` 先并存、通知完号商再下。Deployment 的占位 `${vendor_domain}` 换成 `${session_trusted_urls}`（逗号分隔的完整 https 地址，Ingress 上每个域名一个），Ingress 多一条 `<LEGACY_VENDOR_DOMAIN>` 规则；并存和下线清单见 MANUAL-useast CF9。
>
> **手动执行请照 [`MANUAL-useast.md`](MANUAL-useast.md)**（12-01 晚定稿：用户本人执行；号商入口走 Cloudflare；P4 改可选、P8 不需要；Secret 5 项；渠道类型 `33,3,41,14`）。本文保留为设计依据和附录，两份冲突时以 MANUAL 为准。

**今晚的终点**：

1. 隔离区里的 New API（带号商隔离补丁，fork 分支 `feat/vendor-isolation`，PR #2）上线，经独立域名对首批号商开放。
2. 号商用访问令牌能上 key、下 key、看到自己 key 的状态；看不到别家的，拿不回任何 key。
3. 生产 VPC 里网关所在的交换机能读写隔离区 PG（VPC 对等连接）。探针 Job 改为可选（美西 12-01 已用同样拓扑实测），建议短跑 10 分钟。

**不在今晚范围**：网关读号池、网关发布（网关那边自己的发布单）；云效流水线（见待确认 Q11）。

**角色**：**用户** = 你（控制台操作、kubectl、生成并保管密钥、批准生产变更）；**网关同学** = 按 PG 契约接入、接收网关凭据；**Claude** = 只写物料和做本地实测，不碰任何云资源。

所有相对路径以仓库 `Lightspeed-Intelligence/new-api` 根目录为准，文件在 `deploy/vendor-iso/` 下。

**依据的代码版本**：PR #2（`feat/vendor-isolation`）提交 `3330f3a`（12-01 查）和它的 `docs/vendor-pool-pg-contract.md`（下称「契约」）。C4 构建时 PR #2 的 head 若已不是 `3330f3a`，先对一遍契约和下面 A4–A8 用到的接口再上（Q4）。

---

## 0.1 需用户批准的生产变更

下面每一项都动了生产或生产共享资源，执行前逐项批准。其余步骤只动隔离区里新建的资源。

| 编号 | 变更 | 对象 | 影响面 | 怎么验 | 怎么回滚 | 步骤 |
|---|---|---|---|---|---|---|
| P1 | 建 VPC 对等连接：生产 ↔ 隔离区 | 生产 VPC `vpc-0xi6wcu1km5p29pqn8hrg`、隔离区 VPC `vpc-0xijftdgk8g1m6sw7tcan` | 只建连接，不加路由前没有任何流量能过 | 对等连接状态「已激活」 | 先删 P2、N4 的路由，再删对等连接 | N2 |
| P2 | 生产路由表加一条：`10.88.2.0/24` → 对等连接 | 生产系统路由表 `vtb-0xief1kcjqzpq1ga6u9ri` | 生产 VPC 里所有交换机都多了一条去 `10.88.2.0/24` 的路由；这一段在生产没有在用（N1 核对），现有流量不变 | 路由条目状态「可用」；N7 探针通 | 删除这条路由条目 | N3 |
| P3 | 隔离区 PG 白名单加 `172.19.144.0/20` | PolarDB `pc-0xir7cuuq82lulka1` | 资源在隔离区，但效果是让生产交换机 prod-b 能连 PG | 白名单里出现新分组；N7 探针通 | 删除该白名单分组 | N5 |
| P4 | （可选，建议 10 分钟短跑）生产集群建命名空间 `vendor-iso-test`、Secret `pg-probe`、Job `pg-rw-probe`；验完删除命名空间 | ACK `tipsy-chat-ask`（`cdabe95251a0843e983951d48046d1b21`） | 一个 0.25 核的 Pod 跑 10 分钟，每秒连一次隔离区 PG；不碰网关的命名空间 | Job 日志「结论 全部成功」 | `kubectl delete ns vendor-iso-test` | N7、N9 |
| P5 | 美东 ACR 建命名空间 `vendor-iso`、仓库 `new-api` / `postgres`，并推镜像 | ACR 企业版 `lightspeed` = `cri-osnpqvv6y9x9qrqw`（us-east-1） | 只新增，不动已有命名空间和仓库 | 控制台能看到 tag 和 digest | 删除仓库 / 命名空间 | C2、C4、C5 |
| P6 | 美东 ACR 访问控制加隔离区 VPC（交换机 1a） | 同上 | 在隔离区交换机 1a 里占一个 IP，加一条 PrivateZone 解析；已绑定的 VPC 不受影响 | 访问控制里状态「已生效」；C6 能拉镜像 | 访问控制里删除该 VPC | C3 |
| P7 | （视情况）美东 ACR 公网访问白名单加构建机出口 IP | 同上 | 只多放行一个 IP 推镜像 | `docker login` 成功 | 删除该 IP | C4 |
| P8 | **不需要**（12-01 已核实该安全组出方向 172.16.0.0/12、100.64.0.0/10、0.0.0.0/0 全 Accept） | `sg-0xi0ke0c0loewq7o8hcm` | — | — | — | — |
| P9、P10 | Cloudflare 记录与规则；网关命名空间新建 Secret（网关发布时） | 见 MANUAL-useast 第 2 节 | | | | |

---

## 0.2 待确认

| 编号 | 事项 | 不确认时今晚怎么做 | 影响步骤 |
|---|---|---|---|
| Q1 | 独立域名 `<VENDOR_DOMAIN>`（走 Cloudflare）和源站证书 `<ALB_CERT_ID>` | 没有就 A2 先用 `vendor-pending.invalid`，停在 A9；入口按 MANUAL-useast 第 9 节最后做 | A2、A3、A7 |
| Q2 | 运维出口 IP `<OPS_EGRESS_IP>`（API Server 白名单） | 没有就连不上隔离区集群，线 2 的 C1 之后、线 3 全部卡住 | C1 |
| Q3 | 首批号商出口 IP `<VENDOR1_EGRESS_IP>` | ALB 白名单改为只放 Cloudflare 回源段，不再放号商 IP；号商 IP 限制改为可选的 Cloudflare WAF 规则（MANUAL-useast CF6） | A7 |
| Q4 | PR #2 还在变：今晚构建时的 head 若晚于 `3330f3a`，`sql/02`、`sql/03`、`sql/90` 和 A5–A8 的接口可能要跟着改 | C4 记下构建提交；不是 `3330f3a` 就先对比契约第 5–7 节和 `router/channel-router.go`，一致再上 | C4、A4–A8 |
| Q5 | 需求里写「key_stats 由网关建」，契约第 1 节定的是：部署时由 `newapi_app` 执行建表语句（表归 `newapi_app`），网关只有 SELECT / INSERT / UPDATE | 按契约做（`sql/02` 以 `newapi_app` 执行） | A4 |
| Q6 | 模型映射表 `pool_model_map` 的内容：我们的模型名 × 云类型（aws / azure）→ 云上的模型或部署名。号商上 key 时 `models` 里每个名字都必须在表里，否则被拒 | 没有就停在 A6 第 4 项：号商上不了 key（我方 A5 不受限制） | A6、A8 |
| Q7 | PolarDB 有没有开 SSL | 没开就 `sslmode=disable`，开了就 `require`（N1 核对） | A1、N7 |
| Q8 | （已关闭：美西 12-01 已验网关用集群域名可行，主备切换不用改）PolarDB 集群地址的域名在生产 VPC 里能不能解析 | N7 探针先用域名；出现 `dns` 失败就改用私网 IP `10.88.2.135`，并告诉网关同学（IP 在 PolarDB 换交换机时会变） | N7、A10 |
| Q9 | ECI 免密拉 ACR（注解 `k8s.aliyun.com/acr-instance-ids`）在隔离区集群里是否生效（未实测） | 不生效就改用拉取 Secret，做法见 C6「拉不到镜像时」 | C6、A2 |
| Q10 | 生产集群能不能拉 Docker Hub 的 `postgres:16-alpine` | 拉不到就把 Job 的镜像换成 C5 转存到美东 ACR 的那一份 | N7 |
| Q11 | 云效流水线 | 原 `pipeline.yaml` 已删：它转存的是原版镜像，和现在的方案不符。今晚本机构建、本机 kubectl。以后接流水线要先定：tipsy-pipelines 对 `env=prod` 只允许 main/master/dev/next，而镜像来自 `feat/vendor-isolation` | C4、A2 |
| Q12 | （已关闭）我方从公网验证 | 经 Cloudflare 验证（MANUAL-useast CF7），ALB 白名单不再临时加运维 IP | A7 |

---

## 1. 资源与名字

**已核实（美东 us-east-1，12-01）**

| 资源 | ID / 值 |
|---|---|
| 隔离区 VPC | `vpc-0xijftdgk8g1m6sw7tcan`（10.88.0.0/16），未加入云企业网 |
| 隔离区交换机 1a | `vsw-0xi2pijvf6nh70kzi2quj`（10.88.1.0/24）：放 New API、psql Pod、ACR 的 VPC 地址 |
| 隔离区交换机 1b | `vsw-0xiukojlyuy67v3anlleg`（10.88.2.0/24）：PolarDB 所在段，生产路由表只指向这一段 |
| 隔离区系统路由表 | `vtb-0xib1u5br24ge7s0e58xt` |
| 隔离区 PG | PolarDB PG 16 `pc-0xir7cuuq82lulka1`，2 节点；集群地址 `pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com:5432`（私网 IP 10.88.2.135）；无公网地址；白名单 10.88.0.0/16 |
| 生产 VPC | `vpc-0xi6wcu1km5p29pqn8hrg`（172.16.0.0/12），系统路由表 `vtb-0xief1kcjqzpq1ga6u9ri` |
| 网关所在集群 | ACK Serverless `tipsy-chat-ask`（`cdabe95251a0843e983951d48046d1b21`），只用交换机 prod-b `vsw-0xi555yxljfz8idxwhvux`（172.19.144.0/20），安全组 `sg-0xi0ke0c0loewq7o8hcm` |
| 美东 ACR | 企业版 `lightspeed` = `cri-osnpqvv6y9x9qrqw`（香港另有同名实例，不用）。公网域名 `lightspeed-registry.us-east-1.cr.aliyuncs.com`、VPC 域名 `lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com`（按 ACR 企业版的命名规则推出来的，以控制台「访问控制」页显示为准） |

**今晚新建的名字**

| 类别 | 名字 |
|---|---|
| 隔离区集群 | ACK Serverless Pro `vendor-iso`；命名空间 `vendor-platform`；Deployment / Service `vendor-newapi`；一次性 Pod `vendor-psql` |
| PG 库 | `newapi`（owner `newapi_app`）、`probe`（owner `pg_probe`，探针用，验完删） |
| PG 账号 | `newapi_app`（New API 用，拥有 New API 的全部表）、`gateway_pool`（网关用：12-02 晚起 public 下全部表 SELECT / INSERT / UPDATE / DELETE、全部序列 USAGE / SELECT / UPDATE，加默认权限；channels 行级只看、只改非候补的供应商渠道；契约第 6 节）、`pg_probe`（探针用，验完删） |
| k8s Secret | 隔离区 `vendor-platform/vendor-newapi`（5 个键 `SESSION_SECRET`、`CRYPTO_SECRET`、`SQL_DSN`、`POOL_KEY_ENCRYPTION_KEY`、`POOL_KEY_FINGERPRINT_KEY`）；生产 `vendor-iso-test/pg-probe`（键 `PGHOST`、`PGUSER`、`PGPASSWORD`、`PGDATABASE`） |
| ACR | 命名空间 `vendor-iso`，仓库 `new-api`、`postgres` |

**占位**

| 占位 | 含义 | 谁给 | 在哪用 |
|---|---|---|---|
| `<VENDOR_DOMAIN>` | 号商访问的独立域名，不带 `https://` | 你（Q1） | A2、A3、A7 |
| `<ALB_CERT_ID>` | 该域名证书在数字证书管理服务里的 ID（us-east-1 可用） | 你（Q1） | A7 |
| `<OPS_EGRESS_IP>` | 运维出口 IP | 你（Q2） | C1、A7 |
| `<VENDOR1_EGRESS_IP>` | 首批号商出口 IP（可选，只用于 Cloudflare WAF） | 号商（Q3） | MANUAL-useast CF6 |
| `<NEWAPI_DIGEST>` | C4 推送后得到的 `sha256:…` | C4 输出 | A2 |
| `<PSQL_DIGEST>` | C5 推送后得到的 `sha256:…` | C5 输出 | C6 |
| `<PROD_CONTEXT>` | 本机 kubeconfig 里 `tipsy-chat-ask` 的 context 名 | 你 | N7、N9 |

---

## 2. 三条线与依赖

三条线可以由不同的人在不同的终端同时做。**线 1 的 N7 / N9 连生产集群，线 2、线 3 连隔离区集群：分开终端，各自固定 `KUBECONFIG`，不要在同一个终端里切 context。**

```
共用准备  K1 生成密钥文件（三条线都要用，最先做）

线 1 网络与 PG   N1 核对 → N2 对等连接 → N3 生产路由 → N4 隔离区路由 → N5 PG 白名单 → N6 PG 账号与库 → N7 探针 → N9 收尾
                                                                            N8 集群安全组（等 C1）┘ （N8 在 N7 跑的时候做）
线 2 集群与镜像  C1 建集群 ─────────────────────────────┐
                 C2 ACR 仓库 → C3 ACR 加 VPC              ├→ C6 集群就绪（命名空间、网络策略、拉镜像、连 PG）
                         └→ C4 构建 New API、C5 转存 psql ┘
线 3 应用与账号  A1 Secret（等 C6、N6）→ A2 部署（等 C4）→ A3 首次初始化 → A4 SQL → A5 我方 key（internal）→ A6 供应商与号商账号
                 → A7 ALB / 证书 / DNS → A8 号商令牌与冒烟 → A9 出网全禁验证 → A10 交接给网关
```

| 线 | 步骤 | 谁做 | 生产变更 |
|---|---|---|---|
| 共用 | K1 | 你，本机脚本 | 否 |
| 线 1 | N1–N9 共 9 步 | 你，VPC / PolarDB 控制台；N7、N9 用 kubectl | P1、P2、P3、P4（可选） |
| 线 2 | C1–C6 共 6 步 | 你，ACK / ACR 控制台；C4、C5、C6 用本机命令 | P5、P6、P7 |
| 线 3 | A1–A10 共 10 步 | 你，本机命令（A3、A5、A6 经 port-forward 调 New API 接口）；A7 证书和 DNS 用控制台；A8 号商自己做 | 无 |

---

## 3. 共用准备

### K1 生成密钥文件（你，本机脚本）

所有密钥都在本机生成，写进只有你能读的目录，**值不进命令行参数、不进对话、不进工单**；之后的步骤只按文件路径引用。

生成脚本见 MANUAL-useast K1（12-01 晚改：PolarDB 密码改为 24 位、大小写数字和 `-_` 都有，美西实测纯字母数字会报 `InvalidAccountPassword.Malformed`；新增 `POOL_KEY_FINGERPRINT_KEY`，共 7 个文件）。

- **怎么验**：输出 7 行，长度：`pw_*` 各 24，`SESSION_SECRET`、`CRYPTO_SECRET` 各 64，`POOL_KEY_ENCRYPTION_KEY`、`POOL_KEY_FINGERPRINT_KEY` 各 44（base64 解码后 32 字节）。文件末尾没有换行。把 sha8 记进上线记录，交接时双方对 sha8（A10）。
- **保管**：`CRYPTO_SECRET`、`POOL_KEY_ENCRYPTION_KEY` 丢了，已加密的数据就解不开；当晚存进团队密码库（从文件复制，不经过对话）。
- **在控制台里填密码时**：`pbcopy < "$S/pw_newapi_app"` 后粘贴，填完 `pbcopy < /dev/null` 清空剪贴板。
- **回滚**：上线收尾后 `rm -P "$S"/*; rmdir "$S"`（密码库里留一份）。

---

## 4. 线 1：网络与 PG

### N1 只读核对（你，控制台；不改任何东西）

| 核对项 | 在哪看 | 期望 | 不符合时 |
|---|---|---|---|
| 隔离区路由表 `vtb-0xib1u5br24ge7s0e58xt` 没有 `0.0.0.0/0` 自定义路由 | VPC → 路由表 | 只有系统路由 | 停下，先查是谁加的 |
| 隔离区 VPC 没有 NAT 网关、VPN 网关、IPv6 网关，也不在云企业网里 | VPC → NAT 网关等按 VPC 过滤；云企业网实例搜 VPC | 都为空 | 停下 |
| 生产路由表 `vtb-0xief1kcjqzpq1ga6u9ri` 没有和 `10.88.2.0/24` 重叠的条目 | VPC → 路由表 → 路由条目（含云企业网学到的） | 没有；有更大的段（如 `10.0.0.0/8` 指向云企业网）也可以，`/24` 更精确会优先，但要记下来 | 有完全相同的 `10.88.2.0/24`：停下 |
| 生产安全组 `sg-0xi0ke0c0loewq7o8hcm` 出方向 | ECS → 安全组 → 出方向 | 默认全放行（12-01 已核实全 Accept，P8 不需要） | — |
| PolarDB SSL | PolarDB → 集群 → 安全管理 → SSL | 记下开没开（Q7） | — |

- **生产写**：否。**回滚**：无。

### N2 建 VPC 对等连接（你，VPC 控制台；P1）

- **在哪**：VPC 控制台 → 对等连接 → 创建对等连接。
- **填什么**：名称 `prod-to-vendor-iso`；发起端 VPC `vpc-0xi6wcu1km5p29pqn8hrg`；接收端 同账号、同地域（us-east-1）、VPC `vpc-0xijftdgk8g1m6sw7tcan`。
- **怎么验**：状态「已激活」（同账号一般创建即激活；显示「待接收」就在接收端点「接收」）。
- **回滚**：先删 N3、N4 的路由，再删对等连接。

### N3 生产路由表加去 PG 段的路由（你，VPC 控制台；P2）

- **在哪**：路由表 `vtb-0xief1kcjqzpq1ga6u9ri` → 添加路由条目。
- **填什么**：目标网段 `10.88.2.0/24`；下一跳类型「VPC 对等连接」；选 N2 建的连接。**只加这一条**，不加 `10.88.0.0/16`。
- **怎么验**：条目状态「可用」。
- **回滚**：删除这条路由条目。

### N4 隔离区路由表加回程路由（你，VPC 控制台）

- **在哪**：路由表 `vtb-0xib1u5br24ge7s0e58xt` → 添加路由条目。
- **填什么**：目标网段 `172.19.144.0/20`；下一跳「VPC 对等连接」，选 N2 的连接。**只加这一条**，不加 `172.16.0.0/12`。
- **怎么验**：条目状态「可用」。
- **回滚**：删除这条路由条目。

### N5 PG 白名单加网关交换机（你，PolarDB 控制台；P3）

- **在哪**：PolarDB `pc-0xir7cuuq82lulka1` → 集群白名单 → 添加白名单分组（不改原来放 `10.88.0.0/16` 的分组）。
- **填什么**：分组名 `gateway_prod_b`；地址 `172.19.144.0/20`。
- **怎么验**：白名单列表里两个分组：`10.88.0.0/16`、`172.19.144.0/20`。
- **回滚**：删除 `gateway_prod_b` 分组。

### N6 PG 账号与库（你，PolarDB 控制台）

- **在哪**：PolarDB `pc-0xir7cuuq82lulka1` → 配置与管理 → 账号管理 / 数据库管理。
- **填什么**：
  1. 账号管理 → 创建账号，账号类型「普通账号」，建 3 个：`newapi_app`、`gateway_pool`、`pg_probe`；密码分别从 `$S/pw_newapi_app`、`$S/pw_gateway_pool`、`$S/pw_pg_probe` 粘贴（见 K1）。
  2. 数据库管理 → 创建数据库：`newapi`，所有者 `newapi_app`，编码 UTF8；`probe`，所有者 `pg_probe`。
- **怎么验**：账号列表 3 个普通账号；数据库列表 `newapi`（owner `newapi_app`）、`probe`（owner `pg_probe`）。库内的权限收紧在 A4 做（PG 只能从 VPC 里连，控制台建完这一步就够 N7 用）。
- **回滚**：删除库 `probe`、`newapi`，再删 3 个账号（删 `newapi` 前先把 New API 缩到 0）。

### N7 探针：生产交换机读写隔离区 PG（你，kubectl 连生产集群；P4）

依赖：N2–N6 做完。可选步骤（P4），建议短跑 10 分钟。

```bash
# 专用终端，固定连生产集群
kubectl config use-context <PROD_CONTEXT>
kubectl get ns kube-system >/dev/null && kubectl config current-context   # 确认是 tipsy-chat-ask

kubectl apply -f deploy/vendor-iso/probe/00-namespace.yaml
S=~/vendor-iso-secrets
kubectl -n vendor-iso-test create secret generic pg-probe \
  --from-literal=PGHOST=pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com \
  --from-literal=PGUSER=pg_probe --from-literal=PGDATABASE=probe \
  --from-file=PGPASSWORD="$S/pw_pg_probe"
kubectl apply -f deploy/vendor-iso/probe/pg-rw-job.yaml
kubectl -n vendor-iso-test logs -f job/pg-rw-probe
```

主机名、账号名、库名不是密钥，可以用 `--from-literal`；密码只用 `--from-file`。

- **期望输出**：每秒一行 `<时间> ok <耗时>ms`；10 分钟后最后两行
  `汇总 总次数=… 失败次数=0 最长连续失败秒数=0.000（连续失败 0 次） p50=…ms p99=…ms …` 和 `结论 全部成功`。把这两行贴进上线记录。
- **N7 跑着的时候做 N8**：加完安全组规则后探针仍然全是 ok，说明拒绝规则不影响这条路径。
- **失败时看原因分类**（日志只有分类，不打印报错原文和连接参数）：

| 分类 | 先查 |
|---|---|
| `timeout` / `no_route` | N3、N4 路由；对等连接状态 |
| `dns` | Q8：把 `PGHOST` 换成 `10.88.2.135` 重跑（`kubectl -n vendor-iso-test delete job pg-rw-probe secret pg-probe`，再建一遍） |
| `auth` | N5 白名单；`pg_probe` 密码 |
| `refused` | PG 端口 / 地址 |
| `missing_object` / `other` | 账号对库 `probe` 有没有建表权限（owner 应是 `pg_probe`） |

- **拉不到镜像**（Q10）：把 Job 的 `image` 换成 C5 转存到美东 ACR 的那一份，用生产集群现有的拉取方式。
- **回滚**：`kubectl delete ns vendor-iso-test`。

### N8 隔离区集群安全组出方向拒绝生产网段（你，ECS 控制台）

依赖：C1 建完集群。

- **在哪**：ACK 控制台 → 集群 `vendor-iso` → 集群信息 → 基本信息，找到集群（ECI Pod）用的安全组 ID → ECS 控制台 → 安全组 → 出方向 → 手动添加。
- **填什么**：授权策略「拒绝」；优先级 1；协议「全部」；目的 `172.16.0.0/12`；描述 `vendor-iso 不主动访问生产`。
- **为什么不影响网关**：安全组有状态，生产侧主动发起的连接，回包不受出方向规则约束；PolarDB 本身也不在这个安全组里。
- **怎么验**：规则列表里有这一条，排在放行规则前面；N7 探针在加规则前后都是 ok。Pod 侧到生产网段不通在 A9 验（那里还有网络策略一层）。
- **回滚**：删除这条规则。

### N9 探针收尾（你；P4 的回滚）

```bash
kubectl config use-context <PROD_CONTEXT>
kubectl delete ns vendor-iso-test
```
然后在 PolarDB 控制台删库 `probe`、删账号 `pg_probe`，本机 `rm -P ~/vendor-iso-secrets/pw_pg_probe`。

- **怎么验**：`kubectl get ns vendor-iso-test` 返回 NotFound；控制台里库和账号都没了。

---

## 5. 线 2：集群与镜像

### C1 建隔离区 ACK Serverless 集群（你，ACK 控制台）

- **在哪**：容器服务 ACK → 集群列表 → 创建集群 → ACK Serverless 集群。
- **填什么**：

| 项 | 值 |
|---|---|
| 名称 / 地域 / 规格 | `vendor-iso` / 美国（弗吉尼亚）us-east-1 / **Pro 版**（网络策略只支持 Pro） |
| 专有网络 | `vpc-0xijftdgk8g1m6sw7tcan` |
| 交换机 | `vsw-0xi2pijvf6nh70kzi2quj`（1a）、`vsw-0xiukojlyuy67v3anlleg`（1b） |
| 配置 SNAT | **取消勾选**。勾着的话它会自动建 NAT 网关，隔离区就能出网了 |
| API Server 访问 | 勾选「使用 EIP 暴露 API Server」 |
| 安全组 | 自动创建**普通**安全组（N8 要加拒绝规则；企业级安全组只支持放行规则） |
| Service CIDR | `192.168.0.0/20`（不和 10.88.0.0/16、生产 172.16.0.0/12 重叠） |
| 组件 | 勾 **ALB Ingress**（不在这里建 ALB 实例，A7 用 AlbConfig 建）；装 **Poseidon** 并勾「为 ACS/ECI 实例启用 NetworkPolicy」；不装 Nginx Ingress；不装日志组件 |

- **建完**：
  1. 集群信息 → 基本信息 → API Server 访问控制：白名单只放 `<OPS_EGRESS_IP>/32`。
  2. 下载公网 kubeconfig 存成 `~/.kube/vendor-iso.kubeconfig`，`chmod 600`。线 2、线 3 的终端都先 `export KUBECONFIG=~/.kube/vendor-iso.kubeconfig`。
  3. 打防呆标记（A2、C6 靠它确认连的是隔离区集群）：
     ```bash
     kubectl create configmap vendor-iso-cluster-marker -n kube-public --from-literal=cluster=vendor-iso
     ```
- **怎么验**：`kubectl get ns` 能返回；从白名单外的出口连不上 API Server；VPC 里 NAT 网关列表仍为空；组件管理里 Poseidon、ALB Ingress Controller「运行中」；安全组类型是「普通安全组」。
- **装不上 Poseidon 时**：C6 跳过 `40-networkpolicy.yaml`，改用附录 B 的 ECI 专用安全组。
- **回滚**：删除集群（勾选一并删除它创建的资源），再核对 NAT 网关列表为空。

### C2 美东 ACR 命名空间与仓库（你，ACR 控制台；P5）

- **在哪**：容器镜像服务 → 实例列表 → 美国（弗吉尼亚）→ `lightspeed`（实例 ID 必须是 `cri-osnpqvv6y9x9qrqw`，香港的同名实例不用）。
- **填什么**：命名空间 `vendor-iso`（自动创建仓库关闭，默认仓库类型私有）；仓库 `new-api`、`postgres`（私有，代码源选本地仓库）。
- **怎么验**：命名空间下两个空仓库。
- **回滚**：删除这两个仓库和命名空间。

### C3 美东 ACR 加隔离区 VPC 访问（你，ACR 控制台；P6）

- **在哪**：实例 `cri-osnpqvv6y9x9qrqw` → 仓库管理 → 访问控制 → 专有网络 → 添加专有网络。
- **填什么**：VPC `vpc-0xijftdgk8g1m6sw7tcan`；交换机选 **1a** `vsw-0xi2pijvf6nh70kzi2quj`（ACR 在这个交换机里占一个 IP；不放 1b，因为生产路由表指向 1b）。需要开通云解析 PrivateZone 的，按提示开通；VPC 访问控制有配额，配额为 0 时先申请。
- **怎么验**：该 VPC 状态从「创建中」变成「已生效」；记下页面上显示的 VPC 域名，应为 `lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com`（不一致就以页面为准，替换下文所有这个域名）。真能不能拉在 C6 验。
- **回滚**：访问控制里删除该 VPC。

### C4 构建并推送 New API 镜像（你，本机命令；可能要 P7）

镜像用 fork `feat/vendor-isolation` 分支的仓库根 `Dockerfile` 构建。物料按 PR #2 提交 `3330f3a` 写（12-01 查），构建出来的提交不是它时见 Q4。

```bash
SRC=~/build/new-api-vendor-iso
git -C ~/github/new-api fetch origin main
git -C ~/github/new-api worktree add --detach "$SRC" origin/main
REV=$(git -C "$SRC" rev-parse --short=12 HEAD); echo "构建提交 $REV"     # 记进上线记录

REG=lightspeed-registry.us-east-1.cr.aliyuncs.com
docker login "$REG"        # 交互输入用户名和 ACR 访问凭证的密码，不要用 -p
docker buildx build --platform linux/amd64 -t "$REG/vendor-iso/new-api:$REV" \
  --metadata-file ~/vendor-iso-build.json --push "$SRC"
python3 -c 'import json,os; print(json.load(open(os.path.expanduser("~/vendor-iso-build.json")))["containerimage.digest"])'
```

- 输出的 `sha256:…` 就是 `<NEWAPI_DIGEST>`。
- `docker login` 失败且提示网络不通：ACR 公网访问没放行本机出口，做 P7。
- Apple 芯片的 Mac 构建 amd64 走模拟，比原生慢很多；有 amd64 的 Linux 机器就在那上面跑同样的命令。
- **`go mod download` 报 `proxy.golang.org … EOF`**（本机 12-01 实测会遇到）：只在临时副本里给构建阶段加国内代理再构建，模块内容由 `go.sum` 校验，产物不变：
  ```bash
  sed -i '' 's#^ENV GO111MODULE=on CGO_ENABLED=0 GOWORK=off#& GOPROXY=https://goproxy.cn,direct#' "$SRC/Dockerfile"
  ```
  改过的话在上线记录里写一句；这个改动不提交。
- **怎么验**：`docker buildx imagetools inspect "$REG/vendor-iso/new-api:$REV"` 显示 `Platform: linux/amd64`，Digest 和上面一致；ACR 控制台里有这个 tag。
- **回滚**：删除该 tag。用完 `git -C ~/github/new-api worktree remove "$SRC"`。

### C5 转存 psql 运维镜像（你，本机命令）

隔离区出不了网，psql Pod 的镜像也要放进 ACR。和探针用同一个 `postgres:16-alpine`（索引 digest `sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d`，12-01 本机实拉）。

```bash
SRC_IMG=postgres@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d
docker pull --platform linux/amd64 "$SRC_IMG"
docker tag "$SRC_IMG" "$REG/vendor-iso/postgres:16-alpine"
docker push "$REG/vendor-iso/postgres:16-alpine"     # 最后一行 digest: sha256:… 就是 <PSQL_DIGEST>
```

- 推上去的是单架构镜像，digest 和上游索引不同，属正常。
- **回滚**：删除该 tag。

### C6 集群就绪：命名空间、网络策略、拉镜像、连 PG（你，kubectl 连隔离区集群）

依赖：C1、C3、C5。

```bash
export KUBECONFIG=~/.kube/vendor-iso.kubeconfig
PSQL_IMAGE='lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com/vendor-iso/postgres@<PSQL_DIGEST>'   # 换成 C5 的 digest
ok=1
[ "$(kubectl get cm vendor-iso-cluster-marker -n kube-public -o jsonpath='{.data.cluster}')" = vendor-iso ] || { echo '不是隔离区集群'; ok=0; }
case "$PSQL_IMAGE" in *'<'*) echo 'PSQL_IMAGE 占位没替换'; ok=0;; esac
[ "$ok" = 1 ] && kubectl apply -f deploy/vendor-iso/k8s/00-namespace.yaml \
  && kubectl apply -f deploy/vendor-iso/k8s/40-networkpolicy.yaml \
  && sed "s#\${psql_image}#$PSQL_IMAGE#" deploy/vendor-iso/k8s/90-psql-pod.yaml | kubectl apply -f -
# C1 装不上 Poseidon 时：去掉上面 40-networkpolicy.yaml 那一行，改用附录 B
kubectl -n vendor-platform wait pod/vendor-psql --for=condition=Ready --timeout=300s
kubectl -n vendor-platform exec vendor-psql -- pg_isready -h pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com -p 5432
kubectl -n vendor-platform get pod vendor-psql -o wide       # IP 应在 10.88.1.0/24
```

- **怎么验**：`kubectl -n vendor-platform get networkpolicy` 3 条；psql Pod Ready（说明经 VPC 拉到了 ACR 镜像）；`pg_isready` 输出 `accepting connections`（说明网络策略放行了 PG，且 PG 白名单放行了 10.88.1.0/24）。
- **拉不到镜像时**（`kubectl -n vendor-platform describe pod vendor-psql` 看事件）：
  - 超时、解析失败：C3 没生效，或 PrivateZone 没关联到隔离区 VPC。
  - 401 / 403 / unauthorized：免密没生效（Q9）。改用拉取 Secret，挂到命名空间默认服务账号上，清单不用改：
    ```bash
    umask 077; d=$(mktemp -d ~/vendor-iso-acr.XXXXXX)
    python3 - "$d/dockerconfig.json" <<'EOF'
    import base64, getpass, json, sys
    srv = 'lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com'
    user = input('ACR 拉取账号: ').strip(); pw = getpass.getpass('ACR 密码: ')
    auth = base64.b64encode(f'{user}:{pw}'.encode()).decode()
    open(sys.argv[1], 'w').write(json.dumps({'auths': {srv: {'auth': auth}}}))
    EOF
    kubectl -n vendor-platform create secret generic vendor-acr-pull \
      --type=kubernetes.io/dockerconfigjson --from-file=.dockerconfigjson="$d/dockerconfig.json"
    rm -P "$d"/*; rmdir "$d"
    kubectl -n vendor-platform patch serviceaccount default -p '{"imagePullSecrets":[{"name":"vendor-acr-pull"}]}'
    kubectl -n vendor-platform delete pod vendor-psql   # 然后重新 apply 上面的 psql Pod
    ```
- psql Pod 留给 A4、A5 用，A5 之后删。
- **回滚**：`kubectl -n vendor-platform delete pod vendor-psql`；整体放弃时 `kubectl delete ns vendor-platform`。

---

## 6. 线 3：应用与账号

终端：`export KUBECONFIG=~/.kube/vendor-iso.kubeconfig`，`S=~/vendor-iso-secrets`。

### A1 建 Secret `vendor-newapi`（你，本机命令）

依赖：K1、N6、C6。

```bash
umask 077; S=~/vendor-iso-secrets
SSLMODE=disable     # Q7：PolarDB 开了 SSL 就改成 require
printf 'postgres://newapi_app:%s@%s:5432/newapi?sslmode=%s' "$(cat "$S/pw_newapi_app")" \
  pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com "$SSLMODE" > "$S/SQL_DSN"
kubectl -n vendor-platform create secret generic vendor-newapi \
  --from-file=SESSION_SECRET="$S/SESSION_SECRET" \
  --from-file=CRYPTO_SECRET="$S/CRYPTO_SECRET" \
  --from-file=SQL_DSN="$S/SQL_DSN" \
  --from-file=POOL_KEY_ENCRYPTION_KEY="$S/POOL_KEY_ENCRYPTION_KEY" \
  --from-file=POOL_KEY_FINGERPRINT_KEY="$S/POOL_KEY_FINGERPRINT_KEY"
```

`printf` 是 shell 内建命令，密码不会出现在进程列表里；`cat` 的参数只有文件名。

- **怎么验**：`kubectl -n vendor-platform describe secret vendor-newapi` 只显示键名和字节数：`SESSION_SECRET` 64、`CRYPTO_SECRET` 64、`POOL_KEY_ENCRYPTION_KEY` 44、`POOL_KEY_FINGERPRINT_KEY` 44、`SQL_DSN` 非 0。
- **回滚**：`kubectl -n vendor-platform delete secret vendor-newapi`。

### A2 部署 New API，先不建入口（你，本机命令）

依赖：A1、C4。

```bash
IMAGE='lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com/vendor-iso/new-api@<NEWAPI_DIGEST>'   # 换成 C4 的 digest
VENDOR_DOMAIN='<VENDOR_DOMAIN>'                                                                 # 换成主域名
SESSION_TRUSTED_URLS="https://$VENDOR_DOMAIN"   # Ingress 上还有别的域名（如并存期旧域名）就逗号接上它的 https 地址，见 MANUAL-useast CF9
mkdir -p ~/vendor-iso-render; R=~/vendor-iso-render/10-deployment.yaml
sed -e "s#\${image}#$IMAGE#g" -e "s#\${session_trusted_urls}#$SESSION_TRUSTED_URLS#g" deploy/vendor-iso/k8s/10-deployment.yaml > "$R"
ok=1
case ",$SESSION_TRUSTED_URLS," in *",https://$VENDOR_DOMAIN,"*) ;; *) echo '可信来源里没有主域名'; ok=0;; esac
[ "$(kubectl get cm vendor-iso-cluster-marker -n kube-public -o jsonpath='{.data.cluster}')" = vendor-iso ] || { echo '不是隔离区集群'; ok=0; }
case "$IMAGE" in *@sha256:*) ;; *) echo '镜像要按 digest 引用'; ok=0;; esac
grep -v '^[[:space:]]*#' "$R" | grep -nE '[$][{]|<' && { echo '还有没替换的占位'; ok=0; }
[ "$ok" = 1 ] && kubectl apply -f "$R" -f deploy/vendor-iso/k8s/20-service.yaml \
  && kubectl -n vendor-platform rollout status deploy/vendor-newapi --timeout=600s
# 主实例成功后再部署从实例，同一个镜像和可信来源
RS=~/vendor-iso-render/11-deployment-slave.yaml
sed -e "s#\${image}#$IMAGE#g" -e "s#\${session_trusted_urls}#$SESSION_TRUSTED_URLS#g" deploy/vendor-iso/k8s/11-deployment-slave.yaml > "$RS"
grep -v '^[[:space:]]*#' "$RS" | grep -nE '[$][{]|<' && { echo '还有没替换的占位'; ok=0; }
[ "$ok" = 1 ] && kubectl apply -f "$RS" \
  && kubectl -n vendor-platform rollout status deploy/vendor-newapi-slave --timeout=600s
```

- **为什么 1 主 1 从**：只有 master 跑数据库迁移和定时任务，主实例只能 Recreate；从实例滚动发布，主实例重建期间由它接流量。发布顺序固定先主后从，迁移必须向后兼容。详见附录 A；逐步操作以 MANUAL-useast A2 为准（含从单实例切到双实例的一次性顺序）。
- **怎么验**：
  - `kubectl -n vendor-platform get pod -l app=vendor-newapi -L node-role -o wide`：两个 Pod `1/1 Running`，一个 `master` 一个 `slave`，IP 都在 `10.88.1.0/24`。
  - `kubectl -n vendor-platform logs -l app=vendor-newapi,node-role=master --tail=-1 | head -30` 有 `using PostgreSQL as database` 和 `system is not initialized and no root user exists`，没有 `FATAL`。`deploy/vendor-newapi` 的 selector 只有 `app`，`logs deploy/vendor-newapi` 可能挑到从实例，所以按标签选。
  - 起不来：`describe pod` 看事件。拉镜像失败回 C6；`invalid SESSION_COOKIE_TRUSTED_URL` 是 `${session_trusted_urls}` 没替换；连库失败看 `SQL_DSN` 和 N6。
- **回滚**：先 `kubectl -n vendor-platform rollout undo deploy/vendor-newapi-slave`，再 `rollout undo deploy/vendor-newapi`；首次部署失败就 `kubectl -n vendor-platform delete deploy/vendor-newapi-slave deploy/vendor-newapi svc/vendor-newapi`。

### A3 首次初始化：建 root、关注册（你，port-forward；入口建之前必须做完）

**为什么先做这一步再建 ALB**：New API 首次启动后，谁先调 `/api/setup` 谁就成了 root。入口一开，公网上任何人都可能抢先。

另开一个终端保持转发：
```bash
export KUBECONFIG=~/.kube/vendor-iso.kubeconfig
kubectl -n vendor-platform port-forward deploy/vendor-newapi 13000:3000
```

原终端：
```bash
B=http://127.0.0.1:13000; umask 077; d=$(mktemp -d ~/vendor-iso-init.XXXXXX)
curl -s $B/api/setup; echo        # 期望 "status":false,"root_init":false,"database_type":"postgres"

# 1) 建 root（用户名不超过 12 个字符，不要叫 root）
read -rs 'ROOT_PW?root 密码（存进密码库）: '; echo; export ROOT_PW     # bash 用：read -rs -p '…' ROOT_PW
python3 -c 'import json,os;p=os.environ["ROOT_PW"];print(json.dumps({"username":"vroot","password":p,"confirmPassword":p,"SelfUseModeEnabled":False,"DemoSiteEnabled":False}))' \
  | curl -s -X POST $B/api/setup -H 'Content-Type: application/json' --data-binary @-; echo

# 2) 登录拿管理令牌，写进只有自己能读的请求头文件
python3 -c 'import json,os;print(json.dumps({"username":"vroot","password":os.environ["ROOT_PW"]}))' \
  | curl -s -X POST $B/api/user/login -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print("Authorization: Bearer "+json.load(sys.stdin)["data"]["access_token"])' > "$d/root.hdr"

# 3) 关注册、关定时测活和自动禁用/启用、关绘图和异步任务、写站点地址
for kv in RegisterEnabled=false PasswordRegisterEnabled=false \
          monitor_setting.auto_test_channel_enabled=false \
          AutomaticDisableChannelEnabled=false AutomaticEnableChannelEnabled=false \
          DrawingEnabled=false TaskEnabled=false TaskPluginEnabled=false \
          ServerAddress=https://<VENDOR_DOMAIN>; do
  printf '{"key":"%s","value":"%s"}' "${kv%%=*}" "${kv#*=}" \
    | curl -s -X PUT -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/option/; echo
done
```

| option 键 | 设为 | 作用 | 代码默认值 |
|---|---|---|---|
| `RegisterEnabled` | false | 关闭新用户注册 | true |
| `PasswordRegisterEnabled` | false | 关闭密码注册 | true |
| `monitor_setting.auto_test_channel_enabled` | false | 关定时测试渠道（环境变量 `CHANNEL_TEST_ENABLED=false` 另有强制覆盖） | false |
| `AutomaticDisableChannelEnabled` | false | 关失败自动禁用渠道 | false |
| `AutomaticEnableChannelEnabled` | false | 关测试成功自动启用 | false |
| `DrawingEnabled` / `TaskEnabled` / `TaskPluginEnabled` | false | 关绘图和异步任务 | true |
| `ServerAddress` | `https://<VENDOR_DOMAIN>` | 站点地址 | 空 |

另外 Deployment 的环境变量关了两个会主动访问上游的后台任务：`CHANNEL_UPSTREAM_MODEL_UPDATE_TASK_ENABLED=false`（代码默认 true）、`UPDATE_TASK=false`（代码默认 true）。供应商渠道（`supplier_id > 0`，含我方 `internal` 的）PR #2 本身就保证 New API 不测试、不查余额、不转发（契约第 2 节）。

- **怎么验**：`curl -s $B/api/setup` 返回 `"status":true`；`curl -s -H @"$d/root.hdr" $B/api/option/` 里上表各键都是目标值；注册被拒：`curl -s -X POST $B/api/user/register -H 'Content-Type: application/json' --data-binary '{"username":"probe1","password":"Probe-12345678"}'` 返回 `New user registration has been disabled by administrator`。
- 这个终端（`$d/root.hdr`、`ROOT_PW`）留到 A6 用完。
- **回滚**：option 改回原值。要整个重来：缩容到 0 → PolarDB 控制台删库 `newapi` 重建（N6 第 2 项）→ 从 A2 重做。

### A4 SQL：收紧权限、建 key_stats、网关授权、核对（你，psql Pod）

依赖：A2（New API 启动迁移已建好 channels、suppliers、pool_model_map，并插入了内置供应商 `internal`）、C6 的 psql Pod。

```bash
for f in 01_db_hardening 02_key_stats 03_gateway_grants 90_verify 91_verify_as_gateway; do
  kubectl -n vendor-platform cp deploy/vendor-iso/sql/$f.sql vendor-psql:/tmp/$f.sql
done
H=pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com
psql_as() {  # 用法：psql_as <账号> <sql 文件名>；密码交互输入（先 pbcopy < "$S/pw_<账号>"）
  kubectl -n vendor-platform exec -it vendor-psql -- psql "host=$H port=5432 dbname=newapi user=$1" -v ON_ERROR_STOP=1 -f /tmp/$2.sql
}
pbcopy < "$S/pw_newapi_app"
psql_as newapi_app 01_db_hardening
psql_as newapi_app 02_key_stats
psql_as newapi_app 03_gateway_grants
psql_as newapi_app 90_verify
pbcopy < "$S/pw_gateway_pool"
psql_as gateway_pool 91_verify_as_gateway
pbcopy < /dev/null
```

| 文件 | 以谁执行 | 做什么 | 来源 |
|---|---|---|---|
| `01_db_hardening` | `newapi_app` | 收回 PUBLIC 对库和 public schema 的默认权限，给 `gateway_pool` 连接和 schema 用法 | 本仓库 |
| `02_key_stats` | `newapi_app` | 建 key_stats（New API 代码不建这张表） | 契约第 5 节原文 |
| `03_gateway_grants` | `newapi_app` | 12-02 晚起：public 下全部表 SELECT / INSERT / UPDATE / DELETE、全部序列 USAGE / SELECT / UPDATE，`ALTER DEFAULT PRIVILEGES` 让以后建的表和序列自动带同样授权；开行级安全并建策略 `gateway_supplier_rows`（`FOR ALL`，只看、只改非候补的供应商渠道：`supplier_id > 0 AND pool_standby = false`）。不给 TRUNCATE 和 schema CREATE。跑过旧版 03 的库直接重跑 | 契约第 6 节原文 |
| `90_verify` | `newapi_app` | 17 项核对 | 期望值取自契约 |
| `91_verify_as_gateway` | `gateway_pool` | 从网关视角看：平台渠道一行都看不到 | — |

- **怎么验**：01–03 每条都返回 `REVOKE / GRANT / CREATE TABLE / ALTER TABLE / ALTER DEFAULT PRIVILEGES / DROP POLICY / CREATE POLICY`；90 的 16 行 `expected` 都等于 `actual`；91 的 `platform_rows_visible_expect_0` 是 0。A5 加完我方 key 后再跑一次 91，`supplier_rows` 应大于 0。
- 01 报 `must be owner of schema public`：改用 PolarDB 高权限账号执行 01 的 schema 那两行。
- psql Pod 留到 A5 之后再删：`kubectl -n vendor-platform delete pod vendor-psql`。
- **回滚**：重新收紧到 12-02 晚之前：以 `newapi_app` 执行 `REVOKE ALL ON ALL TABLES IN SCHEMA public FROM gateway_pool; REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM gateway_pool; ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM gateway_pool; ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM gateway_pool;`，再按 git 历史里的旧版 03 重授（`git show ee8b35699:deploy/vendor-iso/sql/03_gateway_grants.sql`，它会把策略换回 `FOR SELECT`）。整个撤销网关授权：上面四句之后再 `DROP POLICY gateway_supplier_rows ON channels; ALTER TABLE channels DISABLE ROW LEVEL SECURITY;`；key_stats 不要了再 `DROP TABLE key_stats;`。

### A5 我方自己的 key，归内置供应商 `internal`（你，root 经 port-forward）

管理员调 `POST /api/channel/` 时 `channel.supplier_id` 不填，就归 `internal`（契约第 7 节）：key 以 `enc:v1:` 密文入库，New API 不转发、不测试，网关按供应商渠道读。管理员加的 key 不受模型映射表限制；类型同样只能是 33（AWS）或 3（Azure）。**不要填 `supplier_id: 0`**，那是原版平台渠道，New API 会自己用它转发。

key 是密钥，不进命令行参数：先把它写进 600 文件（例如从密码库复制后 `pbpaste > "$S/internal_key_1"`，再 `pbcopy < /dev/null`），脚本按路径读。

```bash
# 接着 A3 的终端（有 $B、$d/root.hdr）
KEYFILE="$S/internal_key_1" python3 -c '
import json, os
key = open(os.environ["KEYFILE"]).read().strip()
# AWS：key 为 "apikey|region"（aws_key_type=api_key）或 "ak|sk|region"（aws_key_type=ak_sk）
# Azure：type 改 3，key 为 API key，settings 改 {"azure_resource": "<资源名>", "api_version": "<可空>"}
print(json.dumps({"mode": "single", "channel": {"type": 33, "key": key, "name": "internal-aws-01",
                  "models": "<我们的模型名，逗号分隔>", "declared_tpm": 0,
                  "settings": json.dumps({"aws_key_type": "ak_sk"})}}))' \
  | curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/channel/; echo
rm -P "$S/internal_key_1"
```

- **怎么验**：返回 `"success":true` 和渠道 id；A4 的 91 再跑一次 `supplier_rows` 变成 1；`newapi_app` 查 `SELECT id, supplier_id, left(key, 7) FROM channels;`，这一行 `supplier_id` 是 `internal` 的 id（`SELECT id FROM suppliers WHERE code = 'internal'`），key 前缀是 `enc:v1:`。
- **回滚**：root `DELETE /api/channel/<id>`（软删除，`pool_removed_at` 置为当前时间，网关视为 removed）。

### A6 号商：供应商、模型映射、账号与绑定（你，root 经 port-forward）

号商 = **普通用户**（role 1）+ 授权 `vendor_channel:manage` + `users.supplier_id` 绑定到一家非 `internal` 的供应商（契约第 7 节；PR #2 `middleware/vendor_auth.go` 的 `bindVendorSupplier`：没绑定或绑到 `internal` 的号商请求一律 403 `VENDOR_SUPPLIER_NOT_BOUND`）。

接着 A3 的终端：
```bash
# 1) 建供应商（code 只能是小写字母数字和 _-，2–64 位；target_tpm 是我们希望这一家提供的容量，可以先填 0 以后改）
curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' \
  --data-binary '{"code":"vendor01","name":"<号商名>","target_tpm":0}' $B/api/pool/suppliers; echo
#    记下返回的 data.id → SUPPLIER_ID
SUPPLIER_ID=<上一步的 id>

# 2) 建号商账号（普通用户 + vendor_channel:manage；只有 root 能授这一项，建普通用户不需要二次验证）
read -rs 'VENDOR_PW?号商初始密码（线下单独交给号商）: '; echo; export VENDOR_PW     # bash 用：read -rs -p '…' VENDOR_PW
python3 -c '
import json, os
print(json.dumps({"username": "vendor01", "display_name": "<号商名>", "password": os.environ["VENDOR_PW"], "role": 1,
                  "admin_permissions": {"vendor_channel": {"manage": True}}}))' \
  | curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/user/; echo
VENDOR_UID=$(curl -s -H @"$d/root.hdr" "$B/api/user/search?keyword=vendor01" \
  | python3 -c 'import sys,json;d=json.load(sys.stdin)["data"];items=d["items"] if isinstance(d,dict) else d;print([u["id"] for u in items if u["username"]=="vendor01"][0])')
echo "号商用户 id $VENDOR_UID"

# 3) 绑定账号到供应商（root）
printf '{"user_id":%d,"supplier_id":%d}' "$VENDOR_UID" "$SUPPLIER_ID" \
  | curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/pool/supplier_users; echo

# 4) 模型映射（Q6；每个「我们的模型名 × 云类型」一条，号商上 key 的 models 必须都在这里）
curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' \
  --data-binary '{"model":"<我们的模型名>","cloud_type":"aws","upstream_model":"<云上的模型或部署名>"}' $B/api/pool/model_map; echo
```

- 用户名不超过 12 个字符。
- **怎么验**（用号商账号登录拿令牌，只在本机文件里用）：
  ```bash
  python3 -c 'import json,os;print(json.dumps({"username":"vendor01","password":os.environ["VENDOR_PW"]}))' \
    | curl -s -X POST $B/api/user/login -H 'Content-Type: application/json' --data-binary @- \
    | python3 -c 'import sys,json;print("Authorization: Bearer "+json.load(sys.stdin)["data"]["access_token"])' > "$d/v.hdr"
  curl -s -H @"$d/v.hdr" $B/api/supplier/summary; echo            # 期望 "success":true，keys 各项为 0，target_tpm 为第 1 步的值
  curl -s -H @"$d/v.hdr" "$B/api/channel/?p=1&page_size=10"; echo # 期望 "total":0（看不到 A5 的我方 key）
  for p in /api/user/ /api/option/ /api/channel/test /api/pool/suppliers; do
    curl -s -o /dev/null -w "$p %{http_code}\n" -H @"$d/v.hdr" $B$p    # 期望都是 403
  done
  curl -s -H @"$d/root.hdr" $B/api/pool/model_map; echo           # 第 4 步的映射都在
  unset ROOT_PW VENDOR_PW; rm -P "$d"/*; rmdir "$d"
  ```
- 第 3 步之前用号商令牌调任何号商接口都应该是 403 `VENDOR_SUPPLIER_NOT_BOUND`。
- **回滚**：root 在用户管理里禁用或删除 `vendor01`；解绑：`{"user_id":<id>,"supplier_id":0}` 再调一次第 3 步；停用这家：`PUT /api/pool/suppliers/<id>` 设 `"status":2`；模型映射 `DELETE /api/pool/model_map/<id>`。

### A7 ALB、证书、DNS（改为走 Cloudflare，见 MANUAL-useast 第 9 节 CF1–CF8）

12-01 晚定：号商入口走 Cloudflare（橙云代理，SSL/TLS Full (strict)）。和原方案的差别：

| 项 | 原方案 | 现方案 |
|---|---|---|
| 证书 | 公网可信证书 | Cloudflare Origin CA 证书上传到数字证书管理服务（或阿里云签发的证书） |
| ALB 访问白名单 | 号商出口 IP + 临时运维 IP | 只放 Cloudflare 回源 IPv4 15 段（`k8s/30-albconfig.yaml` 已写好） |
| 号商 IP 限制 | ALB | 可选：Cloudflare WAF 自定义规则 |
| 客户端真实 IP | `TRUSTED_PROXIES=10.88.0.0/16` | `10.88.0.0/16` + Cloudflare 15 段（New API 不读 `CF-Connecting-IP`，用 XFF） |
| 验证 | 临时放运维 IP 直连 | 经 Cloudflare 看 `cf-ray`；直连 ALB 应被拒 |

仍然必须在 A3 之后才建 ALB 和 Ingress。

### A8 号商建访问令牌、冒烟（号商 + 你）

- **号商操作**：登录 `https://<VENDOR_DOMAIN>` → 改初始密码、开两步验证 → 个人设置 → 访问令牌 → 新建：权限只勾「Vendor Channels / Manage own vendor channels」（scope `vendor_channel:manage`），设有效期。新建时要再验证一次密码；令牌只显示一次，号商自己填进上号器。
- **号商能用的接口**（契约第 7 节；PR #2 `router/channel-router.go` 的 `vendorChannelHandlers` 和 `registerSupplierRoutes`；请求头 `Authorization: Bearer <令牌>`）：

| 方法 | 路径 | 用途 |
|---|---|---|
| GET | `/api/channel/`、`/api/channel/search`、`/api/channel/:id` | 只看本家 key，带状态和用量字段（`pool_status`、`alive_seconds`、`requests_total` 等，契约第 7 节）；参数 `pool_status`、`include_removed`、`status`、`type`、`tag`；任何响应都不含 key |
| POST | `/api/channel/`（`mode` = `single` / `batch`） | 上 key；`models` 为空时取映射表里该云的全部启用模型；只收 type、key、name、remark、models、tag、tpm_limit（或 declared_tpm）、settings，其余字段（base_url、代理、请求头等）不解析 |
| PUT | `/api/channel/` | 改 name / remark / models / tag / tpm_limit / tpm_start / rpm_limit / daily_usd_limit / settings；已下线的不能改。**不能改凭证**（key、type、aws_key_type、vertex_key_type、azure_resource），返回 `credential_immutable`，要换凭证请下线后重新上传（PG 契约变更记录第 4 条） |
| DELETE | `/api/channel/:id`；POST `/api/channel/batch` | 下 key（软删除，网关视为 removed） |
| POST | `/api/channel/status/batch`、`/api/channel/tag/enabled`、`/api/channel/tag/disabled`；PUT `/api/channel/tag` | 启停、按标签操作；已下线的 key 不会被重新启用 |
| GET | `/api/supplier/summary` | 本家汇总，含 `need_more_keys`、`gap_tpm` |
| GET | `/api/supplier/models` | key 的 `models` 能填哪些名字：按云类型列出映射表里有启用行的模型名 |

其他渠道接口（测试、查余额、取 key、排序等）和 `/api/pool/*` 对号商一律 403。渠道类型只允许 `VENDOR_ALLOWED_CHANNEL_TYPES`（12-01 晚定 `33,3,41,14`：AWS、Azure、GCP Vertex、Anthropic 原厂；41、14 要 PR #2 补上 cloud_type，见 MANUAL-useast C4 检查 2）。

- **冒烟**：
  1. 号商用上号器传 1 个 key。
  2. 号商 `GET /api/channel/` 只看到这一条，`pool_status` 是 `pending`（网关还没写 key_stats），响应里没有 `key` 字段；`GET /api/supplier/summary` 的 `keys.pending` 是 1。
  3. `newapi_app` 查 `SELECT id, supplier_id, left(key, 7) FROM channels;`：这一条的 `supplier_id` 是 A6 的 `SUPPLIER_ID`，key 前缀 `enc:v1:`；A5 的我方 key 号商看不到。
  4. 没有发生测活：`kubectl -n vendor-platform logs -l app=vendor-newapi --prefix --since=30m | grep -iE 'test channel|auto.?disable'` 没有输出（两个实例一起看）。
- **回滚**：号商或 root 撤销令牌；root 删除该渠道。

### A9 出网全禁验证（你）

控制台侧：VPC 里仍然没有 NAT 网关；隔离区路由表除了 N4 那条，没有别的自定义路由；ECI 实例没有公网 IP；VPC 不在云企业网里。

Pod 侧（镜像自带 `wget`）：
```bash
P=deploy/vendor-newapi; N=vendor-platform
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null https://www.aliyun.com; echo "公网域名 exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null http://1.1.1.1; echo "公网 IP exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null https://oss-us-east-1-internal.aliyuncs.com; echo "OSS 内网端点 exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null http://100.100.100.200/latest/meta-data/; echo "元数据服务 exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null http://172.19.144.1/; echo "生产 prod-b 段 exit=$?"'
```
- **期望**：5 条都非 0。前两条说明没有公网路径；中间两条说明网络策略生效；最后一条说明到生产不通（网络策略 + N8 安全组两层）。
- **已知残留（不在今晚范围）**：Pod 能经集群 DNS 解析公网域名，理论上有 DNS 隧道外传的可能；要堵需要云防火墙 DNS 防护或 PrivateZone 白名单，单独评估。
- **回滚**：无。

### A10 交接给网关同学（你）

| 交什么 | 怎么交 |
|---|---|
| PG 地址 | `pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com:5432`，库 `newapi`，账号 `gateway_pool`（N7 出现 `dns` 时改给 `10.88.2.135`，Q8） |
| `gateway_pool` 密码、`POOL_KEY_ENCRYPTION_KEY` | 经团队密码库，不走聊天和工单。对方写进网关的 Secret 后，双方各自对文件算 `shasum -a 256 <文件> \| cut -c1-8`，sha8 一致即同一把 |
| 网关能读写什么 | 契约第 2、5、6 节；A4 的 90、91 输出 |
| 拉取方式和解密 | 契约第 3 节（`pool_rev` 增量游标，回看重读 + 定期全量对账）、第 4 节（AES-256-GCM，`enc:v1:` 前缀，有测试向量） |

## 7. 整体回滚

按建的倒序，每一步都要你确认：

| 顺序 | 动作 | 不可逆 |
|---|---|---|
| 1 | 删 DNS 记录（先切断号商入口） | 否 |
| 2 | `kubectl delete -f ~/vendor-iso-render/31-ingress.yaml -f ~/vendor-iso-render/30-albconfig.yaml` | 否 |
| 3 | `kubectl -n vendor-platform scale deploy/vendor-newapi-slave deploy/vendor-newapi --replicas=0` | 否 |
| 4 | 要保留号商已上的 key：到此为止，库不动 | — |
| 5 | 生产侧：删 N3 路由（P2）→ 删 N4 路由 → 删对等连接（P1）→ 删 PG 白名单分组 `gateway_prod_b`（P3）；探针没删就 N9 | 否 |
| 6 | 彻底放弃：PolarDB 控制台删库 `newapi`、删账号 `newapi_app`、`gateway_pool` | **是** |
| 7 | `kubectl delete ns vendor-platform` | 是（Secret 一起删） |
| — | Cloudflare 记录、规则、Origin CA 证书的回滚见 MANUAL-useast 第 12 节 | — |
| 8 | 删除隔离区集群；ACR 访问控制删除隔离区 VPC（P6）；删除 ACR 仓库（P5） | 是 |

---

## 附录 A 多实例：1 主 1 从

结论（12-03 定）：1 个主实例 + 1 个从实例。原来 1 副本 + Recreate，每次发版入口断约 50 秒（返回 503），改成双实例后发版不断。不要求 Redis；两个实例共用 Secret `vendor-newapi`（`SESSION_SECRET`、`CRYPTO_SECRET` 一致），同一时刻只能有一个 master。

| 实例 | 清单 | 副本 | 发布策略 | `NODE_TYPE` | Pod 标签 |
|---|---|---|---|---|---|
| 主 | `k8s/10-deployment.yaml`，Deployment `vendor-newapi` | 1 | Recreate | `master` | `app: vendor-newapi`、`node-role: master` |
| 从 | `k8s/11-deployment-slave.yaml`，Deployment `vendor-newapi-slave` | 1 | RollingUpdate（`maxSurge: 1`、`maxUnavailable: 0`、`minReadySeconds: 10`） | `slave` | `app: vendor-newapi`、`node-role: slave` |

- **入口怎么覆盖两个实例**：Service `vendor-newapi`（`20-service.yaml`）的 selector 和网络策略（`40-networkpolicy.yaml`）都按 `app` 选 Pod，从实例的 Pod 带同样的 `app: vendor-newapi`，不用改就被选中。
- **主实例的 selector 为什么不改**：它只有 `app: vendor-newapi`，和从实例 Pod 的标签重叠。Deployment 的 selector 不可变，要改只能删了重建，删的那一下服务就断。重叠不影响各自管理 Pod：每个 ReplicaSet 的 selector 带 `pod-template-hash`，Pod 的 `ownerReferences` 指向各自的 ReplicaSet，主实例 Recreate 只删自己的 Pod（12-03 在真实集群上用两个临时 Deployment 实测）。副作用是 `kubectl logs/exec/port-forward deploy/vendor-newapi` 可能挑到从实例，要指定主实例就用 `-l app=vendor-newapi,node-role=master`。
- **发布顺序固定先主后从**：主实例启动时迁移数据库，从实例不迁移，新版本的从实例要等表结构就位。从单实例第一次切到双实例时反过来先从后主（MANUAL-useast A2）。
- **迁移必须向后兼容**：主实例重建的几十秒里，接流量的是旧版本的从实例，读写的是新版本迁移后的库。所以迁移只加表、加列，不删、不改名；要删列或改名，拆成两次发版（先发不再用旧列的代码，下一版再删）。回滚时迁移不回退，依据同一条。
- **从实例的发布**：先起新 Pod，就绪后再等 10 秒（`minReadySeconds`）才停旧 Pod。新 Pod 就绪到 ALB 把它加进后端实测约 5 秒，等它进了后端再停旧的；旧 Pod 停前 `preStop` 睡 10 秒让 ALB 摘掉它。
- **不加 PodDisruptionBudget**：集群是 ACK Serverless（ECI 虚拟节点），没有节点排空，PDB 防不住什么。

| 问题 | 源码依据（12-03 按 main `97f1c063e` 核过） | 对我们的影响 |
|---|---|---|
| 只有 master 做的事 | `common/init.go`：`NODE_TYPE != "slave"` 就是 master。只有 master：数据库迁移（`model/main.go` 的 `migrateDB`、审计日志表迁移 `MigrateAuditLogs`）；重置并重写内置角色权限（`service/authz/enforcer.go`、`seed.go`）；启动时迁移废弃的前端配置项和敏感词（`main.go`）；后台任务：系统定时任务（`service/system_task.go`，库表 `system_task_locks` 加锁）、订阅额度重置（`service/subscription_reset_task.go`）、Codex 凭证自动刷新（`service/codex_credential_refresh_task.go`）、插件凭证刷新（`service/provider_plugin*.go`）、过期登录会话和一次性认证流程的清理（`service/auth_cleanup.go`） | 主实例 1 副本、Recreate，保证同一时刻只有一个 master。主实例重建的几十秒里这些后台任务暂停，起来后继续 |
| 登录会话 | 库表 `user_sessions`；登录令牌用 `SESSION_SECRET` 签名 | 两个实例互认，号商不会因为请求落到另一个实例被登出 |
| 二次验证凭证 `proof_token` | `POST /api/verify` 签发（`service/auth_token.go` 的 `IssueSecurityProof`）：先在库表 `auth_flows` 写一行，再用 `SESSION_SECRET` 派生的密钥签 JWT；使用时（`middleware/secure_verification.go` → `service.ConsumeOperationProof`）验签后在库里事务内核销。Passkey 验证的中间状态、二次验证失败计数也在库里 | 在一个实例验证、到另一个实例用，可以通过。号商建访问令牌不受双实例影响 |
| 配置、渠道、权限 | 写入时给库里的版本号加一，每个实例每 3 秒查一次版本号、变了就重载（`service/node_sync.go`，`main.go` 的 `RegisterSyncTopic`）；另有每 `SYNC_FREQUENCY`（默认 60）秒的全量重载 | 一个实例上改了配置，另一个实例几秒内生效 |
| 只在进程内存里的状态 | 邮箱验证码、密码重置码（`common/verification.go`）；限流计数（`middleware/rate-limit.go`，没配 Redis 时用进程内计数） | 邮箱验证码在一个实例生成、到另一个实例校验会失败。号商平台关了注册、不用邮箱验证，目前不受影响；以后开邮箱验证要先上 Redis 或改代码。限流各实例各算，实际上限翻倍 |
| `SESSION_SECRET` | `common/constants.go`：不设就是进程启动时随机生成；登录令牌和 `proof_token` 都靠它签名 | 已从 Secret 注入，两个实例同一个值 |
| `CRYPTO_SECRET` | `common/init.go`：不设就等于 `SESSION_SECRET` | 已单独从 Secret 注入，不能换 |
| Redis | `common/redis.go`：不设 `REDIS_CONN_STRING` 就不启用 | 不是必需。需要全局一致的限流或邮箱验证时再在隔离区里建 |
| 数据库连接 | 代码默认 `SQL_MAX_OPEN_CONNS=1000` | 每个实例压到 20，两个实例最多 40；从实例滚动时短暂有 3 个 Pod，最多 60 |

**相对单实例变差的地方**：

- 两个版本会并存：主实例发完到从实例滚完，几十秒到几分钟里新旧版本同时接流量。前端页面、接口返回格式有不兼容改动时，号商可能在两次请求间看到不一致。
- 主实例重建期间只有从实例一个 Pod 在接流量，这段时间没有冗余；从实例滚动期间主实例在，不受影响。
- 后台任务只在主实例上跑，主实例重建期间暂停（同单实例）。
- 限流上限翻倍，邮箱验证码不能跨实例（见上表）。

**为什么不更多**：使用者是号商在后台和上号器里上 key，流量是人工操作量级；网关直接读 PG，不经过 New API。双实例是为了发版不断，不是为了容量。从实例的 `eci-vswitch` 和主实例一样只放 1a；要放开 1b 先把生产路由表的 `10.88.2.0/24` 收窄到 PG 的 IP。

## 附录 B 不支持 NetworkPolicy 时：ECI 专用安全组

在 VPC `vpc-0xijftdgk8g1m6sw7tcan` 建普通安全组 `sg-vendor-newapi-pod`，**删掉默认的出方向全放行**，规则如下：

| 方向 | 策略 | 协议:端口 | 对端 | 用途 |
|---|---|---|---|---|
| 出 | 拒绝（优先级 1） | 全部 | 172.16.0.0/12 | 不主动访问生产（同 N8） |
| 出 | 允许 | TCP 5432 | 10.88.2.0/24 | PolarDB |
| 出 | 允许 | UDP/TCP 53 | 100.100.2.136/32、100.100.2.138/32 | VPC DNS（ECI 用安全组时可能直接问 VPC DNS，未实测） |
| 出 | 允许 | TCP 443 | ACR 在交换机 1a 里占的 IP（C3） | 拉镜像 |
| 出 | 允许 | TCP 443 | 100.64.0.0/10 | OSS 内网（镜像层）。放开后 OSS 内网端点可达，有外传到他人 bucket 的残留风险 |
| 入 | 允许 | TCP 3000 | 10.88.0.0/16、100.64.0.0/10 | ALB 回源与健康检查 |

然后在 `k8s/10-deployment.yaml` 去掉 `k8s.aliyun.com/eci-security-group` 那行的注释并填安全组 ID，重新部署。A9 的 OSS 那条预期变成「通」，记录下来即可。

## 附录 C 号商在 PR #2 里能看到什么、能做什么

依据 PR #2 `3330f3a`：契约第 2、7 节，`router/channel-router.go`、`middleware/vendor_auth.go`、`middleware/auth.go`、`controller/supplier_channel.go`、`controller/pool_admin.go`、`service/authz/resources_vendor.go`，以及 A6 / A8 的本地实测。

| 类别 | 号商（普通用户 + `vendor_channel:manage` + 绑定供应商） |
|---|---|
| 渠道 | 只能看、改、下线 `supplier_id` 等于自己所绑供应商的 key；任何响应都不含 key（明文或密文）；只收契约列出的字段；模型必须在映射表里；类型受 `VENDOR_ALLOWED_CHANNEL_TYPES` 限制，`TaskPlugin`、`Codex` 两类永远不允许 |
| 存储 | key 以 AES-256-GCM 密文（`enc:v1:`）入库；`POOL_KEY_ENCRYPTION_KEY` 没配时拒绝写入，不回退明文 |
| New API 对供应商渠道 | 不选路、不测试、不查余额、不查上游模型；`group` 固定 `vendor-isolated` |
| 统计 | 渠道列表里的状态和用量字段、`/api/supplier/summary`，都只算本家 |
| 其他后台接口 | 号商是普通用户，管理员接口（用户、日志、设置、`/api/pool/*` 等）一律 403 |
| 访问令牌 | 只能给自己建；号商令牌要带 `vendor_channel:manage`（或旧版令牌）才能调号商接口 |
| 没绑供应商 / 绑到 `internal` | 号商接口一律 403 `VENDOR_SUPPLIER_NOT_BOUND`；root 绑到 `internal` 会被拒 |

## 附录 D 本地实测记录（2026-12-01，Mac 本机 Docker，用完已清理）

| 项 | 环境 | 结果 |
|---|---|---|
| 探针脚本 | 从 `probe/pg-rw-job.yaml` 原样取出脚本；`postgres:16-alpine`（同一 digest）以 uid 70、只读根文件系统运行；对端社区版 `postgres:16` | 正常时每秒一行 ok；PG 暂停 6 秒记 `timeout`、PG 停掉记 `dns`（docker 网络里容器名解析不到）、恢复后自动转 ok；汇总的总次数、失败次数、最长连续失败秒数、p50/p99 与逐行输出核对一致；SIGTERM 时先打印汇总再以 4 退出；Secret 缺键以 3 退出；日志里没有主机名和密码 |
| K1 生成密钥 | 本机临时目录 | 6 个文件权限 600、目录 700；长度 28 / 64 / 44，POOL key 解码 32 字节；值未输出；用完已删 |
| 镜像构建 | PR #2 `3330f3a` 源码（`git archive` 导出），仓库根 `Dockerfile`，本机原生 arm64 | 直接构建在 `go mod download` 报 `proxy.golang.org … EOF`；用 C4 里那条 `sed` 加 `GOPROXY=https://goproxy.cn,direct` 后构建成功。amd64 构建没在本机跑 |
| SQL 01–03、90、91 | 社区版 `postgres:16`，超级用户模拟控制台建 `newapi_app`、`gateway_ro` 和库 `newapi`（owner `newapi_app`）；New API 先启动完成迁移 | 01–03 以 `newapi_app` 执行通过（public schema 的 REVOKE / GRANT 不需要高权限），03 重复执行也通过；90 的 17 行全部一致；91 在加了 `internal` key、号商 key 和一条 `supplier_id = 0` 的平台渠道后，`gateway_ro` 看到 0 条平台渠道、2 条供应商渠道；号商下线的 key 在网关视角是 `status = 2`、`pool_removed_at > 0` |
| New API 启动 | 上面的镜像，非密钥环境变量从 `k8s/10-deployment.yaml` 原样取出，`SQL_DSN` 用 `newapi_app` | 迁移成功并自动建出 `internal` 供应商；重启后第二次启动正常 |
| A3 | 同上，port-forward 换成本机端口映射 | setup、登录、9 个 option、注册被拒全部符合 |
| A5 | 同上，key 从 600 文件读 | 管理员不填 `supplier_id` 的 key 归 `internal`，库里是 `enc:v1:` 密文 |
| A6 / A8 | 同上，建 2 家供应商、2 个号商 | 建供应商、建号商、按 `user/search` 取 id、绑定都成功；绑到 `internal` 被拒；绑定前号商接口 403 `VENDOR_SUPPLIER_NOT_BOUND`；号商上 type 33 成功，列表里 `cloud_type=aws`、`pool_status=pending`、没有 key 字段；模型不在映射表、type 1 都被拒；另一家号商列表为 0；summary 的 `keys.pending=1`、`need_more_keys=true`；号商调 `/api/user/`、`/api/option/`、`/api/channel/test`、`/api/pool/suppliers` 均 403；号商下线后 `pool_status=retired` |
| 清单校验 | kubeconform v0.8.0（容器版），Kubernetes 1.33 schema，严格模式 | `k8s/`、`probe/` 共 12 个资源：11 个通过，AlbConfig 是 CRD 跳过 |

**没有实测的**：PolarDB 上的 SQL 行为与控制台建账号；VPC 对等连接、路由、安全组；ACK Serverless、ECI 免密拉取、`eci-vswitch` 注解、Poseidon 网络策略、ALB 注解与访问白名单；ACR VPC 访问；上号器。

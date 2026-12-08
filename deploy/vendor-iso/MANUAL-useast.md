# 供应商平台 · 美东生产上线手册（手动执行版）

> 2026-12-01 晚定稿。执行人：你本人，用你自己的阿里云控制台身份和 Cloudflare 账号。
> 本文自成一体，照着从上往下做即可；`RUNBOOK.md` 是设计依据和附录（多实例、备用安全组、号商权限表、本地实测记录），两份冲突时以本文为准。
> 物料目录：`Lightspeed-Intelligence/new-api` **main** 分支的 `deploy/vendor-iso/`（PR #1–#4 已全部合入；镜像也从 main 构建，见 C4）。
>
> **12-02 定**：号商域名先用测试域名 **`vendor-test.fantacy.live`**（现有 zone `fantacy.live` 下的子域名，Cloudflare Pro 套餐）；以后换正式域名只重做 CF1–CF7。下文 `<VENDOR_DOMAIN>` 一律替换成它。
>
> **12-03 定**：以后都用正式域名 **`vendor.newapi2.com`**（zone `newapi2.com`，Cloudflare Free 套餐）。下文 `<VENDOR_DOMAIN>` 改为替换成它。旧域名 `vendor-test.fantacy.live` 先并存（Ingress 两个 host、可信来源两个地址），等通知完号商再下掉；并存和下线的检查清单见 CF9。

**上线终点**

| # | 终点 | 在哪验 |
|---|---|---|
| 1 | 隔离区 New API（带号商补丁，PR #2）跑起来，号商经 `https://<VENDOR_DOMAIN>`（Cloudflare 代理）登录、上 key、看自己 key 的状态 | V4–V10 |
| 2 | 生产网关所在交换机 prod-b 能经 VPC 对等连接读 `channels`、写 `key_stats` | V1–V3 |
| 3 | 隔离区出不了公网，也连不到生产 | V11 |

**不在今晚**：网关接入号池和网关发布（网关自己的发布单）；云效流水线（Q11）。

---

## 0. 怎么读这份文档

| 标记 | 含义 |
|---|---|
| **[P1]**…**[P10]** | 动了生产或生产共享资源，见第 2 节清单 |
| **必做 / 可选 / 视情况** | 每一步标题后都有。可选步骤不做的后果写在步骤里 |
| **可并行** | 第 1 节总表里写明哪些能同时做 |
| 「以控制台为准」 | 菜单名或字段名可能随控制台改版变化，找不到就按括号里的功能名找 |
| 「待确认」 | 我核实不了的事，第 14 节列了怎么确认 |

**每个终端先执行一次**（后文命令都依赖这几个变量）：

```bash
git -C ~/github/new-api fetch origin main
[ -d ~/github/new-api_worktrees/vendor-iso-main ] || git -C ~/github/new-api worktree add --detach ~/github/new-api_worktrees/vendor-iso-main origin/main
git -C ~/github/new-api_worktrees/vendor-iso-main checkout -q --detach origin/main
M=~/github/new-api_worktrees/vendor-iso-main/deploy/vendor-iso      # 物料目录 = main 最新
VENDOR_DOMAIN=vendor.newapi2.com                                    # 号商主域名（12-03 定；12-02 曾定测试域名 vendor-test.fantacy.live）
LEGACY_VENDOR_DOMAIN=vendor-test.fantacy.live                       # 并存期仍在服务的旧域名，下线后删掉这行（CF9）
SESSION_TRUSTED_URLS="https://$VENDOR_DOMAIN,https://$LEGACY_VENDOR_DOMAIN"   # 会话可信来源：Ingress 上每个域名都要在里面（CF9）
S=~/vendor-iso-secrets                                             # K1 生成的密钥目录（700，文件 600）
H=pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com     # 隔离区 PG 集群地址（不是密钥）
wipe() { if command -v shred >/dev/null; then shred -u "$@"; else rm -P "$@"; fi; }   # 安全删除：Linux 用 shred，Mac 用 rm -P
```

**三个终端，各自固定连一个集群，不在同一个终端里切 context**：

| 终端 | 连谁 | 额外初始化 |
|---|---|---|
| T1 生产 | 生产集群 `tipsy-chat-ask` | `PROD_CTX=<PROD_CONTEXT>; kp() { kubectl --context "$PROD_CTX" "$@"; }`，之后只用 `kp`，不用裸 `kubectl` |
| T2 隔离区 | 隔离区集群 `vendor-iso`（C1 建） | `export KUBECONFIG=~/.kube/vendor-iso.kubeconfig` |
| T3 转发 | 隔离区集群，只跑 port-forward | 同 T2 |

**密钥规矩**：密钥值只在 `$S` 下的 600 文件里；命令里只出现文件路径。控制台要填密码时 `pbcopy < 文件` 再粘贴，填完 `pbcopy < /dev/null` 清剪贴板。不要 `cat` / `echo` 这些文件。

---

## 1. 总表

耗时是预估（没有实测数据的写了区间），以实际为准。

| 阶段 | 步骤 | 做什么 | 预计耗时 | 谁 | 依赖 | 可并行 |
|---|---|---|---|---|---|---|
| 0 准备 | 第 3 节清单 | 凑齐域名、IP、构建机、凭证 | 30 分钟 | 你 | — | — |
| 0 准备 | K1 | 本机生成全部密钥文件 | 5 分钟 | 你 | — | — |
| 1 线 1 网络与 PG | N1 | 只读核对 | 10 分钟 | 你 | — | 和线 2 并行 |
| | N2 **[P1]** | 建 VPC 对等连接 | 5 分钟 | 你 | N1 | |
| | N3 **[P2]** | 生产路由表加 `10.88.2.0/24` | 5 分钟 | 你 | N2 | |
| | N4 | 隔离区路由表加回程 `172.19.144.0/20` | 5 分钟 | 你 | N2 | 和 N3 并行 |
| | N5 **[P3]** | PG 白名单加 `172.19.144.0/20` | 5 分钟 | 你 | — | 随时 |
| | N6 | PG 建账号和库 | 10 分钟 | 你 | K1 | 随时 |
| | N7 **[P4]** 可选 | 生产集群跑 10 分钟读写探针 | 15 分钟 | 你 | N3–N6 | 和 C 线并行 |
| | N8 | 隔离区集群安全组出方向拒绝生产段 | 5 分钟 | 你 | C1 | N7 跑的时候做 |
| | N9 可选 | 探针收尾 | 5 分钟 | 你 | N7 | |
| 1 线 2 集群与镜像 | C1 | 建 ACK Serverless 集群（**等待 15–25 分钟**） | 10 分钟操作 + 等待 | 你 | 第 3 节的运维出口 IP | **最先点**，等待时做线 1 和 C2–C5 |
| | C2 **[P5]** | ACR 命名空间和仓库 | 5 分钟 | 你 | — | 和 C1 并行 |
| | C3 **[P6]** | ACR 加隔离区 VPC 访问 | 5–10 分钟 | 你 | C2 | 和 C1 并行 |
| | C4 **[P5][P7]** | 构建并推送 New API 镜像 | 20–60 分钟（Mac 上模拟 amd64 慢） | 你 | C2 | 和 C1、线 1 并行 |
| | C5 **[P5]** | 转存 psql 镜像 | 5 分钟 | 你 | C2 | 和 C4 并行 |
| | C6 | 集群就绪：命名空间、网络策略、psql Pod、连 PG | 10 分钟 | 你 | C1、C3、C5、N6 | |
| 2 应用（不开公网） | A1 | 建 Secret（5 项） | 5 分钟 | 你 | K1、N6、C6 | |
| | A2 | 部署 New API | 10 分钟 | 你 | A1、C4 | |
| | A3 | 首次初始化（建 root、关注册） | 10 分钟 | 你 | A2 | |
| | A4 | 跑 SQL（收权、建 key_stats、网关授权、核对） | 10 分钟 | 你 | A2 | |
| | A5 可选 | 我方 key（归 `internal`） | 10 分钟 | 你 | A3、A4 | |
| | A6 | 号商：供应商、模型映射、账号、绑定 | 15 分钟 | 你 | A3 | |
| | A9 | 出网全禁验证 | 5 分钟 | 你 | A2、N8 | |
| 3 入口（等域名） | CF1 | 域名接入 Cloudflare；换正式域名重部署 | 10 分钟（新 zone 等 NS 生效另算） | 你 | 域名 | CF1–CF3 可在拿到域名后**随时**做，和阶段 1、2 并行 |
| | CF2 | 源站证书 | 10 分钟 | 你 | CF1 | |
| | CF3 | 证书上传到阿里云数字证书管理服务 | 5 分钟 | 你 | CF2 | |
| | CF4 | 建 ALB 和 Ingress（只放 Cloudflare 回源段） | 10 分钟 | 你 | **A3**、CF3 | |
| | CF5 **[P9]** | Cloudflare DNS 橙云、SSL/TLS Full (strict) | 10 分钟 | 你 | CF4 | |
| | CF6 **[P9]** 建议 | WAF 规则和限速 | 15 分钟 | 你 | CF5 | |
| | CF7 | 入口验证 | 10 分钟 | 你 | CF5 | |
| | CF8 | Cloudflare IP 段定期核对 | 每月 5 分钟 | 你 | CF4 | |
| | CF9 视情况 | 换域名 / 两个域名并存 / 下线旧域名 | 30 分钟 | 你 | CF7 | |
| 4 交付 | A8 | 号商建令牌、冒烟 | 15 分钟 | 号商 + 你 | CF7、A6 | |
| | A10 **[P10]** | 交接给网关同学 | 15 分钟 | 你 + 网关同学 | A4 | 网关发布时 |
| | 第 11 节 | 上线验收 | 20 分钟 | 你 | 全部 | |

**域名**：12-02 定先用测试域名 `vendor-test.fantacy.live`（现有 zone `fantacy.live`，不用改 NS），阶段 3 可以和阶段 1、2 一起做；换正式域名时按 CF1 第 3 步重部署、重做 CF2–CF7。12-03 定换正式域名 `vendor.newapi2.com`，旧域名先并存，按 CF9 做。

**关键路径**：C1 等待 → C6 → A1 → A2 → A3 → CF4 → CF5 → A8。其余都能塞进 C1 和 C4 的等待时间里。

---

## 2. 生产变更清单

除下表外，其余步骤只动隔离区里新建的资源。

| 编号 | 必要性 | 改什么 | 在哪个资源 | 影响 | 回滚 | 步骤 |
|---|---|---|---|---|---|---|
| P1 | 必做 | 建 VPC 对等连接 生产 ↔ 隔离区 | 生产 VPC `vpc-0xi6wcu1km5p29pqn8hrg`、隔离区 VPC `vpc-0xijftdgk8g1m6sw7tcan` | 只建连接；没加路由前没有流量能过 | 先删 P2 和 N4 的路由，再删对等连接 | N2 |
| P2 | 必做 | 生产路由表加 `10.88.2.0/24` → 对等连接 | 生产系统路由表 `vtb-0xief1kcjqzpq1ga6u9ri` | 生产 VPC 所有交换机多一条去 `10.88.2.0/24` 的路由；这一段生产没在用（N1 核对），现有流量不变 | 删这条路由条目 | N3 |
| P3 | 必做 | PG 白名单加 `172.19.144.0/20` | 隔离区 PolarDB `pc-0xir7cuuq82lulka1` | 资源在隔离区，效果是生产 prod-b 能连 PG | 删白名单分组 `gateway_prod_b` | N5 |
| P4 | 可选（建议做 10 分钟） | 生产集群建命名空间 `vendor-iso-test`、Secret `pg-probe`、Job `pg-rw-probe`；验完删命名空间 | ACK `tipsy-chat-ask`（`cdabe95251a0843e983951d48046d1b21`） | 一个 0.25 核 Pod 跑 10 分钟，每秒连一次隔离区 PG；不碰网关命名空间。美西 12-01 已用同样拓扑实测（每次 11–13ms） | `kp delete ns vendor-iso-test` | N7、N9 |
| P5 | 必做 | ACR 建命名空间 `vendor-iso`、仓库 `new-api` / `postgres`，推镜像 | 美东 ACR 企业版 `lightspeed` = `cri-osnpqvv6y9x9qrqw` | 只新增，不动已有命名空间和仓库 | 删仓库和命名空间 | C2、C4、C5 |
| P6 | 必做 | ACR 访问控制加隔离区 VPC（交换机 1a） | 同上 | 在隔离区 1a 占一个 IP，加一条 PrivateZone 解析；已绑定的 VPC 不受影响 | 访问控制里删该 VPC | C3 |
| P7 | 视情况 | ACR 公网白名单加构建机出口 IP | 同上 | 只多放一个 IP 推镜像。公网入口原本关着的话，开它算更大的变更，推完关回去 | 删该 IP（原来关着就关回去） | C4 |
| P8 | **不需要** | （原计划）生产安全组出方向放行 5432 | `sg-0xi0ke0c0loewq7o8hcm` | 12-01 已核实出方向 172.16.0.0/12、100.64.0.0/10、0.0.0.0/0 全 Accept | — | — |
| P9 | 视情况 | Cloudflare 加 DNS 记录、SSL 设置、WAF 规则 | `<VENDOR_DOMAIN>` 所在 zone | 新 zone：不影响任何现有业务。**挂在现有生产 zone 下的子域名**：只加记录和「按主机名限定」的规则，**不改 zone 级设置**（SSL 模式、最低 TLS 版本等会影响整个 zone） | 删记录和规则 | CF5、CF6 |
| P10 | 不在今晚（网关发布时） | 网关命名空间新建 Secret，放 `POOL_KEY_ENCRYPTION_KEY` 和 `gateway_pool` 密码 | 生产集群 `tipsy-chat-ask`，网关命名空间 | 新建一个 Secret，不改网关现有 Secret；网关 Deployment 引用它由网关发布单做 | `kp -n <网关命名空间> delete secret vendor-pool-gateway` | A10 |

---

## 3. 提前准备

| 东西 | 用途 | 谁给 | 用在 | 没有时 |
|---|---|---|---|---|
| 号商域名 `<VENDOR_DOMAIN>` = `vendor.newapi2.com`（12-03 定；12-02 曾定 `vendor-test.fantacy.live`，现为并存期旧域名 `<LEGACY_VENDOR_DOMAIN>`） | 号商入口 | 已定 | A2、A3、CF 全章 | — |
| 该域名在 Cloudflare 上的 zone，且你有 DNS、SSL/TLS、WAF、Origin CA 证书的编辑权限 | CF1–CF6 | 你 | CF 全章 | 新域名要先把 NS 切到 Cloudflare（CF1），生效可能几分钟到几小时 |
| 这个 zone 是新 zone 还是现有生产 zone | 决定 SSL 设置怎么改（P9） | 你 | CF5 | 按「现有 zone」的做法做，最安全 |
| Cloudflare 套餐（Free / Pro / Business / Enterprise） | 决定限速规则能建几条、周期多长 | 你：zone 概览页右侧能看到 | CF6 | 按 Free 的写法做 |
| 运维出口 IP `<OPS_EGRESS_IP>` | 隔离区集群 API Server 白名单；ACR 公网白名单（P7） | 你：在执行命令的机器上 `curl -s https://ifconfig.me` | C1、C4 | 连不上隔离区集群，C1 之后全卡住 |
| 首批号商出口 IP `<VENDOR1_EGRESS_IP>`（可选） | Cloudflare 上只放号商 IP（CF6 R2） | 号商 | CF6 | 不做 R2，靠账号密码 + 两步验证 + 限速 |
| 构建机：Docker 带 buildx；能连 ACR 公网 | C4、C5 | 你 | C4、C5 | amd64 Linux 最好；Apple 芯片 Mac 也行但慢 |
| 本机工具：`kubectl`、`python3`、`openssl`、`curl`、`dig`、`shasum`、`pbcopy`、`git` | 全程 | 你 | 全程 | — |
| ACR 访问凭证（企业版实例的固定密码） | `docker login` | 你：ACR 实例 → 仓库管理 → 访问凭证（以控制台为准）。**已设置过就用密码库里那份，不要重置**（重置会让用这把密码的地方失效） | C4、C5 | — |
| 生产集群 kubeconfig 的 context 名 `<PROD_CONTEXT>` | N7（可选）、A10 | 你：`kubectl config get-contexts` | N7、N9、A10 | 不做 N7；A10 交给网关同学 |
| 模型映射表内容（Q6）：我们的模型名 × 云类型 → 云上的模型/部署名 | 号商上 key 时校验 | 你 / 产品 | A6 | 号商上不了 key（我方 A5 不受限） |
| 首批号商信息：名字、code（小写字母数字 `_-`，2–64 位）、目标 TPM | A6 | 你 | A6 | — |
| 团队密码库里的条目 | 存 K1 生成的关键密钥、root 密码 | 你 | K1、A3、A10 | 丢了 `CRYPTO_SECRET` / `POOL_KEY_ENCRYPTION_KEY` 已加密数据就解不开 |
| 网关同学：网关命名空间名、要的 Secret 键名、是否需要 `POOL_KEY_FINGERPRINT_KEY` | A10 | 网关同学 | A10 | A10 推迟到网关发布 |

---

## 4. 资源与名字

**已核实（美东 us-east-1，12-01 只读查询）**

| 资源 | ID / 值 |
|---|---|
| 生产 VPC | `vpc-0xi6wcu1km5p29pqn8hrg`（172.16.0.0/12），系统路由表 `vtb-0xief1kcjqzpq1ga6u9ri` |
| 网关集群 | ACK `tipsy-chat-ask`（`cdabe95251a0843e983951d48046d1b21`），只用交换机 prod-b `vsw-0xi555yxljfz8idxwhvux`（172.19.144.0/20），安全组 `sg-0xi0ke0c0loewq7o8hcm`（出方向全放行） |
| 隔离区 VPC | `vpc-0xijftdgk8g1m6sw7tcan`（10.88.0.0/16），不在云企业网 |
| 隔离区交换机 1a | `vsw-0xi2pijvf6nh70kzi2quj`（10.88.1.0/24）：New API、psql Pod、ACR 的 VPC 地址 |
| 隔离区交换机 1b | `vsw-0xiukojlyuy67v3anlleg`（10.88.2.0/24）：PolarDB 所在段；生产路由表只指向这一段 |
| 隔离区系统路由表 | `vtb-0xib1u5br24ge7s0e58xt` |
| 隔离区 PG | PolarDB PG 16 `pc-0xir7cuuq82lulka1`，2 节点；集群地址 `pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com:5432`（私网 IP 10.88.2.135）；无公网；白名单 10.88.0.0/16 |
| 美东 ACR | 企业版 `lightspeed` = `cri-osnpqvv6y9x9qrqw`（香港另有同名实例，不用）。公网域名 `lightspeed-registry.us-east-1.cr.aliyuncs.com`、VPC 域名 `lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com`（按命名规则推出，以 C3 页面显示为准） |

**美西 12-01 同拓扑实测结论（不用重测）**：对等连接后网关侧 Pod 读写 PG 每次 11–13ms；PG 主备切换连续失败 2 秒后自动恢复，连集群域名不用改（所以 RUNBOOK 的 Q8 关闭，网关用域名）；隔离区出不了公网；隔离区访问不到 dev 的 PG 和 Pod。

**今晚新建的名字**

| 类别 | 名字 |
|---|---|
| 隔离区集群 | ACK Serverless Pro `vendor-iso`；命名空间 `vendor-platform`；Deployment `vendor-newapi`（主实例）、`vendor-newapi-slave`（从实例），Service `vendor-newapi`；一次性 Pod `vendor-psql` |
| PG 库 | `newapi`（owner `newapi_app`）；`probe`（owner `pg_probe`，只在做 N7 时建，验完删） |
| PG 账号 | `newapi_app`（New API 用，拥有全部表）；`gateway_pool`（网关用；12-02 晚起对全部表可读写，channels 有行级策略，契约第 6 节）；`pg_probe`（只在做 N7 时建） |
| k8s Secret | 隔离区 `vendor-platform/vendor-newapi`，5 个键：`SESSION_SECRET`、`CRYPTO_SECRET`、`SQL_DSN`、`POOL_KEY_ENCRYPTION_KEY`、`POOL_KEY_FINGERPRINT_KEY`；生产 `vendor-iso-test/pg-probe`（N7）；生产网关命名空间 `vendor-pool-gateway`（P10） |
| ACR | 命名空间 `vendor-iso`，仓库 `new-api`、`postgres` |
| ALB | `vendor-iso-alb`（由 AlbConfig 建） |
| Cloudflare | DNS 记录 `<VENDOR_DOMAIN>`（并存期还有旧 zone 里的 `<LEGACY_VENDOR_DOMAIN>`）；规则名都以 `vendor-iso-` 开头 |

**占位**

| 占位 | 含义 | 从哪来 | 在哪用 |
|---|---|---|---|
| `<VENDOR_DOMAIN>` | 号商主域名，不带 `https://` | 你 | A2、A3、CF |
| `<LEGACY_VENDOR_DOMAIN>` | 并存期仍在服务的旧域名（现为 `vendor-test.fantacy.live`），不带 `https://` | 你 | CF4、CF9 |
| `${session_trusted_urls}` | 会话可信来源：逗号分隔的完整 https 地址，Ingress 上每个域名一个（shell 变量 `$SESSION_TRUSTED_URLS`） | 你 | A2、CF1、CF9 |
| `<OPS_EGRESS_IP>` | 运维出口 IP | 第 3 节 | C1、C4、CF6 |
| `<VENDOR1_EGRESS_IP>` | 号商出口 IP（可选） | 号商 | CF6 |
| `<PROD_CONTEXT>` | 生产集群 kubeconfig context | 你 | T1 |
| `<NEWAPI_DIGEST>` | New API 镜像 `sha256:…` | C4 输出 | A2 |
| `<PSQL_DIGEST>` | psql 镜像 `sha256:…` | C5 输出 | C6 |
| `<ALB_CERT_ID>` | 源站证书在数字证书管理服务里的 ID | CF3 | CF4 |
| `<ALB_DNS>` | ALB 的 DNS 名称 | CF4 输出 | CF5、CF7 |

---

## 5. 阶段 0：准备

### K1 生成密钥文件（必做，本机）

所有密钥在本机生成，写进只有你能读的目录。已存在的文件不覆盖（`CRYPTO_SECRET`、`POOL_KEY_ENCRYPTION_KEY` 用过就不能换）。

```bash
umask 077; S=~/vendor-iso-secrets; mkdir -p -m 700 "$S"
python3 - "$S" <<'EOF'
import base64, os, secrets, string, sys
d = sys.argv[1]
LOWER, UPPER, DIGIT, SPECIAL = string.ascii_lowercase, string.ascii_uppercase, string.digits, '-_'
def pw():
    # PolarDB：8–32 位；美西实测大小写、数字、特殊字符要都有，否则 InvalidAccountPassword.Malformed。
    # 特殊字符只用 - 和 _：放进 SQL_DSN 不用转义。24 位，首字符是字母。
    alpha = LOWER + UPPER + DIGIT + SPECIAL
    while True:
        p = ''.join(secrets.choice(alpha) for _ in range(24))
        if p[0] in LOWER + UPPER and all(any(c in g for c in p) for g in (LOWER, UPPER, DIGIT, SPECIAL)):
            return p
b64_32 = lambda: base64.b64encode(secrets.token_bytes(32)).decode()
vals = {'pw_newapi_app': pw, 'pw_gateway_pool': pw, 'pw_pg_probe': pw,
        'SESSION_SECRET': lambda: secrets.token_hex(32), 'CRYPTO_SECRET': lambda: secrets.token_hex(32),
        'POOL_KEY_ENCRYPTION_KEY': b64_32, 'POOL_KEY_FINGERPRINT_KEY': b64_32}
for name, gen in vals.items():
    path = os.path.join(d, name)
    if os.path.exists(path):
        continue
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    os.write(fd, gen().encode()); os.close(fd)
EOF
for f in "$S"/*; do printf '%-26s len=%s sha8=%s\n' "${f##*/}" "$(wc -c < "$f" | tr -d ' ')" "$(shasum -a 256 "$f" | cut -c1-8)"; done
```

| 怎么确认做对了 | 期望 |
|---|---|
| 输出行数 | 7 行 |
| 长度 | `pw_*` 各 24；`SESSION_SECRET`、`CRYPTO_SECRET` 各 64；`POOL_KEY_ENCRYPTION_KEY`、`POOL_KEY_FINGERPRINT_KEY` 各 44（base64 解码后 32 字节） |
| 权限 | `ls -ld "$S"` 是 `drwx------`；文件都是 `-rw-------` |
| 记录 | 把 7 个 sha8 记进上线记录（交接时双方对 sha8） |

- **12-01 夜之前跑过 K1、手上是 `pw_gateway_ro`**：网关账号已改名 `gateway_pool`（PG 契约变更记录第 7 条），文件跟着改名 `mv "$S/pw_gateway_ro" "$S/pw_gateway_pool"`，不要重新生成；PolarDB 里已经建了 `gateway_ro` 账号的，见 A4 开头的「账号改名」。
- **之前按旧版 RUNBOOK 生成过 `pw_*`（28 位纯字母数字）**：PolarDB 账号还没建，就 `wipe "$S"/pw_*` 后重跑上面的脚本；账号已经建好且能登录，就保留。
- **保管**：当晚把 `CRYPTO_SECRET`、`POOL_KEY_ENCRYPTION_KEY`、`POOL_KEY_FINGERPRINT_KEY`、`pw_newapi_app`、`pw_gateway_pool` 存进团队密码库（`pbcopy < 文件` 粘贴进密码库，再 `pbcopy < /dev/null`）。
- **回滚**：上线收尾（第 11 节做完）后 `wipe "$S"/*; rmdir "$S"`。密码库里留一份。

---

## 6. 阶段 1 · 线 1：网络与 PG

### N1 只读核对（必做，控制台，不改任何东西）

| 核对项 | 在哪看 | 期望 | 不符合时 |
|---|---|---|---|
| 隔离区路由表 `vtb-0xib1u5br24ge7s0e58xt` 没有 `0.0.0.0/0` 等自定义路由 | 专有网络 VPC 控制台 → 路由表 → 点该表 → 路由条目列表 → 自定义路由条目 | 空 | 停下，先查是谁加的 |
| 隔离区 VPC 没有 NAT 网关、VPN 网关、IPv6 网关 | VPC 控制台 → NAT 网关 / VPN 网关 / IPv6 网关，按 VPC 过滤 | 都为空 | 停下 |
| 隔离区 VPC 不在云企业网 | 云企业网 CEN 控制台 → 实例 → 网络实例，搜 VPC ID | 搜不到 | 停下 |
| 生产路由表 `vtb-0xief1kcjqzpq1ga6u9ri` 没有 `10.88.2.0/24` 或包含它的条目 | 同上，看自定义路由条目和「动态路由 / 云企业网学到的路由」（以控制台为准） | 没有。有更大的段（如 `10.0.0.0/8` 指向云企业网）也行，`/24` 更精确会优先，但记下来 | 有完全相同的 `10.88.2.0/24`：停下 |
| PolarDB 有没有开 SSL（Q7） | PolarDB 控制台 → 集群 `pc-0xir7cuuq82lulka1` → 配置与管理 → 安全管理 → SSL（以控制台为准） | 记下开没开 | 没开用 `sslmode=disable`，开了用 `require`（A1） |

**P8 不做**：生产安全组 `sg-0xi0ke0c0loewq7o8hcm` 出方向 12-01 已核实全放行。

### N2 建 VPC 对等连接（必做 **[P1]**，VPC 控制台）

- **在哪**：专有网络 VPC 控制台 → 左侧「VPC 对等连接」→ 创建对等连接（地域选 美国（弗吉尼亚））。

| 输入框 | 填 |
|---|---|
| 名称 | `prod-to-vendor-iso` |
| 发起端 VPC | `vpc-0xi6wcu1km5p29pqn8hrg`（生产） |
| 接收端账号类型 | 同账号 |
| 接收端地域 | 美国（弗吉尼亚）us-east-1 |
| 接收端 VPC | `vpc-0xijftdgk8g1m6sw7tcan`（隔离区） |
| 页面上如有「自动添加路由 / 为两端配置路由」之类选项 | **不要勾**：它会按整个 VPC 网段加路由。路由在 N3、N4 手动只加两条小网段 |

- **怎么确认**：列表里状态「已激活」。同账号一般创建即激活；显示「待接收」就点「接收」。记下对等连接 ID（`pcc-` 开头）。
- **做错了怎么回滚**：先删 N3、N4 的路由，再在列表里删除对等连接。

### N3 生产路由表加去 PG 段的路由（必做 **[P2]**，VPC 控制台）

- **在哪**：VPC 控制台 → 路由表 → 点 `vtb-0xief1kcjqzpq1ga6u9ri` → 路由条目列表 → 自定义路由条目 → 添加路由条目。

| 输入框 | 填 |
|---|---|
| 名称 | `to-vendor-iso-pg` |
| 目标网段 | IPv4 `10.88.2.0/24`（**只加这一条**，不加 `10.88.0.0/16`） |
| 下一跳类型 | VPC 对等连接 |
| 下一跳 | N2 的 `prod-to-vendor-iso` |

- **怎么确认**：条目状态「可用」；表里只有这一条指向对等连接。
- **为什么只加 /24**：New API 的 Pod 在 1a（10.88.1.0/24），生产没有去 1a 的路由，就主动连不到 Pod。
- **回滚**：在条目行点「删除」。用 CLI 删时见第 13 节「删路由条目报参数错误」。

### N4 隔离区路由表加回程路由（必做，VPC 控制台）

- **在哪**：路由表 `vtb-0xib1u5br24ge7s0e58xt` → 自定义路由条目 → 添加路由条目。

| 输入框 | 填 |
|---|---|
| 名称 | `to-prod-b-gateway` |
| 目标网段 | `172.19.144.0/20`（**只加这一条**，不加 `172.16.0.0/12`） |
| 下一跳类型 / 下一跳 | VPC 对等连接 / `prod-to-vendor-iso` |

- **怎么确认**：状态「可用」。
- **回滚**：删除这条路由条目。

### N5 PG 白名单加网关交换机（必做 **[P3]**，PolarDB 控制台）

- **在哪**：PolarDB 控制台（地域 美国（弗吉尼亚））→ 集群列表 → `pc-0xir7cuuq82lulka1` → 配置与管理 → 集群白名单 → 新增 IP 白名单分组（以控制台为准）。**不改**原来放 `10.88.0.0/16` 的分组。

| 输入框 | 填 |
|---|---|
| 分组名称 | `gateway_prod_b` |
| 白名单内 IP 地址 | `172.19.144.0/20` |

- **怎么确认**：白名单列表里两个分组：`10.88.0.0/16`、`172.19.144.0/20`。
- **回滚**：删除 `gateway_prod_b` 分组。

### N6 PG 账号与库（必做，PolarDB 控制台）

- **在哪**：同一集群 → 配置与管理 → 账号管理 / 数据库管理（以控制台为准）。

1. 账号管理 → 创建账号，每个账号：

| 输入框 | `newapi_app` | `gateway_pool` | `pg_probe`（只在做 N7 时建） |
|---|---|---|---|
| 账号类型 | 普通账号 | 普通账号 | 普通账号 |
| 密码 / 确认密码 | `pbcopy < "$S/pw_newapi_app"` 后粘贴两次 | `pbcopy < "$S/pw_gateway_pool"` | `pbcopy < "$S/pw_pg_probe"` |
| 备注 | New API | 网关只读+key_stats | 连通探针，验完删 |

   每建完一个 `pbcopy < /dev/null`。

2. 数据库管理 → 新建数据库：

| 输入框 | `newapi` | `probe`（只在做 N7 时建） |
|---|---|---|
| 数据库名 | `newapi` | `probe` |
| 数据库 Owner | `newapi_app` | `pg_probe` |
| 字符集 | UTF8 | UTF8 |
| 其他（Collate、Ctype 等） | 默认 | 默认 |

- **怎么确认**：账号列表里有这几个普通账号；数据库列表 `newapi` 的 owner 是 `newapi_app`。库内权限收紧在 A4 做。
- **两个容易点错的地方（12-02 美东实测）**：
  - 账号类型**不要**选高权限账号：`newapi_app` 是 New API 日常连库用的，Pod 被攻破时高权限账号能读写整个集群的所有库、改别的账号。
  - 库 Owner **不要**填高权限账号（如 `newapi_admin`）：New API 启动迁移建的表归 owner，A4 的 01–03 要以 owner 身份收紧权限、建行级策略；owner 是别的账号时，`newapi_app` 建的表和 01–03 的授权对不上。填错了就删库按上表重建（库还空的时候代价最小）。
  - 你手上有高权限账号的密码不能替代这条：高权限账号只留给你在控制台救急，不进任何 Pod 的 `SQL_DSN`。
- **常见报错**：`InvalidAccountPassword.Malformed` → 密码不满足复杂度（见第 13 节）；集群刚建好时报 NotFound → 等 1–2 分钟再试。
- **回滚**：删库 `probe`、`newapi`，再删账号（删 `newapi` 前先把 New API 缩到 0）。

### N7 探针：生产交换机读写隔离区 PG（可选 **[P4]**，T1）

- **不做的后果**：今晚没有生产侧的连通证据，要等网关接入时才知道 N2–N5 对不对。美西已用同样拓扑验过，所以是可选；**建议仍跑一次 10 分钟**，十几分钟换一个确定结论。
- **依赖**：N2–N6 做完（含 `pg_probe` 账号和 `probe` 库）。

```bash
# T1 生产终端
PROD_CTX=<PROD_CONTEXT>; kp() { kubectl --context "$PROD_CTX" "$@"; }
kubectl config get-contexts "$PROD_CTX"      # 看 CLUSTER 列：应是 tipsy-chat-ask（cdabe95251a0843e983951d48046d1b21）的那一项
kp get ns | head -20                         # 应能看到网关所在的命名空间；看不到就是连错了集群，停下
kp apply -f "$M/probe/00-namespace.yaml"
kp -n vendor-iso-test create secret generic pg-probe \
  --from-literal=PGHOST="$H" --from-literal=PGUSER=pg_probe --from-literal=PGDATABASE=probe \
  --from-file=PGPASSWORD="$S/pw_pg_probe"
kp apply -f "$M/probe/pg-rw-job.yaml"
kp -n vendor-iso-test logs -f job/pg-rw-probe
```

主机名、账号名、库名不是密钥，可以 `--from-literal`；密码只用 `--from-file`。

- **期望**：每秒一行 `<时间> ok <耗时>ms`；10 分钟后最后两行 `汇总 总次数=… 失败次数=0 …` 和 `结论 全部成功`。把这两行贴进上线记录。
- **N7 跑的时候做 N8**：加完规则后探针仍然全是 ok。
- **失败时**（日志只有分类，不打印报错原文）：

| 分类 | 先查 |
|---|---|
| `timeout` / `no_route` | N3、N4 路由；对等连接状态 |
| `dns` | 把 `PGHOST` 换成 `10.88.2.135` 重跑（`kp -n vendor-iso-test delete job pg-rw-probe; kp -n vendor-iso-test delete secret pg-probe`，再建一遍） |
| `auth` | N5 白名单；`pg_probe` 密码 |
| `refused` | 地址、端口 |
| `missing_object` / `other` | `probe` 库 owner 是不是 `pg_probe` |
| Pod 一直 `ImagePullBackOff` | 生产集群拉不到 Docker Hub（Q10）：把 Job 的 `image` 换成 C5 转存的 `lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com/vendor-iso/postgres@<PSQL_DIGEST>` |

- **回滚**：`kp delete ns vendor-iso-test`。

### N8 隔离区集群安全组出方向拒绝生产网段（必做，ECS 控制台；等 C1）

- **在哪**：容器服务 ACK 控制台 → 集群 `vendor-iso` → 集群信息 → 基本信息，找集群安全组 ID → 云服务器 ECS 控制台 → 网络与安全 → 安全组 → 该安全组 → 管理规则 → 出方向 → 手动添加。

| 输入框 | 填 |
|---|---|
| 授权策略 | 拒绝 |
| 优先级 | 1 |
| 协议类型 | 全部 |
| 端口范围 | 全部（-1/-1，以控制台为准） |
| 授权对象 / 目的 | `172.16.0.0/12` |
| 描述 | `vendor-iso 不主动访问生产` |

- **为什么不影响网关**：安全组有状态，生产侧主动发起的连接回包不受出方向规则约束；PolarDB 不在这个安全组里。
- **怎么确认**：规则排在放行规则前面；N7 探针前后都是 ok（做了 N7 的话）；A9 最后一条到生产不通。
- **回滚**：删除这条规则。

### N9 探针收尾（做了 N7 就必做，T1）

```bash
kp delete ns vendor-iso-test
wipe "$S/pw_pg_probe"
```
然后在 PolarDB 控制台删库 `probe`、删账号 `pg_probe`。

- **怎么确认**：`kp get ns vendor-iso-test` 返回 NotFound；控制台里库和账号都没了。

---

## 7. 阶段 1 · 线 2：集群与镜像

### C1 建隔离区 ACK Serverless 集群（必做，ACK 控制台；最先点）

- **在哪**：容器服务 Kubernetes 版 ACK 控制台 → 集群列表 → 创建集群 → ACK Serverless 集群（以控制台为准）。

| 输入框 | 填 |
|---|---|
| 集群名称 | `vendor-iso` |
| 集群规格 | **Pro 版**（网络策略只支持 Pro） |
| 地域 | 美国（弗吉尼亚）us-east-1 |
| Kubernetes 版本 | 只能选控制台列出的版本（美西 12-01 时列的是 1.37.2 / 1.36.6 / 1.35.10），选列表里最新的 |
| 专有网络 | `vpc-0xijftdgk8g1m6sw7tcan` |
| 虚拟交换机 | `vsw-0xi2pijvf6nh70kzi2quj`（1a）、`vsw-0xiukojlyuy67v3anlleg`（1b） |
| 配置 SNAT | **取消勾选**（勾了会自动建 NAT 网关，隔离区就能出网了） |
| API Server 访问 | 勾选「使用 EIP 暴露 API Server」 |
| 安全组 | 自动创建**普通**安全组（N8 要加拒绝规则；企业级安全组只支持放行） |
| Service CIDR | `192.168.0.0/20` |
| 时区 / 资源组 | 默认 |
| 集群删除保护 | 勾选 |
| 组件：Ingress | 选 ALB Ingress；如果问要不要新建 ALB 实例，选不新建（CF4 用 AlbConfig 建） |
| 组件：网络策略 | 创建页有 Poseidon 就勾，并勾「为 ACS/ECI 实例启用 NetworkPolicy」；没有就建完在 运维管理 → 组件管理 → 网络 里装 Poseidon（以控制台为准） |
| 组件：日志、监控、Nginx Ingress | 不装 |

- **等待**：创建 15–25 分钟（预估）。**这段时间做线 1 和 C2–C5。**
- **建完立刻做**：
  1. API Server 白名单只放 `<OPS_EGRESS_IP>/32`：集群信息 → 基本信息，在 API Server 公网端点处找访问控制设置（以控制台为准）。
  2. 取 kubeconfig：集群信息 → 连接信息 → 公网访问 → 复制。本机：
     ```bash
     mkdir -p ~/.kube; umask 077; pbpaste > ~/.kube/vendor-iso.kubeconfig; pbcopy < /dev/null; chmod 600 ~/.kube/vendor-iso.kubeconfig
     ```
  3. T2：`export KUBECONFIG=~/.kube/vendor-iso.kubeconfig`，打防呆标记（A2、C6 靠它确认连的是隔离区）：
     ```bash
     kubectl create configmap vendor-iso-cluster-marker -n kube-public --from-literal=cluster=vendor-iso
     ```

| 怎么确认做对了 | 期望 |
|---|---|
| `kubectl get ns` | 能返回 |
| 换一个不在白名单的网络连 API Server | 连不上 |
| VPC 控制台 NAT 网关列表（按隔离区 VPC 过滤） | 仍为空 |
| 组件管理 | Poseidon、ALB Ingress Controller「运行中」 |
| 集群安全组类型 | 普通安全组 |

- **装不上 Poseidon**：C6 跳过 `40-networkpolicy.yaml`，改用 RUNBOOK 附录 B 的 ECI 专用安全组。
- **回滚**：先关删除保护，再删除集群（勾选一并删除它创建的资源），然后核对 NAT 网关列表为空。

### C2 美东 ACR 命名空间与仓库（必做 **[P5]**，ACR 控制台）

- **在哪**：容器镜像服务 ACR 控制台 → 顶部地域选 美国（弗吉尼亚）→ 实例列表 → 企业版 `lightspeed`。**先核对实例 ID 是 `cri-osnpqvv6y9x9qrqw`**（香港的同名实例不用）。

1. 仓库管理 → 命名空间 → 创建命名空间：名称 `vendor-iso`；自动创建仓库 关；默认仓库类型 私有。
2. 仓库管理 → 镜像仓库 → 创建镜像仓库，建两个：

| 输入框 | 第一个 | 第二个 |
|---|---|---|
| 命名空间 | `vendor-iso` | `vendor-iso` |
| 仓库名称 | `new-api` | `postgres` |
| 仓库类型 | 私有 | 私有 |
| 摘要 | 供应商隔离区 New API | 隔离区 psql 运维镜像 |
| 代码源 | 本地仓库 | 本地仓库 |

- **怎么确认**：命名空间 `vendor-iso` 下两个空仓库。
- **回滚**：删两个仓库，再删命名空间。

### C3 ACR 加隔离区 VPC 访问（必做 **[P6]**，ACR 控制台）

- **在哪**：实例 `cri-osnpqvv6y9x9qrqw` → 仓库管理 → 访问控制 → 专有网络 → 添加专有网络。

| 输入框 | 填 |
|---|---|
| 专有网络 | `vpc-0xijftdgk8g1m6sw7tcan` |
| 交换机 | **1a** `vsw-0xi2pijvf6nh70kzi2quj`（不放 1b：生产路由表指向 1b） |
| 自动创建 PrivateZone 解析（如有此选项） | 勾选；要开通云解析 PrivateZone 就按提示开通 |

- 访问控制有配额，配额为 0 时先在配额中心申请。
- **怎么确认**：该 VPC 状态从「创建中」变「已生效」（几分钟）；记下页面上的 VPC 域名，应为 `lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com`。**不一致就以页面为准，替换下文所有这个域名**。真能不能拉在 C6 验。
- **回滚**：访问控制里删除该 VPC。

### C4 构建并推送 New API 镜像（必做 **[P5]**，视情况 **[P7]**，构建机）

1. **ACR 公网白名单（P7，视情况）**：实例 → 仓库管理 → 访问控制 → 公网。访问入口已开、白名单没有你的出口 IP 时：添加公网白名单 → `<OPS_EGRESS_IP>/32`，描述 `vendor-iso 构建，推完删`。访问入口原本关着：开它是更大的变更，推完关回去。
2. **取源码并做三项检查**（从 **main** 构建：PR #1–#4 都已合入；12-02 main 头 `6eceb5ec3` 三项都已通过。**不要用 `feat/vendor-isolation`**：它停在 `dd8a29fac`，缺 PR #4 的列名改名、`removed`、禁改凭证）：

```bash
SRC=~/build/new-api-vendor-iso
git -C ~/github/new-api fetch origin main
git -C ~/github/new-api worktree add --detach "$SRC" origin/main
REV=$(git -C "$SRC" rev-parse --short=12 HEAD); echo "构建提交 $REV"          # 记进上线记录
git -C "$SRC" grep -l POOL_KEY_FINGERPRINT_KEY -- '*.go' | head -3             # 检查 1：期望有输出
git -C "$SRC" grep -n -e ChannelTypeVertexAi -e ChannelTypeAnthropic -- controller/supplier_channel.go controller/pool_admin.go   # 检查 2：期望有输出
git -C "$SRC" grep -c -e declared_rpm -e credential_immutable -- controller/supplier_channel.go model/channel.go   # 检查 3：两个文件都有计数（PR #4）
git -C "$SRC" diff --stat 6eceb5ec3 -- docs/vendor-pool-pg-contract.md        # 相对本手册核对时的提交；有改动就读一遍第 4.1、5–7 节
```

| 检查 | 没通过意味着 | 怎么办 |
|---|---|---|
| 1 `POOL_KEY_FINGERPRINT_KEY` | 这个提交还没有凭证去重（`dd8a29fac` 起已有，而且没配这个键就建不了号池 key） | 不该出现；出现说明取错了提交，停下核对 |
| 2 41 / 14 的 cloud_type | 号商上 Vertex、Anthropic 的 key 会被拒（`dd8a29fac` 起已支持 gcp / anthropic） | 不该出现；出现说明取错了提交，停下核对 |
| 3 PR #4 对齐网关 | 列名还是 `rpm_limit` / `tpm_start`，`sql/03` 的授权和 `sql/90` 会报错，网关读不到 `declared_rpm` | 取的不是 main，停下核对 |
| 契约有改动 | `sql/02`、`sql/03`、`sql/90` 和 A5–A8 的接口可能要跟着改（Q4） | 对比契约第 5–7 节，一致再上 |

3. **构建推送**：

```bash
REG=lightspeed-registry.us-east-1.cr.aliyuncs.com
docker login "$REG"        # 交互输入：用户名是 ACR「访问凭证」页显示的登录名，密码是固定密码。不要用 -p
docker buildx build --platform linux/amd64 -t "$REG/vendor-iso/new-api:$REV" \
  --metadata-file ~/vendor-iso-build.json --push "$SRC"
python3 -c 'import json,os; print(json.load(open(os.path.expanduser("~/vendor-iso-build.json")))["containerimage.digest"])'
```

- 最后输出的 `sha256:…` 就是 `<NEWAPI_DIGEST>`，记进上线记录。
- **`go mod download` 报 `proxy.golang.org … EOF`**（本机 12-01 实测遇到）：只在临时副本里加国内代理再构建（模块内容由 `go.sum` 校验，产物不变；这个改动不提交，上线记录里写一句）：
  ```bash
  sed -i '' 's#^ENV GO111MODULE=on CGO_ENABLED=0 GOWORK=off#& GOPROXY=https://goproxy.cn,direct#' "$SRC/Dockerfile"   # Linux 去掉 ''
  ```
- **Apple 芯片 Mac 上很慢**：Dockerfile 前两个阶段没写 `--platform=$BUILDPLATFORM`，整个构建走模拟。有 amd64 Linux 机器就在那上面跑同样的命令。

| 怎么确认 | 期望 |
|---|---|
| `docker buildx imagetools inspect "$REG/vendor-iso/new-api:$REV"` | `Platform: linux/amd64`，Digest 和上面一致 |
| ACR 控制台 → 仓库 `new-api` → 镜像版本 | 有这个 tag |

- **回滚**：删该 tag。P7 加的 IP 推完删。用完 `git -C ~/github/new-api worktree remove "$SRC"`。

### C5 转存 psql 运维镜像（必做 **[P5]**，构建机）

隔离区出不了网，psql Pod 的镜像也要放进 ACR。

**推荐：云效流水线 5434937「【发布】美东 new-api 供应商平台 构建镜像」的 `psql` 任务**（tipsy-pipelines PR #127 起；和构建 New API 镜像的任务并行跑）。它 `FROM` 下面同一个 digest，推 `vendor-iso/postgres:16-alpine-${BUILD_NUMBER}`；digest 在任务日志最后的 push 输出里，即 `<PSQL_DIGEST>`。12-02 美东实跑：约 100 秒完成，得到 `sha256:6646cc134537955ea5dcd0ac6bd4847b6829d088da1e2421ae914214517a9e2b`。

本机能连 ACR 公网时也可以手工转存：

```bash
SRC_IMG=postgres@sha256:f2f98726820d0342055351c6e9d36e705f5bfffb3dd53ff556325114b08afb6d   # postgres:16-alpine，12-01 本机实拉
docker pull --platform linux/amd64 "$SRC_IMG"
docker tag "$SRC_IMG" "$REG/vendor-iso/postgres:16-alpine"
docker push "$REG/vendor-iso/postgres:16-alpine"     # 最后一行 digest: sha256:… 就是 <PSQL_DIGEST>
```

- 推上去的是单架构镜像，digest 和上游索引不同，属正常。
- ACR 仓库开了「标签不可变」：同一个 tag 不能推第二次，重推要换 tag（流水线按构建号自动换）。
- **回滚**：删该 tag。

### C6 集群就绪（必做，T2）

依赖：C1、C3、C5、N6。

```bash
export KUBECONFIG=~/.kube/vendor-iso.kubeconfig
PSQL_IMAGE='lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com/vendor-iso/postgres@<PSQL_DIGEST>'   # 换成 C5 的 digest
ok=1
[ "$(kubectl get cm vendor-iso-cluster-marker -n kube-public -o jsonpath='{.data.cluster}')" = vendor-iso ] || { echo '不是隔离区集群'; ok=0; }
case "$PSQL_IMAGE" in *'<'*) echo 'PSQL_IMAGE 占位没替换'; ok=0;; esac
[ "$ok" = 1 ] && kubectl apply -f "$M/k8s/00-namespace.yaml" \
  && kubectl apply -f "$M/k8s/40-networkpolicy.yaml" \
  && sed 's#[$]{psql_image}#'"$PSQL_IMAGE"'#' "$M/k8s/90-psql-pod.yaml" | kubectl apply -f -   # [$]：macOS 的 sed 认不出 \${，12-07 渲染出的 Pod 镜像名是字面的 ${psql_image}
# 装不上 Poseidon 时：去掉 40-networkpolicy.yaml 那一行，改用 RUNBOOK 附录 B
kubectl -n vendor-platform wait pod/vendor-psql --for=condition=Ready --timeout=300s
kubectl -n vendor-platform exec vendor-psql -- pg_isready -h "$H" -p 5432
kubectl -n vendor-platform get pod vendor-psql -o wide       # IP 应在 10.88.1.0/24
```

| 怎么确认 | 期望 | 说明 |
|---|---|---|
| `kubectl -n vendor-platform get networkpolicy` | 3 条 | |
| psql Pod | Ready | 经 VPC 拉到了 ACR 镜像 |
| `pg_isready` | `accepting connections` | 网络策略放行了 PG，PG 白名单放行了 10.88.1.0/24 |

- **拉不到镜像**（`kubectl -n vendor-platform describe pod vendor-psql` 看事件）：
  - 超时、解析失败：C3 没生效，或 PrivateZone 没关联隔离区 VPC。
  - 401 / 403 / unauthorized：ECI 免密没生效（Q9）。改用拉取 Secret（密码交互输入，不进命令行）：
    ```bash
    umask 077; d=$(mktemp -d ~/vendor-iso-acr.XXXXXX)
    python3 - "$d/dockerconfig.json" <<'EOF'
    import base64, getpass, json, sys
    srv = 'lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com'
    user = input('ACR 登录名: ').strip(); pw = getpass.getpass('ACR 固定密码: ')
    auth = base64.b64encode(f'{user}:{pw}'.encode()).decode()
    open(sys.argv[1], 'w').write(json.dumps({'auths': {srv: {'auth': auth}}}))
    EOF
    kubectl -n vendor-platform create secret generic vendor-acr-pull \
      --type=kubernetes.io/dockerconfigjson --from-file=.dockerconfigjson="$d/dockerconfig.json"
    wipe "$d"/*; rmdir "$d"
    kubectl -n vendor-platform patch serviceaccount default -p '{"imagePullSecrets":[{"name":"vendor-acr-pull"}]}'
    kubectl -n vendor-platform delete pod vendor-psql   # 然后重跑上面的 apply
    ```
- psql Pod 留给 A4、A5、V2 用，第 11 节做完再删。
- **回滚**：`kubectl -n vendor-platform delete pod vendor-psql`；整体放弃时 `kubectl delete ns vendor-platform`。

---

## 8. 阶段 2：应用（还不开公网）

### A1 建 Secret `vendor-newapi`（必做，T2）

依赖：K1、N6、C6。5 个键：`SESSION_SECRET`、`CRYPTO_SECRET`、`SQL_DSN`、`POOL_KEY_ENCRYPTION_KEY`、`POOL_KEY_FINGERPRINT_KEY`。

```bash
umask 077
SSLMODE=disable     # N1 / Q7：PolarDB 开了 SSL 就改成 require
# 去掉文件末尾换行，并对密码做 URL 编码（密码文件是手工粘贴替换过的、或含 - _ 以外的特殊字符时必须这样做）
PW_FILE="$S/pw_newapi_app" H="$H" SSLMODE="$SSLMODE" python3 -c '
import os, urllib.parse
pw = open(os.environ["PW_FILE"]).read().strip()
print("postgres://newapi_app:%s@%s:5432/newapi?sslmode=%s" % (urllib.parse.quote(pw, safe=""), os.environ["H"], os.environ["SSLMODE"]), end="")' > "$S/SQL_DSN"
kubectl -n vendor-platform create secret generic vendor-newapi \
  --from-file=SESSION_SECRET="$S/SESSION_SECRET" \
  --from-file=CRYPTO_SECRET="$S/CRYPTO_SECRET" \
  --from-file=SQL_DSN="$S/SQL_DSN" \
  --from-file=POOL_KEY_ENCRYPTION_KEY="$S/POOL_KEY_ENCRYPTION_KEY" \
  --from-file=POOL_KEY_FINGERPRINT_KEY="$S/POOL_KEY_FINGERPRINT_KEY"
wipe "$S/SQL_DSN"
```

密码只从文件读进 Python 进程，不出现在进程列表。**12-02 美东实测踩过的坑**：手工替换过的密码文件末尾带换行（`pbpaste > 文件` 或编辑器保存都会带），原样拼进 DSN 会让 New API 报 `password authentication failed`；密码里有 `@ : / ? # %` 等字符时不编码会把 URL 拆错。上面的写法两种都处理了。改了密码要重建 `SQL_DSN` 后 `kubectl -n vendor-platform rollout restart deploy/vendor-newapi`，`rollout status` 成功后再 `rollout restart deploy/vendor-newapi-slave`。

- **怎么确认**：`kubectl -n vendor-platform describe secret vendor-newapi` 只显示键名和字节数：`SESSION_SECRET` 64、`CRYPTO_SECRET` 64、`POOL_KEY_ENCRYPTION_KEY` 44、`POOL_KEY_FINGERPRINT_KEY` 44、`SQL_DSN` 非 0。**不要**用 `get secret -o yaml` 看值。
- **回滚**：`kubectl -n vendor-platform delete secret vendor-newapi`（重建前要重新生成 `$S/SQL_DSN`）。

### A2 部署 New API，先不建入口（必做，T2）

依赖：A1、C4。

```bash
IMAGE='lightspeed-registry-vpc.us-east-1.cr.aliyuncs.com/vendor-iso/new-api@<NEWAPI_DIGEST>'   # 换成 C4 的 digest
VENDOR_DOMAIN=vendor.newapi2.com          # 12-03 定的正式域名（12-02 曾定测试域名 vendor-test.fantacy.live）
LEGACY_VENDOR_DOMAIN=vendor-test.fantacy.live   # 并存期旧域名；下线后删掉这行，下一行只留主域名（CF9）
SESSION_TRUSTED_URLS="https://$VENDOR_DOMAIN,https://$LEGACY_VENDOR_DOMAIN"   # Ingress 上每个域名都要在里面（CF9）
mkdir -p ~/vendor-iso-render; RD=~/vendor-iso-render/10-deployment.yaml
sed -e "s#\${image}#$IMAGE#g" -e "s#\${session_trusted_urls}#$SESSION_TRUSTED_URLS#g" "$M/k8s/10-deployment.yaml" > "$RD"
ok=1
case ",$SESSION_TRUSTED_URLS," in *",https://$VENDOR_DOMAIN,"*) ;; *) echo '可信来源里没有主域名'; ok=0;; esac
[ "$(kubectl get cm vendor-iso-cluster-marker -n kube-public -o jsonpath='{.data.cluster}')" = vendor-iso ] || { echo '不是隔离区集群'; ok=0; }
case "$IMAGE" in *@sha256:*) ;; *) echo '镜像要按 digest 引用'; ok=0;; esac
grep -v '^[[:space:]]*#' "$RD" | grep -nE '[$][{]|<' && { echo '还有没替换的占位'; ok=0; }
[ "$ok" = 1 ] && kubectl apply -f "$RD" -f "$M/k8s/20-service.yaml" \
  && kubectl -n vendor-platform rollout status deploy/vendor-newapi --timeout=600s
```

主实例 `rollout status` 成功（迁移已跑完）之后，同一个终端接着部署从实例。镜像和可信来源必须和主实例相同，检查照抄：

```bash
RS=~/vendor-iso-render/11-deployment-slave.yaml
sed -e "s#\${image}#$IMAGE#g" -e "s#\${session_trusted_urls}#$SESSION_TRUSTED_URLS#g" "$M/k8s/11-deployment-slave.yaml" > "$RS"
ok=1
[ "$(kubectl get cm vendor-iso-cluster-marker -n kube-public -o jsonpath='{.data.cluster}')" = vendor-iso ] || { echo '不是隔离区集群'; ok=0; }
case "$IMAGE" in *@sha256:*) ;; *) echo '镜像要按 digest 引用'; ok=0;; esac
grep -v '^[[:space:]]*#' "$RS" | grep -nE '[$][{]|<' && { echo '还有没替换的占位'; ok=0; }
[ "$ok" = 1 ] && kubectl apply -f "$RS" \
  && kubectl -n vendor-platform rollout status deploy/vendor-newapi-slave --timeout=600s
```

以后每次发版都是这个顺序：先主实例（上面第一段），`rollout status` 成功后再从实例（第二段）。

- **从单实例切到双实例（只做一次）**：线上已经跑着单实例时，第一次反过来，**先从后主**：先用线上主实例正在跑的同一个 digest 渲染并 apply `11-deployment-slave.yaml`，等 `rollout status` 成功、从实例进了 ALB 后端，再 apply 新的 `10-deployment.yaml`。新版主实例的 Pod 模板多了 `node-role: master` 标签，apply 会触发一次 Recreate；先有从实例，这一次也不断。之后的发版再按「先主后从」。
- **流水线账号**：流水线用的 ServiceAccount `yunxiao-deployer` 的 Role 按名字授权（`resourceNames`）。双实例后要包含 `vendor-newapi-slave`，否则流水线能发主实例、发不了从实例。

Deployment 里和今晚决定有关的环境变量（其余见文件注释）：

| 变量 | 生效值 | 代码默认值 | 作用 |
|---|---|---|---|
| `VENDOR_ALLOWED_CHANNEL_TYPES` | `33,3,41,14`（AWS、Azure、GCP Vertex、Anthropic 原厂） | `33,3` | 号商能上的渠道类型；`TaskPlugin`、`Codex` 两类代码里永远禁止 |
| `SESSION_COOKIE_TRUSTED_URL` | `$SESSION_TRUSTED_URLS`（12-03 起应为 `https://vendor.newapi2.com,https://vendor-test.fantacy.live`） | 空（`SESSION_COOKIE_SECURE=true` 时必填） | 刷新令牌、退出时认的来源；少一个域名，从那个域名登录的号商续期和退出被拒，见 CF9 |
| `TRUSTED_PROXIES` | `10.88.0.0/16` + Cloudflare 15 个 IPv4 段 | 不设时信任回环和全部内网段 | 决定 New API 取到的客户端 IP，见 CF4 |
| `POOL_KEY_ENCRYPTION_KEY` / `POOL_KEY_FINGERPRINT_KEY` | 来自 Secret | 无 | 前者没配时拒绝写供应商 key |
| `CHANNEL_TEST_ENABLED` / `CHANNEL_UPSTREAM_MODEL_UPDATE_TASK_ENABLED` / `UPDATE_TASK` | `false` | `false` / `true` / `true` | 关掉会主动访问上游的后台任务 |
| `SQL_MAX_OPEN_CONNS` | `20` | `1000` | 连接池上限 |

- **为什么 1 主 1 从、主实例 Recreate**：只有 master 跑数据库迁移和定时任务，同一时刻只能有一个 master，主实例不能滚动发布；从实例（`NODE_TYPE=slave`）可以滚动，主实例重建的几十秒由它接流量，入口不断。主实例重建期间接流量的是旧版本的从实例，所以数据库迁移必须向后兼容（只加表、加列，不删、不改名）。详见 RUNBOOK 附录 A。
- **两个 Deployment 的 Pod 都带 `app=vendor-newapi`**：Service、网络策略、ALB 后端按这个标签选 Pod，两个实例自动都在里面。`kubectl logs/exec/port-forward deploy/vendor-newapi` 按主实例的 selector（只有 `app`）挑 Pod，可能挑到从实例；要看主实例用 `-l app=vendor-newapi,node-role=master`。

| 怎么确认 | 期望 |
|---|---|
| `kubectl -n vendor-platform get pod -l app=vendor-newapi -L node-role -o wide` | 两个 Pod 都 `1/1 Running`，`NODE-ROLE` 一个 `master` 一个 `slave`，IP 都在 `10.88.1.0/24` |
| `kubectl -n vendor-platform get endpoints vendor-newapi` | 两个 Pod 的 IP 都在 |
| `kubectl -n vendor-platform logs -l app=vendor-newapi,node-role=master --tail=-1 \| head -30` | 有 `using PostgreSQL as database`、`database migration started`；首次部署还有 `system is not initialized and no root user exists`；没有 `FATAL` |
| `kubectl -n vendor-platform logs -l app=vendor-newapi,node-role=slave --tail=-1 \| head -30` | 有 `using PostgreSQL as database`，**没有** `database migration started`；没有 `FATAL` |

- **起不来**：`describe pod` 看事件，对照第 13 节。
- **回滚**：两个都退，先从后主：`kubectl -n vendor-platform rollout undo deploy/vendor-newapi-slave`，成功后 `kubectl -n vendor-platform rollout undo deploy/vendor-newapi`。新版本做过的数据库迁移不回退（向后兼容，旧版本能跑）。首次部署失败就 `kubectl -n vendor-platform delete deploy/vendor-newapi-slave deploy/vendor-newapi svc/vendor-newapi`。

### A3 首次初始化：建 root、关注册（必做，T3 + T2；**CF4 之前必须做完**）

New API 首次启动后，谁先调 `/api/setup` 谁就是 root。入口一开，公网上任何人都可能抢先。

T3 保持转发：
```bash
export KUBECONFIG=~/.kube/vendor-iso.kubeconfig
kubectl -n vendor-platform port-forward deploy/vendor-newapi 13000:3000
```

T2：
```bash
B=http://127.0.0.1:13000; umask 077; d=$(mktemp -d ~/vendor-iso-init.XXXXXX)
curl -s $B/api/setup; echo        # 期望 "status":false,"root_init":false,"database_type":"postgres"

# 1) 建 root（用户名不超过 12 个字符，不叫 root）。先在密码库生成一个强密码
read -rs 'ROOT_PW?root 密码（从密码库粘贴）: '; echo; export ROOT_PW     # bash 用：read -rs -p '…' ROOT_PW; export ROOT_PW
python3 -c 'import json,os;p=os.environ["ROOT_PW"];print(json.dumps({"username":"vroot","password":p,"confirmPassword":p,"SelfUseModeEnabled":False,"DemoSiteEnabled":False}))' \
  | curl -s -X POST $B/api/setup -H 'Content-Type: application/json' --data-binary @-; echo

# 2) 登录拿管理令牌，写进只有自己能读的请求头文件
python3 -c 'import json,os;print(json.dumps({"username":"vroot","password":os.environ["ROOT_PW"]}))' \
  | curl -s -X POST $B/api/user/login -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print("Authorization: Bearer "+json.load(sys.stdin)["data"]["access_token"])' > "$d/root.hdr"

# 3) 关注册、关测活和自动禁用/启用、关绘图和异步任务、写站点地址
for kv in RegisterEnabled=false PasswordRegisterEnabled=false \
          monitor_setting.auto_test_channel_enabled=false \
          AutomaticDisableChannelEnabled=false AutomaticEnableChannelEnabled=false \
          DrawingEnabled=false TaskEnabled=false TaskPluginEnabled=false \
          ServerAddress=https://$VENDOR_DOMAIN; do
  printf '{"key":"%s","value":"%s"}' "${kv%%=*}" "${kv#*=}" \
    | curl -s -X PUT -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/option/; echo
done
```

| option 键 | 设为 | 代码默认值 | 作用 |
|---|---|---|---|
| `RegisterEnabled` / `PasswordRegisterEnabled` | false | true / true | 关注册 |
| `monitor_setting.auto_test_channel_enabled` | false | false | 关定时测试渠道（`CHANNEL_TEST_ENABLED=false` 另有强制覆盖） |
| `AutomaticDisableChannelEnabled` / `AutomaticEnableChannelEnabled` | false | false / false | 关自动禁用 / 启用 |
| `DrawingEnabled` / `TaskEnabled` / `TaskPluginEnabled` | false | true | 关绘图和异步任务 |
| `ServerAddress` | `https://<VENDOR_DOMAIN>` | 空 | 站点地址（占位域名时 CF1 再改） |

| 怎么确认 | 期望 |
|---|---|
| `curl -s $B/api/setup` | `"status":true` |
| `curl -s -H @"$d/root.hdr" $B/api/option/` | 上表各键是目标值 |
| `curl -s -X POST $B/api/user/register -H 'Content-Type: application/json' --data-binary '{"username":"probe1","password":"not-a-real-password"}'` | `New user registration has been disabled by administrator` |

- 这个终端（`$d/root.hdr`、`ROOT_PW`）留到 A6 用完。
- **回滚**：option 改回原值。要整个重来：缩容到 0 → PolarDB 控制台删库 `newapi` 重建（N6 第 2 项）→ 从 A2 重做。

### A4 SQL：收紧权限、建 key_stats、网关授权、核对（必做，T2）

依赖：A2（启动迁移已建好 `channels`、`suppliers`、`pool_model_map` 和内置供应商 `internal`）、C6 的 psql Pod。

**账号改名**（只在 12-01 夜之前已经在 PolarDB 建过 `gateway_ro` 账号时做；新建的直接建 `gateway_pool`）：网关账号改名 `gateway_pool`（PG 契约变更记录第 7 条）。PolarDB 控制台账号管理里没有改名：用高权限账号执行 `ALTER ROLE gateway_ro RENAME TO gateway_pool;`（已有授权跟着走；SCRAM 密码改名后仍有效，MD5 密码会被清空、要在控制台重设），或者删掉 `gateway_ro`、按 N6 新建 `gateway_pool`。之后照常跑下面的 01–03（可重复执行），03 会补新列授权。

```bash
for f in 01_db_hardening 02_key_stats 02b_group_stats 03_gateway_grants 90_verify 91_verify_as_gateway 92_gateway_rw_check; do
  kubectl -n vendor-platform cp "$M/sql/$f.sql" vendor-psql:/tmp/$f.sql
done
psql_as() {  # 用法：psql_as <账号> <sql 文件名>；密码在 psql 提示时粘贴（先 pbcopy < "$S/pw_<账号>"）
  kubectl -n vendor-platform exec -it vendor-psql -- psql "host=$H port=5432 dbname=newapi user=$1" -v ON_ERROR_STOP=1 -f /tmp/$2.sql
}
pbcopy < "$S/pw_newapi_app"
psql_as newapi_app 01_db_hardening
psql_as newapi_app 02_key_stats
psql_as newapi_app 02b_group_stats
psql_as newapi_app 03_gateway_grants
psql_as newapi_app 90_verify
pbcopy < "$S/pw_gateway_pool"
psql_as gateway_pool 91_verify_as_gateway
pbcopy < /dev/null
```

| 文件 | 以谁 | 做什么 | 期望输出 |
|---|---|---|---|
| `01_db_hardening` | `newapi_app` | 收回 PUBLIC 默认权限，给 `gateway_pool` 连接和 schema 用法 | `REVOKE` / `GRANT` |
| `02_key_stats` | `newapi_app` | 建 key_stats（契约第 5 节原文）；表已存在时补 12-01 新加的四列 | `CREATE TABLE`、四条 `ALTER TABLE`（首次建表时这四条有「already exists, skipping」NOTICE，正常） |
| `02b_group_stats` | `newapi_app` | 建 group_stats（契约第 5.1 节原文，12-02 配额组）；必须在 03 之前，03 授权这张表 | `CREATE TABLE`（已存在时「already exists, skipping」NOTICE，正常） |
| `03_gateway_grants` | `newapi_app` | 12-02 晚起：public 下全部表 SELECT / INSERT / UPDATE / DELETE、全部序列 USAGE / SELECT / UPDATE，`ALTER DEFAULT PRIVILEGES` 让以后建的表和序列自动带同样授权（所以必须以建表的 `newapi_app` 跑）；行级策略 `FOR ALL`，只看、只改非候补的供应商渠道（`supplier_id > 0 AND pool_standby = false`）。不给 TRUNCATE 和 schema CREATE。跑过旧版 03 的库直接重跑，旧的列级授权留着无害 | `GRANT` / `ALTER DEFAULT PRIVILEGES` / `ALTER TABLE` / `DROP POLICY`（首次有 NOTICE 正常）/ `CREATE POLICY` |
| `90_verify` | `newapi_app` | 16 项核对（含旧列 `rpm_limit` / `tpm_start` 已改名、key_stats 四个新列、`pool_model_map` 三列唯一、配额组的表 owner；12-02 晚起网关授权按「全部表读写、无 TRUNCATE、无 schema CREATE、默认权限已设、策略 `FOR ALL`」核对） | 每行 `expected` = `actual` |
| `91_verify_as_gateway` | `gateway_pool` | 网关视角看不到平台渠道；读得到 quota_groups、quota_group_limits、group_stats | `platform_rows_visible_expect_0` = 0；后四条计数语句不报错（空表为 0） |

- 01 报 `must be owner of schema public`：用 PolarDB 高权限账号执行 01 里 schema 那两行。
- **回滚**：重新收紧到 12-02 晚之前：以 `newapi_app` 执行 `REVOKE ALL ON ALL TABLES IN SCHEMA public FROM gateway_pool; REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM gateway_pool; ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM gateway_pool; ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM gateway_pool;`，再按 git 历史里的旧版 03 重授（`git show ee8b35699:deploy/vendor-iso/sql/03_gateway_grants.sql`，它会把策略换回 `FOR SELECT`）。整个撤销网关授权：上面四句之后再 `DROP POLICY gateway_supplier_rows ON channels; ALTER TABLE channels DISABLE ROW LEVEL SECURITY;`；不要 key_stats 了再 `DROP TABLE key_stats;`（group_stats 同理）。

### A5 我方自己的 key，归 `internal`（可选，T2）

- **不做的后果**：今晚号池里只有号商的 key；V2 要等号商上了 key 才看得到 `rows_visible > 0`。
- 管理员调 `POST /api/channel/` 时 `channel.supplier_id` **不填**就归 `internal`：key 以 `enc:v1:` 密文入库，New API 不转发、不测试。**不要填 `supplier_id: 0`**，那是原版平台渠道，New API 会自己用它转发。
- key 是密钥：先写进 600 文件（从密码库复制后 `pbpaste > "$S/internal_key_1"; pbcopy < /dev/null`），脚本按路径读。

```bash
KEYFILE="$S/internal_key_1" python3 -c '
import json, os
key = open(os.environ["KEYFILE"]).read().strip()
# AWS（type 33）：key 为 "apikey|region"（aws_key_type=api_key）或 "ak|sk|region"（aws_key_type=ak_sk）
# AWS 走 Bedrock Mantle 时 settings 再加 "aws_api_type": "mantle"（默认 invoke_model）
# Azure（type 3）：key 为 API key，settings 改 {"azure_resource": "<资源名>", "api_version": "<可空>"}
# Vertex（41）、Anthropic（14）：key 格式和 settings 以 PR #2 构建提交的契约为准（待确认）
print(json.dumps({"mode": "single", "channel": {"type": 33, "key": key, "name": "internal-aws-01",
                  "models": "<我们的模型名，逗号分隔>", "declared_tpm": 0,
                  "settings": json.dumps({"aws_key_type": "ak_sk"})}}))' \
  | curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/channel/; echo
wipe "$S/internal_key_1"
```

- **怎么确认**：返回 `"success":true`；再跑一次 `psql_as gateway_pool 91_verify_as_gateway`，`supplier_rows` 变成 1。
- **回滚**：`curl -s -X DELETE -H @"$d/root.hdr" $B/api/channel/<id>`（软删除，网关视为 removed）。

### A6 号商：供应商、模型映射、账号与绑定（必做，T2）

号商 = 普通用户 + 授权 `vendor_channel:manage` + `users.supplier_id` 绑定到一家非 `internal` 的供应商。没绑定或绑到 `internal` 的号商请求一律 403 `VENDOR_SUPPLIER_NOT_BOUND`。

```bash
# 1) 建供应商（code：小写字母数字和 _-，2–64 位；target_tpm 可以先填 0）
curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' \
  --data-binary '{"code":"vendor01","name":"<号商名>","target_tpm":0}' $B/api/pool/suppliers; echo
SUPPLIER_ID=<上一步返回的 data.id>

# 2) 建号商账号（普通用户 + vendor_channel:manage；用户名不超过 12 个字符）
read -rs 'VENDOR_PW?号商初始密码（线下单独交给号商）: '; echo; export VENDOR_PW
python3 -c '
import json, os
print(json.dumps({"username": "vendor01", "display_name": "<号商名>", "password": os.environ["VENDOR_PW"], "role": 1,
                  "admin_permissions": {"vendor_channel": {"manage": True}}}))' \
  | curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/user/; echo
VENDOR_UID=$(curl -s -H @"$d/root.hdr" "$B/api/user/search?keyword=vendor01" \
  | python3 -c 'import sys,json;d=json.load(sys.stdin)["data"];items=d["items"] if isinstance(d,dict) else d;print([u["id"] for u in items if u["username"]=="vendor01"][0])')
echo "号商用户 id $VENDOR_UID"

# 3) 绑定账号到供应商（只有 root 能做）
printf '{"user_id":%d,"supplier_id":%d}' "$VENDOR_UID" "$SUPPLIER_ID" \
  | curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/pool/supplier_users; echo

# 4) 模型映射（Q6）：每个「我们的模型名 × 云类型」一条
curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' \
  --data-binary '{"model":"<我们的模型名>","cloud_type":"aws","upstream_model":"<云上的模型或部署名>"}' $B/api/pool/model_map; echo
```

- **云类型取值**：`aws`（type 33）、`azure`（type 3）、`gcp`（type 41，Vertex）、`anthropic`（type 14，原厂），以 main 的契约第 5 节为准。
- **怎么确认**（号商令牌只存在本机文件里）：
  ```bash
  python3 -c 'import json,os;print(json.dumps({"username":"vendor01","password":os.environ["VENDOR_PW"]}))' \
    | curl -s -X POST $B/api/user/login -H 'Content-Type: application/json' --data-binary @- \
    | python3 -c 'import sys,json;print("Authorization: Bearer "+json.load(sys.stdin)["data"]["access_token"])' > "$d/v.hdr"
  curl -s -H @"$d/v.hdr" $B/api/supplier/summary; echo            # "success":true，keys 各项为 0
  curl -s -H @"$d/v.hdr" "$B/api/channel/?p=1&page_size=10"; echo # "total":0（看不到 A5 的我方 key）
  for p in /api/user/ /api/option/ /api/channel/test /api/pool/suppliers; do
    curl -s -o /dev/null -w "$p %{http_code}\n" -H @"$d/v.hdr" $B$p    # 都是 403
  done
  curl -s -H @"$d/root.hdr" $B/api/pool/model_map; echo           # 第 4 步的映射都在
  ```
- `$d`、`ROOT_PW`、`VENDOR_PW` 留到第 11 节验收用完再清：`unset ROOT_PW VENDOR_PW; wipe "$d"/*; rmdir "$d"`。
- **回滚**：禁用或删除 `vendor01`；解绑 `{"user_id":<id>,"supplier_id":0}` 再调第 3 步；停用这家 `PUT /api/pool/suppliers/<id>` 设 `"status":2`；删映射 `DELETE /api/pool/model_map/<id>`。

### A9 出网全禁验证（必做，T2；N8 之后）

控制台侧：隔离区 VPC 仍然没有 NAT 网关；隔离区路由表除了 N4 那条没有别的自定义路由；ECI 实例没有公网 IP；VPC 不在云企业网。

```bash
P=deploy/vendor-newapi; N=vendor-platform
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null https://www.aliyun.com; echo "公网域名 exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null http://1.1.1.1; echo "公网 IP exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null https://oss-us-east-1-internal.aliyuncs.com; echo "OSS 内网端点 exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null http://100.100.100.200/latest/meta-data/; echo "元数据服务 exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null http://172.19.144.1/; echo "生产 prod-b 段 exit=$?"'
```

- **期望**：5 条 exit 都非 0。
- **已知残留**：Pod 能经集群 DNS 解析公网域名，理论上有 DNS 隧道外传的可能；要堵需要云防火墙 DNS 防护或 PrivateZone 白名单，另行评估。

---

## 9. 阶段 3：入口与 Cloudflare（等域名；不阻塞阶段 1、2）

链路：号商 → Cloudflare（橙云代理、WAF、限速）→ 阿里云公网 ALB:443（只放 Cloudflare 回源段）→ Service → New API:3000。

### CF1 域名接入 Cloudflare；换正式域名（必做）

1. **域名所在 zone 已在 Cloudflare**（子域名挂在现有 zone 下）：跳过这一项，注意第 2 节 P9 的限制。
2. **新域名、新 zone**：Cloudflare 控制台 → Add a domain（添加站点）→ 输入主域 → 选套餐 → Cloudflare 给出两个 nameserver → 到域名注册商把 NS 改成这两个 → 等 zone 状态变 **Active**（几分钟到几小时）。
3. **A2 用的是占位域名时**，换成正式域名重新部署（先主后从，同 A2；主实例 Recreate 期间从实例接流量）：
   ```bash
   # T2（接着 A2 的终端，要有 $IMAGE、$RD、$RS；新终端就按 A2 重新设这三个变量）
   VENDOR_DOMAIN='<VENDOR_DOMAIN>'
   SESSION_TRUSTED_URLS="https://$VENDOR_DOMAIN"   # 旧域名还要服务就接上 ,https://<旧域名>（CF9）
   sed -e "s#\${image}#$IMAGE#g" -e "s#\${session_trusted_urls}#$SESSION_TRUSTED_URLS#g" "$M/k8s/10-deployment.yaml" > "$RD"
   sed -e "s#\${image}#$IMAGE#g" -e "s#\${session_trusted_urls}#$SESSION_TRUSTED_URLS#g" "$M/k8s/11-deployment-slave.yaml" > "$RS"
   grep -v '^[[:space:]]*#' "$RD" "$RS" | grep -nE '[$][{]|<|vendor-pending' && echo '还有占位，不要 apply'
   kubectl apply -f "$RD" && kubectl -n vendor-platform rollout status deploy/vendor-newapi --timeout=600s \
     && kubectl apply -f "$RS" && kubectl -n vendor-platform rollout status deploy/vendor-newapi-slave --timeout=600s
   # T3 的 port-forward 会断，重开；然后改站点地址（$d/root.hdr 失效的话重跑 A3 第 2 步登录）
   printf '{"key":"ServerAddress","value":"https://%s"}' "$VENDOR_DOMAIN" \
     | curl -s -X PUT -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/option/; echo
   ```
- **怎么确认**：zone 为 Active；`kubectl -n vendor-platform get deploy vendor-newapi vendor-newapi-slave -o jsonpath='{range .items[*]}{.metadata.name}={.spec.template.spec.containers[0].env[?(@.name=="SESSION_COOKIE_TRUSTED_URL")].value}{"\n"}{end}'` 两行都等于 `$SESSION_TRUSTED_URLS`（至少含 `https://<VENDOR_DOMAIN>`）。
- **回滚**：注册商把 NS 改回去；两个 Deployment 用 `rollout undo`（先从后主，同 A2）。

### CF2 源站证书（必做，二选一）

Cloudflare 的 SSL/TLS 模式用 **Full (strict)**：Cloudflare 回源时校验 ALB 上的证书，证书必须对 `<VENDOR_DOMAIN>` 有效，且是 Cloudflare 认可的签发方。

| 方案 | 做法 | 优点 | 缺点 |
|---|---|---|---|
| **A 推荐**：Cloudflare Origin CA 证书 | Cloudflare 签发，最长 15 年 | 免费、不用续期、Full (strict) 直接认 | 只有 Cloudflare 认；绕过 Cloudflare 直连会显示不受信任（本来就要拒绝直连，无所谓） |
| B：阿里云数字证书管理服务签发的 DV 证书 | 在 CAS 申请，DNS 验证时在 Cloudflare 加 TXT 记录（灰云） | 公认可信 | 要按期续期（一年或更短），过期 Cloudflare 回源报 526 |

**方案 A 步骤**（私钥在本机生成，只交给阿里云证书服务，不经过 Cloudflare）：

```bash
umask 077; CERT=~/vendor-iso-cert; mkdir -p -m 700 "$CERT"
openssl req -new -newkey rsa:2048 -nodes -keyout "$CERT/origin.key" -out "$CERT/origin.csr" -subj "/CN=$VENDOR_DOMAIN"
pbcopy < "$CERT/origin.csr"        # CSR 不是密钥，可以复制
```

Cloudflare 控制台 → 该 zone → SSL/TLS → Origin Server → Create Certificate：

| 选项 | 填 |
|---|---|
| Generate private key and CSR with Cloudflare / Use my private key and CSR | 选 **Use my private key and CSR**，粘贴 CSR |
| Hostnames | 只留 `<VENDOR_DOMAIN>`（删掉默认带的 `*.主域` 和主域） |
| Certificate Validity | 15 years（或按公司规定） |

点 Create → 格式选 PEM → 复制 Origin Certificate：

```bash
pbpaste > "$CERT/origin.pem"; pbcopy < /dev/null            # 证书是公开的，不是密钥
openssl x509 -in "$CERT/origin.pem" -noout -subject -issuer -enddate -ext subjectAltName
# 证书和私钥是一对：两行哈希应相同（只比公钥的哈希，不输出私钥）
openssl x509 -in "$CERT/origin.pem" -noout -pubkey | shasum -a 256 | cut -c1-8
openssl pkey -in "$CERT/origin.key" -pubout | shasum -a 256 | cut -c1-8
```

- **怎么确认**：issuer 含 `CloudFlare Origin`；SAN 只有 `DNS:<VENDOR_DOMAIN>`；两行哈希相同。
- **回滚**：Cloudflare → SSL/TLS → Origin Server → 该证书 → Revoke；`wipe "$CERT"/*; rmdir "$CERT"`。

### CF3 证书上传到阿里云数字证书管理服务（必做）

- **在哪**：数字证书管理服务控制台 → SSL 证书管理 → 上传证书（以控制台为准）。证书要能被 us-east-1 的 ALB 选到；控制台若区分「中国内地 / 非中国内地」，选**非中国内地**（Q13，待确认）。

| 输入框 | 填 |
|---|---|
| 证书名称 | `vendor-iso-origin` |
| 证书文件 | `pbcopy < "$CERT/origin.pem"` 后粘贴 |
| 证书私钥 | `pbcopy < "$CERT/origin.key"` 后粘贴，粘贴完立刻 `pbcopy < /dev/null` |
| 证书链 | 留空 |

- **上传后立刻**：`wipe "$CERT/origin.key"`（以后要换证书就重新生成一对）。
- **记下证书 ID** → `<ALB_CERT_ID>`。AlbConfig 里要的格式形如 `<数字 ID>-<证书所在地域>`（例如 `12345678-ap-southeast-1`），以证书详情页或 ALB 控制台监听「选择证书」下拉里显示的为准（Q13）。
- **CAS 拒收 Origin CA 证书**（提示签发方不受信任之类）：改用方案 B（Q18）。
- **怎么确认**：证书列表里有 `vendor-iso-origin`，域名是 `<VENDOR_DOMAIN>`，到期时间和 CF2 一致。
- **回滚**：删除该证书（先删 CF4 的 ALB）。

### CF4 建 ALB 和 Ingress（必做，T2；**A3 之后**）

AlbConfig 的访问白名单已经写好 Cloudflare 回源的 15 个 IPv4 段（2026-12-01 从 `https://api.cloudflare.com/client/v4/ips` 取，etag `38f79d050aa027e3be3865e495dcc9bc`）。ALB 是 IPv4 实例，Cloudflare 回源走 IPv4，不需要 IPv6 段。

```bash
CF_CHECK=$(curl -s https://api.cloudflare.com/client/v4/ips | python3 -c 'import sys,json;print(json.load(sys.stdin)["result"]["etag"])')
[ "$CF_CHECK" = 38f79d050aa027e3be3865e495dcc9bc ] && echo 'Cloudflare IP 段没变' || echo 'Cloudflare IP 段变了：先按 CF8 更新两个文件再继续'
sed -e "s#<ALB_CERT_ID>#<证书 ID>#" "$M/k8s/30-albconfig.yaml" > ~/vendor-iso-render/30-albconfig.yaml
sed -e "s#<VENDOR_DOMAIN>#$VENDOR_DOMAIN#" -e "s#<LEGACY_VENDOR_DOMAIN>#$LEGACY_VENDOR_DOMAIN#" "$M/k8s/31-ingress.yaml" > ~/vendor-iso-render/31-ingress.yaml
# 没有旧域名（全新部署或旧域名已下线）：先在 31-ingress.yaml 删掉「旧域名」那条 rule 再渲染，见 CF9
for f in ~/vendor-iso-render/3*.yaml; do grep -v '^[[:space:]]*#' "$f" | grep -n '<' && echo "$f 还有占位，不要 apply"; done
kubectl apply -f ~/vendor-iso-render/30-albconfig.yaml
kubectl get albconfig vendor-iso-alb -o yaml | grep -i dnsname    # 记下 → <ALB_DNS>；没有输出就等 1–2 分钟再看，或去 ALB 控制台看「DNS 名称」
kubectl apply -f ~/vendor-iso-render/31-ingress.yaml
```

- `addressType`、`zoneMappings` 建了就改不了，填错只能删掉 AlbConfig 重建。

**客户端真实 IP 怎么拿到（已按代码核实）**

| 事实 | 依据 |
|---|---|
| New API 用 gin 的 `c.ClientIP()`，只认 `X-Forwarded-For` / `X-Real-IP`，**不读 `CF-Connecting-IP`** | main（PR #2 起）：`middleware/trusted_proxies.go`、`common/trusted_proxies.go`，代码里没有 `CF-Connecting-IP`；gin v1.9.1 |
| 可信代理由环境变量 `TRUSTED_PROXIES` 设置 | 同上 |
| 到 Pod 时 `X-Forwarded-For` = `<号商 IP>, <Cloudflare 回源 IP>`（Cloudflare 写入号商 IP，ALB 追加 Cloudflare 回源 IP），连接来源是 ALB 的 10.88.x.x | ALB 追加行为见下面的控制台核对 |
| 所以 `TRUSTED_PROXIES` = `10.88.0.0/16` + Cloudflare 15 段，gin 从右往左跳过受信地址，取到号商 IP | 12-01 本机用 gin v1.9.1 跑过：只信 `10.88.0.0/16` 时取到的是 Cloudflare IP；加上 Cloudflare 段后取到号商 IP；客户端伪造的 XFF 前缀被忽略 |
| 影响什么 | 登录审计和访问令牌的 `last_used_ip`、New API 自带的按 IP 限流（下表）。取错的话所有号商共用 Cloudflare 的 IP 被一起限流 |

New API 自带的按 IP 限流（Deployment 没改，生效值 = 代码默认值，出处 `common/init.go`）：

| 变量 | 生效值 | 范围 |
|---|---|---|
| `GLOBAL_API_RATE_LIMIT` / `_DURATION` | 360 次 / 180 秒 | 所有 `/api` |
| `GLOBAL_WEB_RATE_LIMIT` / `_DURATION` | 120 次 / 180 秒 | 网页 |
| `CRITICAL_RATE_LIMIT` / `_DURATION` | 20 次 / 1200 秒 | 登录、注册、改密、创建访问令牌等敏感接口 |
| `AUTH_REFRESH_RATE_LIMIT` / `_DURATION` | 300 次 / 300 秒 | 刷新登录（`POST /api/user/auth/refresh`）。每次打开页面调一次，单独计数，不占登录的额度 |

上号器批量上 key 的速率如果会超过 360 次 / 3 分钟，先和号商确认（Q19），必要时在 Deployment 里调大 `GLOBAL_API_RATE_LIMIT`。

按账号的登录会话上限（和上表的按 IP 限流是两回事；出处 `common/init.go`、`docs/authentication.md`，启动时读，改了要重启两个 Deployment）：

| 变量 | 生效值 | 代码默认 | 范围 | 撞到时 |
|---|---|---|---|---|
| `USER_SESSION_ACTIVE_LIMIT` | 200 | 50 | 单个账号同时有效的登录会话数 | 新登录 `409 AUTH_SESSION_LIMIT`；在已登录的设备上「退出其他会话」可立刻腾出名额 |
| `USER_SESSION_ISSUANCE_LIMIT` | 500 | 100 | 单个账号 24 小时内新建的登录会话数，含已退出、已撤销的 | 新登录 `429 AUTH_SESSION_ISSUANCE_LIMIT`；只能等滚动窗口过去，重置密码不清计数 |

12-08 调大的原因：corewise 多人共用一个账号，24 小时内 70 个 IP 新建了 100 个会话（同时有效的只有 16 个），撞到签发上限后所有人都登不上。两个值对所有账号生效，不能只给一家调。查某家的用量：

```sql
SELECT u.id, u.username,
       count(*) FILTER (WHERE s.status = 'active' AND s.expires_at > extract(epoch FROM now())) AS active_now,
       count(*) FILTER (WHERE s.created_at > extract(epoch FROM now()) - 86400) AS created_24h,
       count(DISTINCT s.ip) FILTER (WHERE s.created_at > extract(epoch FROM now()) - 86400) AS ips_24h
FROM users u LEFT JOIN user_sessions s ON s.user_id = u.id
WHERE u.supplier_id = <供应商 id>
GROUP BY u.id, u.username;
```

**ALB 控制台核对**（负载均衡 ALB 控制台 → 实例 `vendor-iso-alb` → 监听，以控制台为准）：

| 核对项 | 期望 | 不符合时 |
|---|---|---|
| 监听 | 只有 HTTPS:443 | 删掉别的监听（或改 AlbConfig 重 apply） |
| 访问控制 | 白名单，15 个 Cloudflare 段 | 字段名对不上时见 Q16 |
| 附加 HTTP 头字段 / X-Forwarded-For | 开启，追加模式（Q15） | 打开；不开的话 New API 取到的是 ALB 地址 |
| 证书 | `vendor-iso-origin` | 证书 ID 格式不对，改 `<ALB_CERT_ID>` 重建 |
| 后端服务器组健康检查 | 正常 | 先看集群安全组入方向是否放行 `10.88.0.0/16` TCP 3000（不放就加），再看网络策略第 3 条 |

- **回滚**：`kubectl delete -f ~/vendor-iso-render/31-ingress.yaml -f ~/vendor-iso-render/30-albconfig.yaml`（ALB 实例随 AlbConfig 删除）。

### CF5 Cloudflare DNS 与 SSL/TLS（必做 **[P9]**，Cloudflare 控制台）

> **新域名 `vendor.newapi2.com`（12-03 起的主域名）**：zone `newapi2.com` 是 **Free** 套餐，和下面 `fantacy.live` 不是同一个 zone。下面这段现状只描述旧 zone，**不适用于新 zone**；新 zone 的 SSL 模式、Always Use HTTPS、最低 TLS 版本、边缘证书还没核实，需按本章（CF5、CF6、CF7）逐项核对和重做。
>
> **`vendor-test.fantacy.live` 的现状（12-02 用 Cloudflare API 只读核对；旧 zone，并存期仍在用）**：zone `fantacy.live` 是 Pro 套餐，NS 已在 Cloudflare；zone 级 SSL 模式**已经是 Full (strict)**、Always Use HTTPS 已开、TLS 1.3 已开，所以下面第 2 步不用建 Configuration Rule；最低 TLS 版本是 zone 级 1.1，**不要改 zone 级设置**（会影响 fantacy.live 下所有站点）。边缘证书已有 `*.fantacy.live` 的 advanced 证书包，覆盖 `vendor-test.fantacy.live`。`vendor-test.fantacy.live` 目前没有任何记录，也不会被现有通配记录（`*.dev`、`*.boe` 等）匹配。
>
> **第 1 步 DNS 记录可以交给 Claude**：CF4 拿到 `<ALB_DNS>` 后把它发给 Claude，Claude 从 jp-dev 用已有的 Cloudflare 令牌加这条 CNAME（橙云），加完回读给你核对。令牌没有 WAF / Rulesets 权限，CF6 仍要你在控制台建。

1. **DNS 记录**：zone → DNS → Records → Add record：

| 输入框 | 填 |
|---|---|
| Type | **CNAME**（不要用 A 记录：ALB 的 IP 会变） |
| Name | `<VENDOR_DOMAIN>` 去掉主域后的部分（主域本身填 `@`，Cloudflare 自动做 CNAME 展平） |
| Target | `<ALB_DNS>` |
| Proxy status | **Proxied（橙云）** |
| TTL | Auto |

2. **SSL/TLS 模式 Full (strict)**：

| zone 情况 | 怎么设 |
|---|---|
| 新 zone（只给号商用） | SSL/TLS → Overview → 加密模式选 **Full (strict)** |
| 现有生产 zone 的子域名 | **不改 zone 级模式**。Rules → Configuration Rules → Create rule：名称 `vendor-iso-ssl`；条件 Hostname equals `<VENDOR_DOMAIN>`；动作 SSL 选 Full (strict)；Deploy |

3. **其他边缘设置**（新 zone 在 SSL/TLS → Edge Certificates 里直接开；现有 zone 用 Configuration Rule 按主机名限定，或不动）：

| 设置 | 值 | 原因 |
|---|---|---|
| Always Use HTTPS | On | ALB 不开 80，HTTP 请求在 Cloudflare 就跳到 HTTPS |
| Minimum TLS Version | 1.2 | |
| Bot Fight Mode、I'm Under Attack、JS 质询类规则 | **不开** | 上号器是程序调用，过不了 JS 质询 |
| 缓存 | 默认即可（Cloudflare 默认不缓存 JSON）；想更稳就加 Cache Rule：Hostname equals `<VENDOR_DOMAIN>` 且 URI Path starts with `/api/` → Bypass cache | |

- **怎么确认**：DNS 记录显示橙云；CF7 全部通过。
- **回滚**：删 DNS 记录（先切断号商入口）；删 Configuration Rule。

### CF6 WAF 规则与限速（建议做 **[P9]**，Cloudflare 控制台）

- **不做的后果**：只靠账号密码、两步验证和 New API 自带限流；登录接口没有边缘限速。
- **在哪**：zone → Security → WAF → Custom rules / Rate limiting rules（新版控制台叫 Security rules，以控制台为准）。规则数量和限速周期受套餐限制（Q14）：Free 只能建 1 条限速规则，周期和封禁时长只能 10 秒。新域名的 zone `newapi2.com` 是 Free，按下表「Free 套餐」列建；旧 zone `fantacy.live` 是 Pro。

**自定义规则**（表达式用 Edit expression 粘贴）：

| 名称 | 表达式 | 动作 | 必要性 |
|---|---|---|---|
| `vendor-iso-block-setup` | `(http.host eq "<VENDOR_DOMAIN>" and http.request.uri.path eq "/api/setup" and http.request.method eq "POST")` | Block | 建议（A3 已建 root，再挡一层；GET 不挡，前端加载时会查 setup 状态） |
| `vendor-iso-block-register` | `(http.host eq "<VENDOR_DOMAIN>" and http.request.uri.path eq "/api/user/register")` | Block | 建议（注册已关，再挡一层） |
| `vendor-iso-ip-allow`（R2） | `(http.host eq "<VENDOR_DOMAIN>" and not ip.src in {<VENDOR1_EGRESS_IP> <OPS_EGRESS_IP>})` | Block | 可选：号商出口 IP 固定时才做。IP 多了改用 Lists（账户 → Configurations → Lists，建 `vendor_iso_ips`，表达式写 `not ip.src in $vendor_iso_ips`） |

**限速规则**（按 IP 计数）：

| 名称 | 匹配 | 阈值（Pro 及以上） | Free 套餐 | 动作 |
|---|---|---|---|---|
| `vendor-iso-rl-login`（优先建这条） | `http.host eq "<VENDOR_DOMAIN>" and http.request.uri.path eq "/api/user/login"` | 10 次 / 1 分钟 | 5 次 / 10 秒 | Block，持续 10 分钟（Free 10 秒） |
| `vendor-iso-rl-vendor-api` | `http.host eq "<VENDOR_DOMAIN>" and (starts_with(http.request.uri.path, "/api/channel") or starts_with(http.request.uri.path, "/api/supplier"))` | 300 次 / 1 分钟（和号商确认上号器速率后调，Q19） | 不建（只有 1 条额度给登录） | Block，持续 1 分钟 |
| `vendor-iso-rl-token` | `http.host eq "<VENDOR_DOMAIN>" and http.request.uri.path eq "/api/user/access_tokens" and http.request.method eq "POST"` | 10 次 / 10 分钟 | 不建 | Block |

- **怎么确认**：Security → Events 能看到规则命中；CF7 第 6 项。
- **误伤处理**：号商反馈 403 且响应是 Cloudflare 的拦截页 → Security → Events 按 IP 查是哪条规则 → 调阈值或加例外。
- **回滚**：删除或停用规则。

### CF7 入口验证（必做，本机）

```bash
D=<VENDOR_DOMAIN>; ALB_DNS=<ALB_DNS>
# 1) 经 Cloudflare：有 cf-ray 头，server 是 cloudflare，状态 200
curl -sI https://$D/api/status | grep -iE '^(HTTP|server|cf-ray)'
curl -s https://$D/api/status | python3 -c 'import sys,json;print("success =", json.load(sys.stdin)["success"])'
# 2) 绕过 Cloudflare 直连 ALB：应拿不到 HTTP 响应（被 ALB 白名单拒）
ALB_IP=$(dig +short "$ALB_DNS" | grep -E '^[0-9.]+$' | head -1); echo "ALB IP $ALB_IP"
curl -sk -m 8 -o /dev/null -w 'http_code=%{http_code}\n' --resolve "$D:443:$ALB_IP" https://$D/api/status; echo "exit=$?"
# 3) HTTP 跳 HTTPS（Cloudflare 做的）
curl -s -m 5 -o /dev/null -w '%{http_code} -> %{redirect_url}\n' http://$D/api/status
# 4) 证书：Cloudflare 边缘证书（不是 Origin CA）
echo | openssl s_client -connect $D:443 -servername $D 2>/dev/null | openssl x509 -noout -issuer
```

| # | 检查 | 期望 |
|---|---|---|
| 1 | 经 Cloudflare | `HTTP/2 200`、`server: cloudflare`、有 `cf-ray`；`success = True` |
| 2 | 直连 ALB | `http_code=000`，exit 非 0（超时 28 或连接被重置） |
| 3 | HTTP | `301 -> https://…` |
| 4 | 边缘证书 | issuer 是 Cloudflare 边缘证书的签发方（Google Trust Services / Let's Encrypt 等），不是 `CloudFlare Origin` |
| 5 | 真实 IP | 见下面命令：New API 记下的 IP 等于你的出口 IP（`curl -s https://ifconfig.me`；你的网络走 IPv6 时会是 IPv6 地址，用 `curl -6 -s https://ifconfig.me` 对） |
| 6 | WAF | `curl -s -o /dev/null -w '%{http_code}\n' -X POST https://$D/api/setup` 是 403（做了 CF6 第一条的话） |

第 5 项（经域名登录一次，看登录审计里记的 IP；令牌只放本机文件）：

```bash
umask 077; d2=$(mktemp -d ~/vendor-iso-cf.XXXXXX)
read -rs 'ROOT_PW?root 密码: '; echo; export ROOT_PW
python3 -c 'import json,os;print(json.dumps({"username":"vroot","password":os.environ["ROOT_PW"]}))' \
  | curl -s -X POST https://$D/api/user/login -H 'Content-Type: application/json' --data-binary @- \
  | python3 -c 'import sys,json;print("Authorization: Bearer "+json.load(sys.stdin)["data"]["access_token"])' > "$d2/root.hdr"
curl -s -H @"$d2/root.hdr" "https://$D/api/audit/self?p=1&page_size=3" \
  | python3 -c 'import sys,json;d=json.load(sys.stdin)["data"];items=d.get("items",d) if isinstance(d,dict) else d;print([i.get("ip") for i in items][:3])'
echo "你的出口 IP: $(curl -s https://ifconfig.me)"
unset ROOT_PW; wipe "$d2"/*; rmdir "$d2"
```

- 输出结构以实际为准；脚本取不到时，在网页上用 vroot 登录后看自己的审计日志（以界面为准）里最近一次登录的 IP。
- 记下的 IP 是 `172.64.x` / `162.158.x` / `104.x` 这类 Cloudflare 段：`TRUSTED_PROXIES` 没生效或 ALB 没开 XFF（第 13 节）。
- 做了 CF6 R2（只放号商 IP）时，你的出口 IP 要在规则里，否则第 1、5 项会被 Cloudflare 403。

### CF8 Cloudflare IP 段定期核对（必做，每月一次；Cloudflare 发公告时立即做）

Cloudflare 的回源 IP 段偶尔变化。变了不更新：新段回源会被 ALB 拒（号商看到 522），New API 取到的 IP 也会错。官方列表：<https://www.cloudflare.com/ips/>（机器可读：`https://api.cloudflare.com/client/v4/ips`）。

```bash
curl -s https://api.cloudflare.com/client/v4/ips | python3 -c '
import sys, json, re, os
r = json.load(sys.stdin)["result"]; cf = set(r["ipv4_cidrs"])
m = os.path.expanduser("~/github/new-api_worktrees/vendor-iso-main/deploy/vendor-iso/k8s")
acl = set(re.findall(r"^\s*-\s*([0-9./]+)\s*$", open(m + "/30-albconfig.yaml").read(), re.M))
tp = re.search(r"name: TRUSTED_PROXIES\s+value: \"([^\"]+)\"", open(m + "/10-deployment.yaml").read()).group(1)
tp = set(tp.split(",")) - {"10.88.0.0/16"}
print("etag", r["etag"]); print("ALB 白名单缺", sorted(cf - acl), "多", sorted(acl - cf)); print("TRUSTED_PROXIES 缺", sorted(cf - tp), "多", sorted(tp - cf))'
```

- **期望**：两行都是「缺 [] 多 []」。
- **有差异**：同时改 `30-albconfig.yaml` 的 `aclEntries` 和 `10-deployment.yaml`、`11-deployment-slave.yaml` 两处的 `TRUSTED_PROXIES`，提 PR；合入后重新渲染并 `kubectl apply`（AlbConfig 的白名单可以原地更新；两个 Deployment 按 A2 先主后从发布）。


### CF9 换域名 / 两个域名并存（视情况；12-03 起正在并存）

12-03 定：主域名 `vendor.newapi2.com`，旧域名 `vendor-test.fantacy.live` 先并存，等通知完号商再下掉。域名在下面几处各有一份，换域名或加域名时**每一处都要改**，漏一处的现象见各行。

**12-03 线上现状（只读核对）**：Ingress `vendor-platform/vendor-newapi` 已有两个 host，两个域名打到同一套服务；但两个 Deployment 的 `SESSION_COOKIE_TRUSTED_URL` 仍只有 `https://vendor-test.fantacy.live`，`/api/status` 的 `server_address` 仍是旧域名。物料（本目录）改了不等于线上生效，线上要按下表第 2、3 项另外做。

| # | 项 | 怎么做 | 怎么确认 | 漏了会怎样 |
|---|---|---|---|---|
| 1 | Ingress 加 host | `31-ingress.yaml` 有两条 rule：`<VENDOR_DOMAIN>`、`<LEGACY_VENDOR_DOMAIN>`，按 CF4 的命令渲染后 `kubectl apply` | `kubectl -n vendor-platform get ingress vendor-newapi -o jsonpath='{.spec.rules[*].host}'` 列出两个域名 | 只渲染一个域名就 apply，会把线上另一个 host 删掉，那个域名直接 404 |
| 2 | `SESSION_COOKIE_TRUSTED_URL` 列全 | `$SESSION_TRUSTED_URLS` 写上 Ingress 上每个域名的完整 https 地址，逗号分隔；按下面的命令先主后从重新渲染发布 | CF1 的 jsonpath 命令两行都等于 `$SESSION_TRUSTED_URLS`；再跑下面的来源校验，每个域名都是 401 | 从漏掉的域名登录的号商：能登录，访问令牌 15 分钟到期后续期被拒（被踢回登录页），退出也被拒。12-03 实测：不带 cookie `POST /api/user/auth/refresh`，Host 和 Origin 都是新域名时返回 `403 AUTH_ORIGIN_FORBIDDEN`，Origin 换成旧域名返回 `401`（过了来源校验）。原因：TLS 在 ALB 终止，Pod 看到的 scheme 是 http，`middleware/auth_origin.go` 的 `isAllowedSessionOrigin` 先比 `http://<Host>`，永远对不上浏览器发的 `https://…`，只能靠可信来源列表（`common/session_cookie.go` 支持逗号分隔多个 https 地址） |
| 3 | 平台设置 `ServerAddress` | 改成 `https://<VENDOR_DOMAIN>`：A3 第 2 步登录拿管理令牌，再跑 CF1 第 3 步最后那条 `printf … ServerAddress …` | `curl -s https://<VENDOR_DOMAIN>/api/status \| python3 -c 'import sys,json;print(json.load(sys.stdin)["data"]["server_address"])'` 是新域名 | 站点地址还是旧域名；旧域名下线后，用到站点地址的地方指向一个不存在的域名 |
| 4 | Passkey 的 RP ID | Passkey 凭据和注册时的域名（RP ID）绑定，换域名后已注册的 Passkey 在新域名上用不了。12-03 未启用、0 条凭据 | 启用前确认 RP ID 设的是主域名 | 建议：并存期不启用 Passkey，旧域名下线、主域名定死后再启用 |
| 5 | Cloudflare 新 zone | 新域名在 zone `newapi2.com`（**Free** 套餐），和旧 zone `fantacy.live`（Pro）是两个 zone，旧 zone 上的 DNS 记录、SSL 设置、`vendor-iso-` 规则都不会带过去。新 zone 按 CF5、CF6 逐项核对和重做；Free 只能建 1 条限速规则（优先 `vendor-iso-rl-login`，Free 阈值），号商接口和建令牌的限速建不了 | 对新域名跑 CF7 全部检查。新 zone 用 Full (strict) 时，ALB 上的证书必须对新主机名有效（CF2 签证书时 Hostnames 只填了当时的域名） | WAF / 限速在新域名上不生效；证书不含新主机名时 Cloudflare 回源报 526 |
| 6 | 发版流水线的核对地址 | 流水线在 tipsy-pipelines 仓库（`pipelines/prod-useast-new-api-vendor-build/`），部署后用域名查 `/api/status` 核对版本；改到新域名另有 PR | 流水线部署后的核对步骤打的是新域名 | 旧域名下线后流水线核对失败 |
| 7 | 旧域名下线 | 顺序固定：①确认号商都已换到新域名（通知并得到每家确认）→ ②提 PR 删掉 `31-ingress.yaml` 里「旧域名」那条 rule，渲染命令里去掉 `LEGACY_VENDOR_DOMAIN`，`SESSION_TRUSTED_URLS` 只留主域名；合入后按 CF4 渲染 apply Ingress、按 A2 先主后从发布两个 Deployment → ③旧 zone `fantacy.live` 删 `vendor-test` 的 DNS 记录和按该主机名限定的 `vendor-iso-` 规则（**不动 zone 级设置**，P9） | 第 1、2 项的确认命令只剩主域名；`curl -s -o /dev/null -w '%{http_code}\n' https://vendor-test.fantacy.live/api/status` 不再是 200 | 先删可信来源、后通知号商：还在用旧域名的号商 15 分钟后被踢出 |

第 2 项的发布命令（T2；镜像用线上正在跑的 digest，只改环境变量，不顺带发新版本）：

```bash
IMAGE=$(kubectl -n vendor-platform get deploy vendor-newapi -o jsonpath='{.spec.template.spec.containers[0].image}'); echo "$IMAGE"
[ "$(kubectl -n vendor-platform get deploy vendor-newapi-slave -o jsonpath='{.spec.template.spec.containers[0].image}')" = "$IMAGE" ] || echo '主从镜像不一致，先查清再继续'
# VENDOR_DOMAIN、LEGACY_VENDOR_DOMAIN、SESSION_TRUSTED_URLS 用第 0 节的取值；然后照 A2 的两段命令跑（先主后从）
```

来源校验（本机；不带任何 cookie，不需要登录）：

```bash
for d in vendor.newapi2.com vendor-test.fantacy.live; do
  printf '%s ' "$d"; curl -s -o /dev/null -w '%{http_code}\n' -X POST -H "Origin: https://$d" "https://$d/api/user/auth/refresh"
done
# 期望每行 401（没 cookie，但来源校验已过）；403 = 该域名不在 SESSION_COOKIE_TRUSTED_URL 里
```

- **回滚**：第 1、2 项退回上一版渲染文件重新 apply（Deployment 也可以 `rollout undo`，先从后主）；第 3 项把 `ServerAddress` 改回旧值。

---

## 10. 阶段 4：交付

### A8 号商建访问令牌、冒烟（必做，号商 + 你）

- **号商操作**：登录 `https://<VENDOR_DOMAIN>` → 改初始密码、开两步验证 → 个人设置 → 访问令牌 → 新建：权限只勾「Vendor Channels / Manage own vendor channels」（scope `vendor_channel:manage`），设有效期。令牌只显示一次，号商自己填进上号器。
- **号商能用的接口**（PR #2 `router/channel-router.go` 的 `vendorChannelHandlers` 和 `registerSupplierRoutes`；请求头 `Authorization: Bearer <令牌>`）：

| 方法 | 路径 | 用途 |
|---|---|---|
| GET | `/api/channel/`、`/api/channel/search`、`/api/channel/:id` | 只看本家 key 和状态、用量；参数 `pool_status`、`include_removed`、`status`、`type`、`tag`；响应不含 key |
| POST | `/api/channel/`（`mode` = `single` / `batch`） | 上 key；`models` 为空时取映射表里该云的全部启用模型 |
| PUT | `/api/channel/` | 改 name / remark / models / tag / tpm_limit / tpm_start / rpm_limit / daily_usd_limit / settings；已下线的不能改。**不能改凭证**（key、type、aws_key_type、vertex_key_type、azure_resource），返回 `credential_immutable`，要换凭证请下线后重新上传（PG 契约变更记录第 4 条） |
| DELETE / POST | `/api/channel/:id`、`/api/channel/batch` | 下 key（软删除） |
| POST / PUT | `/api/channel/status/batch`、`/api/channel/tag/enabled`、`/api/channel/tag/disabled`、`/api/channel/tag` | 启停、按标签操作 |
| GET | `/api/supplier/summary` | 本家汇总，含 `need_more_keys`、`gap_tpm` |
| GET | `/api/supplier/models` | key 的 `models` 能填哪些名字：按云类型列出映射表里有启用行的模型名 |

  其他渠道接口和 `/api/pool/*` 对号商一律 403。渠道类型只允许 `VENDOR_ALLOWED_CHANNEL_TYPES`（33 AWS、3 Azure、41 GCP Vertex、14 Anthropic 原厂）。
- **冒烟**：
  1. 号商用上号器传 1 个 key。
  2. 号商 `GET /api/channel/` 只看到这一条，`pool_status` 是 `pending`（网关还没写 key_stats），响应里没有 `key` 字段；`/api/supplier/summary` 的 `keys.pending` 是 1。
  3. 你在 T2 跑 `psql_as gateway_pool 92_gateway_rw_check`（V2）：`encrypted_keys` 增加 1、`plaintext_keys_expect_0` 是 0。
  4. 没有发生测活：`kubectl -n vendor-platform logs -l app=vendor-newapi --prefix --since=30m | grep -iE 'test channel|auto.?disable'` 没有输出（两个实例一起看）。
- **回滚**：号商或 root 撤销令牌；root 删除该渠道。

### A10 交接给网关同学（必做；**[P10]** 网关发布时做）

| 交什么 | 怎么交 |
|---|---|
| PG 地址 | `pc-0xir7cuuq82lulka1.rwlb.rds-aliyun-america.rds.aliyuncs.com:5432`，库 `newapi`，账号 `gateway_pool`（用域名；美西已验主备切换不用改） |
| `gateway_pool` 密码、`POOL_KEY_ENCRYPTION_KEY` | **不经聊天、不经工单**，二选一：① 推荐：你直接在生产网关命名空间建一个新 Secret（下面命令）；② 网关同学从团队密码库取，自己写进网关的 Secret |
| `POOL_KEY_FINGERPRINT_KEY` | 网关是否需要以 PR #2 契约为准（Q17）；默认不交 |
| 能读写什么 | 契约第 2、5、6 节；A4 的 90、91 和 V2（92）的输出 |
| 拉取和解密 | 契约第 3 节（推荐每 5–10 秒全量读未下线的行，读到 0 行当异常、保留上一份；`pool_rev` 增量是以后的备选）、第 4 节（AES-256-GCM，`enc:v1:`，有测试向量）。同一个 `channels.id` 的凭证不会变（契约变更记录第 4 条） |
| 写 key_stats | 契约第 5 节：累计列各副本按增量加，此刻的值单副本覆盖写，`at_ms` 只是最后写入时间；状态和原因按第 5 节的表，已下线写 `removed` |
| 新渠道类型 | 41（Vertex）、14（Anthropic）的 key 格式和 settings 以 PR #2 最新契约为准，网关要支持这两类 |

方式 ①（T1；新建独立 Secret，不改网关现有 Secret；键名先和网关同学对好，Q17）：

```bash
GW_NS=<网关命名空间>
kp -n "$GW_NS" create secret generic vendor-pool-gateway \
  --from-file=POOL_KEY_ENCRYPTION_KEY="$S/POOL_KEY_ENCRYPTION_KEY" \
  --from-file=POOL_PG_PASSWORD="$S/pw_gateway_pool"
kp -n "$GW_NS" describe secret vendor-pool-gateway     # 只看键名和字节数：44、24
```

- **怎么确认同一把**：双方各自对自己手上的文件算 `shasum -a 256 <文件> | cut -c1-8`，和 K1 记下的 sha8 一致。不要用 `get secret -o yaml` 取值比对。最终证据是网关上线后能解密（第 11 节 V14）。
- **回滚**：`kp -n "$GW_NS" delete secret vendor-pool-gateway`（网关已引用时先回滚网关）。

---

### D1 登记美西站 DMS（可选，12-07 用户定）

让人在 DMS 里查这个库，不用每次起 psql Pod。只读，查询走 DMS 审批；带密钥的列 DMS 里读不到。

| 步骤 | 在哪 | 做什么 | 回滚 |
|---|---|---|---|
| D1.1 | PolarDB 控制台（美国（弗吉尼亚））→ `pc-0xir7cuuq82lulka1` → 账号管理 | 新建**普通账号** `dms_ro`，密码按 K1 的规则（24 位、大小写数字和 `-_`），只放 600 文件 | 删账号 `dms_ro` |
| D1.2 | T2 | 以 `newapi_app` 跑 `sql/04_dms_ro_grants.sql`：用 `k8s/91-dms-ro-grant-job.yaml` 的一次性 Job（文件头有完整命令），连接串取自 Secret `vendor-newapi` 的 `SQL_DSN`，密码不经过人手。日志期望 `current_user = newapi_app`、12 条「列级」、1 条「行级策略 channels」、没有 ERROR | 同一个 Job 跑 `sql/94_dms_ro_revoke.sql` |
| D1.3 | 美西站 `dms-us-west-1.aliyun.com`（不是中心站 `dms.aliyun.com`；美东生产实例都登记在美西站） | 新增实例：阿里云 PolarDB PostgreSQL，地域 us-east-1，集群 `pc-0xir7cuuq82lulka1`，登录账号 `dms_ro`，环境「生产」，管控模式「安全协同」，DBA 填你。按提示让 DMS 自动把它的网段加进 PG 白名单（新分组，不动 `10.88.0.0/16` 和网关分组） | DMS 里删实例；PolarDB 白名单里删 DMS 加的分组 |
| D1.4 | 美西站 DMS → 库 `newapi` → 权限 | 给要查的人授「查询」权限 | 撤权限 |

读不到的列（04 里的 deny 列表）：`tokens.key`、`users.password`、`users.access_token`、`channels.key`、`channels.pool_egress`、`channels.header_override`、`options.value`、`custom_oauth_providers.client_secret`、`login_encryption_keys.private_key_pem`、`two_fas.secret`、`two_fa_backup_codes.code_hash`、`user_access_tokens.token_hash`、`user_sessions.refresh_hash`、`user_sessions.previous_refresh_hash`、`auth_flows.token_hash`、`redemptions.key`。

- 这 12 张表里 `SELECT *` 会报 `permission denied`，要写出列名；其余表照常。
- `channels` 开了行级安全（03 给网关加的）：04 给 `dms_ro` 加了只读全表的策略 `dms_ro_read_all`，网关的行过滤不变。
- New API 以后新建的表自动可读（整表）；已有表新加的列：普通表自动可读，上面 12 张表要重跑 04。新表或新列里有密钥，先补进 04 的 deny 列表再重跑。
- 12-07 本机实测（postgres:16，用 New API main 的真实迁移建出 42 张表，再跑 01–03、04）：`dms_ro` 能读 channels 全部 3 行、读不到 deny 列、不能写、新表可读；网关账号仍只看到 1 行；04 重跑无副作用；94 回滚后 `dms_ro` 连不上库、授权和策略清零。Job 里的拆连接串脚本在同一环境跑过，带百分号编码时停止。

## 11. 上线后验收清单

| # | 验什么 | 怎么验 | 期望 |
|---|---|---|---|
| V1 | 生产 prod-b → 隔离区 PG 网络通 | N7 的汇总（做了的话）；没做就以美西 12-01 结论为准，网关接入时再看 | `失败次数=0` |
| V2 | 网关能读 channels、写 key_stats | T2：`pbcopy < "$S/pw_gateway_pool"; psql_as gateway_pool 92_gateway_rw_check; pbcopy < /dev/null` | `rows_visible` ≥ 1（A5 或 A8 之后）、`platform_rows_expect_0` = 0、`plaintext_keys_expect_0` = 0、四条 `INSERT 0 1`、`write_state_expect_active` = active、`write_requests_expect_2` = 2（两次增量相加）、`write_effective_tpm_expect_1000` = 1000、`leftover_rows_expect_0` = 0（整段 ROLLBACK，不留数据） |
| V3 | 权限没有多给 | `psql_as newapi_app 90_verify` | 20 行 `expected` = `actual` |
| V4 | 号商令牌只看得到自己的 | 号商令牌 `GET /api/channel/` | 只有自己上的 key；看不到 A5 的 `internal` key |
| V5 | 号商越权被拒 | A6「怎么确认」的 for 循环；再加 `curl -s -o /dev/null -w '%{http_code}\n' -X POST -H @"$d/v.hdr" $B/api/channel/1/key` | 全是 403 |
| V6 | 没绑供应商的号商被拒 | 可选：建临时号商 `vendor99`（A6 第 2 步换名字），不做第 3 步，用它的令牌调 `/api/supplier/summary`；验完删账号 | 403，`VENDOR_SUPPLIER_NOT_BOUND` |
| V7 | 不合规的 key 被拒 | 号商（或用 `$d/v.hdr`）上：模型不在映射表；`type` 1（OpenAI）；同一把 key 上两次（凭证去重，PR #2 新功能，Q4） | 前两个被拒；第三个被拒（构建提交有 `POOL_KEY_FINGERPRINT_KEY` 时） |
| V8 | 加密密钥配置齐 | `kubectl -n vendor-platform describe secret vendor-newapi` | 5 个键、长度对（A1）。「没配 `POOL_KEY_ENCRYPTION_KEY` 时拒绝写 key」线上不验（要改 Secret），PR #2 本地测试和契约第 4 节已覆盖 |
| V9 | 号商 key 不出现在任何响应里 | 号商 `GET /api/channel/:id` | 没有 `key` 字段 |
| V10 | 入口 | CF7 六项 | 全部符合 |
| V11 | 出网全禁 | A9 | 5 条 exit 非 0 |
| V12 | 没有测活和上游访问 | A8 冒烟第 4 项 | 无输出 |
| V13 | 注册关闭 | A3 的注册请求（经域名再试一次也可） | 被拒 |
| V14 | （网关上线后）网关真的在写 | `psql_as newapi_app` 交互执行 `SELECT count(*), max(updated_at) FROM key_stats;` 隔几分钟看两次 | `max(updated_at)` 在前进；号商看到 `pool_status` 从 `pending` 变 `active` |

**收尾**：
- `kubectl -n vendor-platform delete pod vendor-psql`
- `unset ROOT_PW VENDOR_PW; wipe "$d"/*; rmdir "$d"`；`rm -rf ~/vendor-iso-render`（渲染文件不含密钥）
- 确认 K1 的关键密钥已在密码库后：`wipe "$S"/*; rmdir "$S"`
- P7 加的 ACR 公网 IP 删掉；做了 N7 的话 N9 已收尾

---

## 12. 整体回滚顺序

按建的倒序，每一步你自己确认后做。第 4 行之后不可逆。

| 顺序 | 动作 | 可逆 |
|---|---|---|
| 1 | Cloudflare 删 `<VENDOR_DOMAIN>` 的 DNS 记录（先切断号商入口；并存期旧 zone 里的 `<LEGACY_VENDOR_DOMAIN>` 也删） | 可（重加） |
| 2 | Cloudflare 删 `vendor-iso-` 开头的规则；吊销 Origin CA 证书 | 可（重建） |
| 3 | `kubectl delete -f ~/vendor-iso-render/31-ingress.yaml -f ~/vendor-iso-render/30-albconfig.yaml`；数字证书管理服务删 `vendor-iso-origin` | 可 |
| 4 | `kubectl -n vendor-platform scale deploy/vendor-newapi-slave deploy/vendor-newapi --replicas=0` | 可 |
| 5 | 要保留号商已上的 key：到此为止，库不动 | — |
| 6 | 生产侧：删 P10 Secret（网关已引用就先回滚网关）→ 删 N3 路由（P2）→ 删 N4 路由 → 删对等连接（P1）→ 删 PG 白名单 `gateway_prod_b`（P3）；N7 没收尾就做 N9 | 可（重建） |
| 7 | 彻底放弃：PolarDB 控制台删库 `newapi`、删账号 `newapi_app`、`gateway_pool` | **不可逆** |
| 8 | `kubectl delete ns vendor-platform`（Secret 一起删） | 不可逆 |
| 9 | 删除隔离区集群（先关删除保护）；ACR 访问控制删隔离区 VPC（P6）；删 ACR 仓库和命名空间（P5） | 不可逆 |

---

## 13. 常见报错和处理

| 现象 / 报错 | 在哪一步 | 原因 | 处理 |
|---|---|---|---|
| PolarDB 刚建好，查询或建账号报 NotFound（`DescribeDBClusterAttribute` NotFound） | N5、N6 | 集群刚建完，接口短暂查不到（美西实测） | 等 1–2 分钟再试 |
| `InvalidAccountPassword.Malformed` | N6 | 密码不满足复杂度或太长（美西实测） | 用 K1 生成的 24 位密码（大小写、数字、`-_` 都有）；手填的话 8–32 位，四类字符都有 |
| ACK 版本选不了 / 报版本不支持 | C1 | ACK Serverless 只能选控制台列出的版本（美西实测） | 选列表里有的 |
| 删除路由条目报参数错误 | 回滚 N3、N4 | 用 CLI 时同时给了条目 ID 和「路由表 + 网段 + 下一跳」（美西实测） | 只给条目 ID，或只给「路由表 + 目标网段 + 下一跳」，不要两种都给 |
| `docker login` 超时 / 网络不通 | C4 | ACR 公网入口没放行本机出口 | P7 |
| `go mod download` 报 `proxy.golang.org … EOF` | C4 | 本机到 Go 官方代理不稳 | C4 里的 `sed` 加 GOPROXY |
| Pod `ImagePullBackOff`，事件里超时或解析失败 | C6、A2 | C3 没生效或 PrivateZone 没关联 | 看 ACR 访问控制状态 |
| Pod `ImagePullBackOff`，401 / 403 | C6、A2 | ECI 免密没生效（Q9） | C6 的拉取 Secret 做法 |
| `CreateContainerConfigError`，`couldn't find key POOL_KEY_FINGERPRINT_KEY` | A2 | Secret 是按旧版 4 项建的 | 删 Secret，按 A1 重建 5 项，再 `kubectl -n vendor-platform rollout restart deploy/vendor-newapi`，`rollout status` 成功后再 `rollout restart deploy/vendor-newapi-slave` |
| 日志 `invalid SESSION_COOKIE_TRUSTED_URL` | A2 | 可信来源占位 `${session_trusted_urls}` 没替换（用了 12-03 前替换 `${vendor_domain}` 的旧命令） | 按 A2 重新渲染 |
| 号商能登录，约 15 分钟后被踢回登录页；退出没反应；`POST /api/user/auth/refresh` 返回 `403 AUTH_ORIGIN_FORBIDDEN` | A2、CF9 | 号商用的域名不在 `SESSION_COOKIE_TRUSTED_URL` 里。TLS 在 ALB 终止，Pod 看到的 scheme 是 http，`middleware/auth_origin.go` 拿 `http://<Host>` 比不上 `https://…` 的 Origin，只能靠可信来源列表 | 把 Ingress 上每个域名都列进 `$SESSION_TRUSTED_URLS`，按 A2 先主后从重新渲染发布；见 CF9 |
| 日志 `POOL_KEY_ENCRYPTION_KEY must be the base64 encoding of 32 bytes` | A2、A5 | 文件被改过（多了换行、长度不对） | 长度应为 44；从密码库恢复原值（已加密过数据就**不能**换新的） |
| 连库失败 / `password authentication failed` | A2 | `SQL_DSN` 里的密码或 sslmode 不对；最常见是密码文件末尾带换行、或含特殊字符没做 URL 编码（12-02 美东实测） | 按 A1 的 Python 写法重建 `SQL_DSN`（去换行 + URL 编码），再按上面先主后从 `rollout restart` 两个 Deployment；Q7 的 sslmode |
| 日志里连库报 `lookup …rds-aliyun-america.rds.aliyuncs.com … i/o timeout`，时好时坏 | A2、C6 | 托管 CoreDNS 不是 Pod，后端是 VPC 里的两个地址（12-02 实测 10.88.1.125、10.88.2.139）；网络策略只放了 Pod 选择器的 53 会全挂。另一个坑：ECI 的网络策略实现里，同一网段命中两条出方向规则时只认其中一条的端口，所以 `10.88.2.0/24` 那条规则也要带 53 | 用 main 的 `40-networkpolicy.yaml`（PR #6、#7 已修）重新 apply；验证：`kubectl -n vendor-platform exec vendor-psql -- sh -c 'for i in $(seq 20); do getent hosts "$H" >/dev/null && echo ok || echo fail; done' \| sort \| uniq -c` 全是 ok |
| psql Pod `ImagePullBackOff`，镜像是 `docker.io/…` | C6 | 隔离区出不了公网，拉不到 Docker Hub | C5 用流水线转存，Pod 的 `image` 写 ACR VPC 地址 + digest |
| `must be owner of schema public` | A4 | 库 owner 不是 `newapi_app` 或版本差异 | 高权限账号执行 01 的 schema 两行 |
| `channel type is not allowed for vendor channels` | A8、V7 | 类型不在 `VENDOR_ALLOWED_CHANNEL_TYPES` | 核对 Deployment 渲染值；41、14 要 PR #2 支持（C4 检查 2） |
| `no model is mapped for this cloud type` / `models not in the pool model map for …` | A8 | 模型映射没配或 cloud_type 不对 | A6 第 4 步补映射（Q6） |
| `VENDOR_SUPPLIER_NOT_BOUND` | A6、A8 | 号商账号没绑供应商 | A6 第 3 步 |
| ALB 后端健康检查一直不健康；或 Cloudflare 部分机房稳定 504（另一些机房 200） | CF4、CF7 | 集群安全组入方向没放 3000；或网络策略只写了 `10.88.0.0/16`，ECI 放不进另一个可用区的 ALB 节点（12-02 美东实测：1b 区 ALB 回源超时） | 安全组入方向加 `10.88.0.0/16` TCP 3000（必做，CF4 之前）；用 main 的 `40-networkpolicy.yaml` 重新 apply（第 3 条已含 1b 网段）。验证：Pod 日志里 `10.88.1.x` 和 `10.88.2.x` 两个网段的 ALB 地址都有请求 |
| AlbConfig 改 `addressType` / `zoneMappings` 不生效 | CF4 | 只在创建时生效 | 删 AlbConfig 重建（ALB 会重建，DNS 名变，CF5 的 CNAME 要跟着改） |
| Cloudflare 522（连接超时） | CF7、A8 | ALB 白名单没放 Cloudflare 段、Cloudflare 段变了，或 ALB 没有 443 监听 | CF4 核对；CF8 |
| Cloudflare 521（源站拒绝） | CF7 | ALB 监听或后端不可用 | 看 ALB 监听和健康检查 |
| Cloudflare 525（SSL 握手失败） | CF7 | ALB 443 没挂证书或证书不对 | CF3、CF4 的证书项 |
| Cloudflare 526（证书无效） | CF7 | Full (strict) 下证书不含该主机名、过期，或不是 Cloudflare 认可的签发方 | 检查 CF2 的 SAN；方案 B 的证书看是否过期 |
| 号商看到 Cloudflare 拦截页（403，带 Ray ID） | A8 | WAF 或限速规则命中 | Security → Events 查规则，调阈值或加例外 |
| New API 返回 429 | A8 | New API 自带限流（360 次 / 3 分钟 / IP） | 先确认取到的是真实 IP（CF7 第 5 项）；确需更高再调 `GLOBAL_API_RATE_LIMIT` |
| 审计里的 IP 是 Cloudflare 段 | CF7 | `TRUSTED_PROXIES` 没含 Cloudflare 段，或 ALB 没开 XFF | 核对 Deployment 环境变量；ALB 监听开 XFF 追加（Q15） |

---

## 14. 待确认

| 编号 | 事项 | 怎么确认 | 不确认时怎么做 | 影响步骤 |
|---|---|---|---|---|
| Q1 | 已定（12-02）：先用测试域名 `vendor-test.fantacy.live`，挂在现有 zone `fantacy.live` 下；CF 章节按「现有 zone」做法。**12-03 定**：以后用正式域名 `vendor.newapi2.com`（zone `newapi2.com`），旧域名先并存、通知完号商再下，见 CF9 | — | — | A2、A3、CF |
| Q2 | 运维出口 IP | `curl -s https://ifconfig.me` | 连不上隔离区集群 | C1 |
| Q3 | 首批号商出口 IP（现在只用于可选的 CF6 R2） | 问号商 | 不做 R2 | CF6 |
| Q4 | 已关闭（12-02）：从 main 构建（PR #1–#4 已合入）；构建时仍跑 C4 三项检查防取错提交 | C4 的三项检查 | — | C4、A2、A6、V7 |
| Q6 | 模型映射表内容 | 你 / 产品 | 号商上不了 key | A6 |
| Q7 | PolarDB 是否开 SSL | N1 | `sslmode=disable` | A1 |
| Q9 | ECI 免密拉 ACR 是否生效 | C6 psql Pod 能不能 Ready | C6 拉取 Secret | C6 |
| Q10 | 生产集群能否拉 Docker Hub | N7 Pod 状态 | 换成 ACR 里的 psql 镜像 | N7 |
| Q11 | 云效流水线 | 以后定：代码已在 main，满足 tipsy-pipelines 对 `env=prod` 的分支要求，可以照美西 dev 的 5434293 建一条 | 先本机构建、本机 kubectl | C4、A2 |
| Q13 | 证书在数字证书管理服务里放哪个地域；AlbConfig 要的证书 ID 格式 | CF3 时看控制台；CF4 后 ALB 监听里能看到证书即对 | 先按「非中国内地」上传，ID 用详情页显示的；ALB 报证书不存在就换成 ALB 下拉里的 ID 重建 | CF3、CF4 |
| Q14 | 已核（12-02 Cloudflare API 只读）：`fantacy.live` 是 **Pro**，按 Pro 的阈值建三条限速。12-03：新域名的 zone `newapi2.com` 是 **Free**，只能建 1 条限速（登录），按 Free 列建 | — | — | CF6 |
| Q15 | ALB 是否默认在 XFF 里追加来源 IP | CF4 的 ALB 控制台核对；CF7 第 5 项 | 手动打开 | CF4、CF7 |
| Q16 | AlbConfig `aclConfig.aclEntries` 字段名是否适配集群里的 ALB Ingress Controller 版本 | apply 后在 ALB 控制台看访问控制有没有 15 条 | 在 ALB 控制台手动建访问控制策略组，填 15 段，绑到 443 监听；之后 CF8 也手动同步 | CF4、CF8 |
| Q17 | 网关命名空间、Secret 键名、是否需要 `POOL_KEY_FINGERPRINT_KEY` | 问网关同学；看 PR #2 最新契约 | A10 推迟到网关发布 | A10 |
| Q18 | 数字证书管理服务是否接受上传 Cloudflare Origin CA 证书 | CF3 上传结果 | 改用 CF2 方案 B | CF3 |
| Q19 | 上号器的调用速率 | 问号商 | Cloudflare 号商接口限速先不建；New API 自带 360 次 / 3 分钟 | CF6、CF4 |

已关闭：Q5（key_stats 按契约由 `newapi_app` 建）；Q8（美西已验网关用集群域名可行）；Q12（我方验证经 Cloudflare 做，ALB 白名单不再临时加运维 IP）。

---

## 15. 依据

| 项 | 版本 / 来源 |
|---|---|
| New API 代码 | main `6eceb5ec3`（12-02 查，PR #1–#4）；客户端 IP：`middleware/trusted_proxies.go`、`common/trusted_proxies.go`；渠道类型：`controller/supplier_channel.go`；模型映射云类型：`controller/supplier_credential.go`（`dd8a29fac`）；限流默认值：`common/init.go`；接口：`router/channel-router.go`、`router/api-router.go` |
| PG 契约 | PR #2 `docs/vendor-pool-pg-contract.md` |
| Cloudflare 回源 IP | `https://api.cloudflare.com/client/v4/ips`，2026-12-01，etag `38f79d050aa027e3be3865e495dcc9bc`，IPv4 15 段 |
| 本次本机实测（12-01，Mac，用完已清理） | K1 新脚本：7 个文件权限 600、长度 24 / 64 / 44、两把 base64 密钥解码 32 字节、密码四类字符齐全；`sql/01–03` + 新增 `sql/92` 在 `postgres:16` 上以 `newapi_app` / `gateway_ro` 实跑通过，92 两次重跑都通过、ROLLBACK 后无残留；gin v1.9.1 `ClientIP()` 在新 `TRUSTED_PROXIES` 下取到真实客户端 IP，只信 `10.88.0.0/16` 时取到 Cloudflare IP，`CF-Connecting-IP` 不起作用 |
| 没实测的 | 所有阿里云控制台操作、Cloudflare 控制台操作、ALB 的 XFF 行为与 AlbConfig 访问控制字段、Origin CA 证书上传 CAS、上号器 |

# 供应商平台隔离区 · 夜A 上线 runbook

**夜A 的终点**：首批 1 家号商能用上号器把 key 传进隔离区里的 New API。今晚网关不读这些 key。

**夜A 的范围**：官方 New API `v1.0.0-rc.52` 原版镜像（不带隔离补丁，补丁在另一条线开发，第 2 家号商接入前上），只开 1 家号商。

**起点**：隔离区 VPC `vendor-iso` 和 PolarDB PG `vendor-iso-pg` 已经建好（由另一个脚本建，NLB 和终端节点服务也在那边）。

角色：**我** = Claude（只写物料、做本地实测，不碰云上资源）；**你** = 用户（放行、生产写、生成并保管密钥）；**基础资源** = 建 VPC / PG / NLB 的那个脚本或它的负责人。

---

## 0. 先拍板（开工前要定的 4 件事）

| # | 要定什么 | 选项 | 我的推荐 | 不定会怎样 |
|---|---|---|---|---|
| D1 | **镜像仓库**：`lightspeed` 在 cn-hongkong，隔离区在 us-east-1 | A 按原决定给 `lightspeed` 加隔离区 VPC 访问；B 用一个 us-east-1 的 ACR 企业版实例（已有就用，没有就新开），加隔离区 VPC 访问 | **B**。ACR 文档写明 VPC 访问控制只能加同地域的 VPC，跨地域要用云企业网把 VPC 连起来，这和「隔离区不加入云企业网」冲突。A 大概率做不通 | 第 7 步拉不到镜像，Pod 一直 `ImagePullBackOff` |
| D2 | **集群 API Server 怎么让部署方连上** | a 绑 EIP 加访问控制白名单（你的出口 IP；以后走流水线还要加云效出口 IP）；b 只开内网（隔离区里又没有能出网的跳板，那就没人能 kubectl） | **a**，白名单只留你的出口 IP；今晚你从本机 kubectl 部署，流水线以后再接 | 第 7 步以后的所有 kubectl 都做不了 |
| D3 | **接受号商拿「管理员」角色**（原版没有号商权限点，详见附录 C） | 接受，按附录 C 收窄权限；或者不接受，今晚改成由我方 root 代录 key | 接受，同时做 D4，并给访问令牌只勾渠道权限 | 号商自己上不了 key |
| D4 | **ALB 加访问白名单**（只放行号商和我方出口 IP） | 加 / 不加 | **加**。号商账号权限偏大，入口越窄越好 | 管理后台对全网开放 |

另外两个只需要补值的占位：独立域名 `<VENDOR_DOMAIN>`、它的 HTTPS 证书。

---

## 1. 占位与 Secret 清单

### 1.1 占位

| 占位 | 含义 | 谁给 | 在哪用 |
|---|---|---|---|
| `<VENDOR_DOMAIN>` | 号商访问的独立域名（不带 `https://`） | 你 | Deployment 的 `${vendor_domain}`、Ingress、流水线 |
| `<ALB_CERT_ID>` | 该域名证书在数字证书管理服务里的证书 ID | 你 | `k8s/30-albconfig.yaml` |
| `<VSW_VENDOR_ISO_1A_ID>` / `<VSW_VENDOR_ISO_1B_ID>` | 两个交换机的 vsw ID | 基础资源 | `k8s/30-albconfig.yaml` |
| `<PG_ENDPOINT>` | PolarDB 主地址（私网域名） | 基础资源 | DSN、psql |
| `<PG_ADMIN_USER>` | PolarDB 高权限账号名 | 基础资源 | 第 6 步 |
| `<ACR_VPC_REGISTRY>` | 隔离区集群拉镜像的 ACR VPC 域名，形如 `<实例名>-registry-vpc.<地域>.cr.aliyuncs.com` | 你（D1 定了以后） | `${image}`、`${psql_image}`、流水线 |
| `<ACR_REGION>` / `<ACR_INSTANCE>` / `<ACR_PUSH_CONN>` | 推镜像的实例和云效服务连接 | 你 | 流水线 |
| `<VENDOR_ISO_CLUSTER_CONN>` | 云效里新集群的 Kubernetes 服务连接（不和 `tipsy-chat-ask` 共用凭据） | 你 | 流水线 |

### 1.2 Secret（只写名字和键名；值由你生成，不进对话、文件、工单）

| Secret（命名空间 `vendor-platform`） | 键 | 内容 | 能不能换 |
|---|---|---|---|
| `vendor-newapi-db` | `dsn` | `postgres://vendor_newapi:<密码>@<PG_ENDPOINT>:5432/vendor_newapi?sslmode=disable` | 改 PG 密码后同步改，重启 Pod |
| `vendor-newapi-app` | `session_secret` | 随机 64 位十六进制 | 换了所有人要重新登录 |
| `vendor-newapi-app` | `crypto_secret` | 随机 64 位十六进制 | **写入数据后不能换** |
| `vendor-acr-pull` | `.dockerconfigjson` | ACR 拉镜像账号 | 随时可换 |

网关只读账号 `vendor_gateway_ro` 今晚**不设密码**（不能登录），等网关接入那天再设，并写进网关那边的 Secret。

---

## 2. 步骤总览

| 步 | 做什么 | 谁 | 生产写 | 必做 |
|---|---|---|---|---|
| 0 | 核对隔离区现状（无 NAT、无 0.0.0.0/0 路由、PG 地址在 1b） | 你 / 基础资源 | 否 | 必做 |
| 1 | 建 ACK Serverless Pro 集群 | 你 | 是 | 必做 |
| 2 | 镜像仓库能被隔离区访问（按 D1） | 你 | 是 | 必做 |
| 3 | 镜像同步（新 API 原版 + psql） | 你（或流水线） | 是（写 ACR） | 必做 |
| 4 | 命名空间、网络策略 | 你 | 是 | 必做 |
| 5 | 建 Secret | 你 | 是 | 必做 |
| 6 | SQL 初始化 01、02 | 你 | 是 | 必做 |
| 7 | 部署 New API（不带入口） | 你（或流水线） | 是 | 必做 |
| 8 | New API 首次初始化（走 port-forward，不走公网） | 你 | 是 | 必做 |
| 9 | SQL 03（网关授权）+ 90 核对 | 你 | 是 | 必做（今晚网关不读，但授权留到以后会忘） |
| 10 | ALB、证书、DNS | 你 | 是 | 必做 |
| 11 | 给号商建账号、授渠道权限 | 你 | 是 | 必做 |
| 12 | 号商建访问令牌给上号器 | 号商 | 是 | 必做 |
| 13 | 冒烟：号商上 1 个 key | 号商 + 你 | 是 | 必做 |
| 14 | 出网全禁验证 | 你 | 否 | 必做 |
| 15 | 整体回滚（出问题时） | 你 | 是 | 按需 |

文件都在仓库 `Lightspeed-Intelligence/new-api` 的 `deploy/vendor-iso/` 下；下面的相对路径都以仓库根目录为准。

---

## 3. 逐步说明

### 第 0 步 核对隔离区现状

- **做什么**：确认后面的步骤依赖的前提成立。
- **在哪**：VPC 控制台（us-east-1）、PolarDB 控制台。
- **核对项**：
  1. VPC `vendor-iso` 的路由表里没有 `0.0.0.0/0` 自定义路由；「NAT 网关」「VPN 网关」「IPv6 网关」按该 VPC 过滤都为空。
  2. 云企业网的实例里搜不到这个 VPC。
  3. PolarDB `vendor-iso-pg` 的**主地址**解析出来的 IP 在 `10.88.2.0/24`（网络策略只放行这一段的 5432）。不在的话把 `k8s/40-networkpolicy.yaml` 里的 `10.88.2.0/24` 改成实际网段再用。
  4. PolarDB 白名单是 `10.88.0.0/16`；PolarDB 是否开了 SSL（决定 DSN 用 `sslmode=disable` 还是 `require`）。
- **生产写**：否。**回滚**：无。

### 第 1 步 建 ACK Serverless Pro 集群

- **在哪**：容器服务 ACK 控制台 → 集群列表 → 创建集群 → ACK Serverless 集群。
- **怎么填**：
  - 地域 美国（弗吉尼亚）us-east-1；集群规格 **Pro 版**（网络策略组件只支持 Pro）。
  - 专有网络 `vendor-iso`；交换机 `vendor-iso-1a`、`vendor-iso-1b`。
  - **取消勾选「配置 SNAT」**。勾着的话，VPC 里没有 NAT 时它会自动建一个，隔离区就能出网了。
  - Service CIDR 选一个不和 `10.88.0.0/16` 重叠的段（如 `172.21.0.0/20`）。
  - API Server：按 D2，绑定 EIP，建好后到「集群信息 → 基本信息 → API Server 访问控制」只放行你的出口 IP。
  - 组件：勾选 **ALB Ingress**；安装 **Poseidon** 并勾「为 ACS/ECI 实例启用 NetworkPolicy」；不装 Nginx Ingress。日志组件要装的话只走内网端点。
- **建完做一个防呆标记**（流水线靠它认集群，防止 kubeconfig 指错）：
  ```bash
  kubectl create configmap vendor-iso-cluster-marker -n kube-public --from-literal=cluster=vendor-iso
  ```
- **怎么验**：`kubectl get ns` 能返回；VPC 控制台 NAT 网关列表仍为空；组件管理里 Poseidon、ALB Ingress Controller 状态为「运行中」。
- **装不上 Poseidon 时**：跳过 `k8s/40-networkpolicy.yaml`，改用附录 B 的 ECI 专用安全组。
- **生产写**：是。**回滚**：删除集群（删除时勾选一并删除它创建的资源）。

### 第 2 步 让隔离区能访问镜像仓库（按 D1）

- **方案 B（推荐）**：
  1. 在 us-east-1 找到或新开一个 ACR 企业版实例；开通云解析 PrivateZone。
  2. 实例 → 仓库管理 → 访问控制 → 专有网络 → 添加专有网络：选 `vendor-iso`、交换机任选其一。VPC 访问控制有配额，初始可能为 0，要先买配额。
  3. 建命名空间 `vendor-iso`，仓库 `new-api`、`postgres`（或打开命名空间的「自动创建仓库」）。
  4. 实例的公网访问只放行推镜像那台机器或云效的出口 IP。
  5. 给隔离区建一个**只读**的拉取账号（实例 → 访问凭证；或 RAM 子账号只授该命名空间的拉取权限），用于 `vendor-acr-pull`。
- **方案 A（原决定）**：`lightspeed` → 访问控制 → 专有网络 → 添加，看能不能选到 us-east-1 的 `vendor-iso`。选不到就回到 B。
- **怎么验**：访问控制里该 VPC 状态从「创建中」变成「已生效」；实例的 VPC 域名即 `<ACR_VPC_REGISTRY>`。真正能不能拉，在第 7 步看 Pod 事件。
- **生产写**：是。**回滚**：在访问控制里删除该 VPC。

### 第 3 步 镜像同步

上游镜像已核实（2026-12-01）：`calciumion/new-api:v1.0.0-rc.52` 的多架构索引 digest 是
`sha256:3015ce453f9a0cc1b4f332e145b5006a813f0b9a03e7c7573fde9a6ae528f015`。
本机 `docker pull` 实拉得到这个值，和上游发布流水线（QuantumNous/new-api run 46042739742）推送日志里的一致。

- **今晚最快：从一台能上外网的机器手工同步**（你的电脑即可）：
  ```bash
  SRC=calciumion/new-api@sha256:3015ce453f9a0cc1b4f332e145b5006a813f0b9a03e7c7573fde9a6ae528f015
  DST=<ACR 公网域名>/vendor-iso/new-api:v1.0.0-rc.52
  docker login <ACR 公网域名>          # 交互输入密码，不要用 -p
  docker pull --platform linux/amd64 "$SRC"
  docker tag "$SRC" "$DST" && docker push "$DST"
  PSQL_SRC=postgres@sha256:f9a7b9ebf6f56201f949db745e47bc423c0f0f8294bafe991cc10bf74b029657
  docker pull --platform linux/amd64 "$PSQL_SRC"
  docker tag "$PSQL_SRC" <ACR 公网域名>/vendor-iso/postgres:16 && docker push <ACR 公网域名>/vendor-iso/postgres:16
  ```
- **以后走流水线**：`deploy/vendor-iso/pipeline.yaml` 第一阶段用 `image/*.Dockerfile`（只有一行按 digest 写死的 `FROM`）构建并推送。登记方法见文件头注释。
- **怎么验**：ACR 控制台里 `vendor-iso/new-api` 有 tag `v1.0.0-rc.52`，镜像架构为 amd64。
- **生产写**：是（写 ACR）。**回滚**：删除该 tag。

### 第 4 步 命名空间与网络策略

```bash
kubectl apply -f deploy/vendor-iso/k8s/00-namespace.yaml
kubectl apply -f deploy/vendor-iso/k8s/40-networkpolicy.yaml   # 第 1 步装不上 Poseidon 就跳过，改用附录 B
```
- **策略内容**：命名空间默认进出全拒；`vendor-newapi` 和一次性 `vendor-psql` 只出到 `10.88.2.0/24:5432` 和集群 DNS；New API 只接受来自 `10.88.0.0/16`（ALB 回源）和 `100.64.0.0/10`（负载均衡健康检查常用段，ALB 是否用它未实测）的 3000 端口。
- **为什么策略里没放行 ACR**：Pod 里的进程不需要访问 ACR，镜像由 ECI 在容器启动前拉。网络策略是否也管到 ECI 拉镜像这一步，我没实测；第 7 步 Pod 能起来就说明不受影响，起不来看事件里是不是拉镜像超时。
- **怎么验**：`kubectl -n vendor-platform get networkpolicy` 能看到 3 条。
- **生产写**：是。**回滚**：`kubectl delete -f deploy/vendor-iso/k8s/40-networkpolicy.yaml`。

### 第 5 步 建 Secret（你做，值不经过任何人）

PG 账号密码用 `openssl rand -hex 24` 生成（十六进制，DSN 里不用转义）。下面命令里的值都不进命令行参数（`printf`、`read` 是 shell 内建命令）。

```bash
umask 077; d=$(mktemp -d "$HOME/vendor-iso-secrets.XXXXXX")

# 1) 会话与加密密钥
openssl rand -hex 32 > "$d/session_secret"
openssl rand -hex 32 > "$d/crypto_secret"
kubectl -n vendor-platform create secret generic vendor-newapi-app \
  --from-file=session_secret="$d/session_secret" --from-file=crypto_secret="$d/crypto_secret"

# 2) DSN（第 6 步给 vendor_newapi 设的那个密码）
read -rs -p 'vendor_newapi 的密码: ' PW; echo
printf 'postgres://vendor_newapi:%s@%s:5432/vendor_newapi?sslmode=disable' "$PW" '<PG_ENDPOINT>' > "$d/dsn"; unset PW
kubectl -n vendor-platform create secret generic vendor-newapi-db --from-file=dsn="$d/dsn"

# 3) ACR 拉取凭据
python3 - "$d/dockerconfig.json" <<'EOF'
import base64, getpass, json, sys
srv = input('ACR VPC 域名: ').strip(); user = input('ACR 拉取账号: ').strip(); pw = getpass.getpass('ACR 密码: ')
auth = base64.b64encode(f'{user}:{pw}'.encode()).decode()
open(sys.argv[1], 'w').write(json.dumps({'auths': {srv: {'auth': auth}}}))
EOF
kubectl -n vendor-platform create secret generic vendor-acr-pull \
  --type=kubernetes.io/dockerconfigjson --from-file=.dockerconfigjson="$d/dockerconfig.json"

# 清理本地副本（macOS 用 rm -P，Linux 用 shred -u）
rm -P "$d"/* 2>/dev/null || shred -u "$d"/*; rmdir "$d"
```
- `session_secret` / `crypto_secret` 另存一份到团队密码库：`crypto_secret` 丢了，已加密的数据就解不开了。
- 第 6 步还没设密码的话，先做第 6 步再回来建 `vendor-newapi-db`。
- **怎么验**：`kubectl -n vendor-platform describe secret vendor-newapi-app vendor-newapi-db vendor-acr-pull`，只显示键名和字节数：`session_secret`、`crypto_secret` 各 64 字节，`dsn` 非 0。
- **生产写**：是。**回滚**：`kubectl -n vendor-platform delete secret <名字>`。

### 第 6 步 SQL 初始化 01、02

PG 只对 `10.88.0.0/16` 开白名单，没有跳板机，所以在集群里临时起一个带 psql 的 Pod 连过去。

```bash
sed 's#${psql_image}#<ACR_VPC_REGISTRY>/vendor-iso/postgres:16#' deploy/vendor-iso/k8s/90-psql-pod.yaml | kubectl apply -f -
kubectl -n vendor-platform wait pod/vendor-psql --for=condition=Ready --timeout=300s
# 去掉 01 里的密码占位，改成在 psql 里用 \password 交互输入（密码不落文件、不进 SQL 历史）
sed "s/ PASSWORD '<由执行人生成，存入 Secret>'//" deploy/vendor-iso/sql/01_roles_and_db.sql > /tmp/01.nopw.sql
kubectl -n vendor-platform cp /tmp/01.nopw.sql vendor-psql:/tmp/01.sql
kubectl -n vendor-platform cp deploy/vendor-iso/sql/02_key_stats.sql vendor-psql:/tmp/02.sql
kubectl -n vendor-platform cp deploy/vendor-iso/sql/03_gateway_grants.sql vendor-psql:/tmp/03.sql
kubectl -n vendor-platform cp deploy/vendor-iso/sql/90_verify.sql vendor-psql:/tmp/90.sql

# 用高权限账号（交互输密码）
kubectl -n vendor-platform exec -it vendor-psql -- psql "host=<PG_ENDPOINT> port=5432 user=<PG_ADMIN_USER> dbname=postgres"
#   postgres=> \i /tmp/01.sql
#   postgres=> \password vendor_newapi        -- 输入第 5 步要用的那个密码，两次
#   postgres=> \q
# 以 vendor_newapi 建 key_stats
kubectl -n vendor-platform exec -it vendor-psql -- psql "host=<PG_ENDPOINT> port=5432 user=vendor_newapi dbname=vendor_newapi" -f /tmp/02.sql
```
- `vendor_gateway_ro` 今晚不执行 `\password`，没有密码就登录不了。
- PolarDB 上 `GRANT vendor_newapi TO CURRENT_USER WITH SET TRUE` 若报权限错误：改在 PolarDB 控制台「账号管理」建这两个普通账号、「数据库管理」建库 `vendor_newapi` 并把所有者选成 `vendor_newapi`，然后跳过 01，从 02 继续。
- psql Pod 留着给第 9 步用，第 9 步后删。
- **怎么验**：01 每条都返回 `CREATE ROLE / GRANT ROLE / CREATE DATABASE / REVOKE / GRANT`；02 返回 `CREATE TABLE`。
- **生产写**：是。**回滚**：`sql/99_rollback.sql`（删库删账号，要你批）。

### 第 7 步 部署 New API（先不建入口）

今晚从你本机部署：
```bash
mkdir -p /tmp/vendor-iso-render
sed -e 's#${image}#<ACR_VPC_REGISTRY>/vendor-iso/new-api:v1.0.0-rc.52#g' \
    -e 's#${vendor_domain}#<VENDOR_DOMAIN>#g' \
    deploy/vendor-iso/k8s/10-deployment.yaml > /tmp/vendor-iso-render/10-deployment.yaml
grep -n '\${' /tmp/vendor-iso-render/10-deployment.yaml && echo '还有没替换的变量' || true
kubectl apply -f /tmp/vendor-iso-render/10-deployment.yaml -f deploy/vendor-iso/k8s/20-service.yaml
kubectl -n vendor-platform rollout status deploy/vendor-newapi --timeout=600s
```
以后走流水线：第三阶段做同样的事（只动命名空间、Deployment、Service），并先检查集群标记。

- **为什么是 1 副本**：见附录 A。
- **怎么验**：
  - Pod `Running` 且 `1/1 Ready`。
  - `kubectl -n vendor-platform logs deploy/vendor-newapi | head -20` 有 `using PostgreSQL as database`、`database migration started`、`system is not initialized and no root user exists`，没有 `FATAL`。
  - 起不来时 `kubectl -n vendor-platform describe pod -l app=vendor-newapi` 看事件：拉镜像失败回第 2 步；`invalid SESSION_COOKIE_TRUSTED_URL` 说明域名变量没替换。
- **生产写**：是。**回滚**：`kubectl -n vendor-platform rollout undo deploy/vendor-newapi`；首次部署失败就 `kubectl -n vendor-platform delete deploy/vendor-newapi svc/vendor-newapi`。

### 第 8 步 New API 首次初始化（入口没建之前做完）

**为什么必须先做这一步再建 ALB**：原版 New API 首次启动后，谁先调用 `/api/setup` 谁就成了 root。入口一开，公网上的任何人都可能抢先。

另开一个终端保持端口转发：
```bash
kubectl -n vendor-platform port-forward deploy/vendor-newapi 13000:3000
```
在原终端执行（全部在本地实测过，见附录 D）：
```bash
B=http://127.0.0.1:13000; umask 077; d=$(mktemp -d "$HOME/vendor-iso-init.XXXXXX")
curl -s $B/api/setup        # 期望 "status":false,"root_init":false,"database_type":"postgres"

# 1) 建 root（用户名不超过 12 个字符，不要叫 root）
read -rs -p 'root 密码（存进密码库）: ' ROOT_PW; echo; export ROOT_PW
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
| `monitor_setting.auto_test_channel_enabled` | false | 关定时测试渠道（另有环境变量 `CHANNEL_TEST_ENABLED=false` 强制覆盖） | false |
| `AutomaticDisableChannelEnabled` | false | 关失败自动禁用渠道 | false |
| `AutomaticEnableChannelEnabled` | false | 关测试成功自动启用 | false |
| `DrawingEnabled` / `TaskEnabled` / `TaskPluginEnabled` | false | 关绘图和异步任务（夜A 不中转） | true |
| `ServerAddress` | `https://<VENDOR_DOMAIN>` | 站点地址 | 空 |

环境变量里另外关了两个会主动访问上游的后台任务：`CHANNEL_UPSTREAM_MODEL_UPDATE_TASK_ENABLED=false`（上游模型更新检测，代码默认 true）、`UPDATE_TASK=false`（异步任务轮询，代码默认 true）。定时余额更新只在设了 `CHANNEL_UPDATE_FREQUENCY` 时开，这里没设。

- **怎么验**：
  - `curl -s $B/api/setup` 返回 `"status":true`。
  - `curl -s -H @"$d/root.hdr" $B/api/option/` 里上表各键都是目标值。
  - 注册接口被拒：`curl -s -X POST $B/api/user/register -H 'Content-Type: application/json' --data-binary '{"username":"probe1","password":"Probe-12345678"}'` 返回 `New user registration has been disabled by administrator`。
- `"$d/root.hdr"` 留到第 11 步用完再删（`rm -P "$d"/*; rmdir "$d"`）。
- **生产写**：是。**回滚**：option 改回原值；要重来就 `sql/99_rollback.sql` 后从第 6 步重做。

### 第 9 步 网关授权与核对（SQL 03、90）

`channels` 表在第 7 步 New API 启动时才建，所以 03 放在这里。
```bash
kubectl -n vendor-platform exec -it vendor-psql -- psql "host=<PG_ENDPOINT> port=5432 user=vendor_newapi dbname=vendor_newapi" -f /tmp/03.sql
kubectl -n vendor-platform exec -it vendor-psql -- psql "host=<PG_ENDPOINT> port=5432 user=vendor_newapi dbname=vendor_newapi" -f /tmp/90.sql
kubectl -n vendor-platform delete pod vendor-psql
```
- **怎么验**：90 输出 14 行，每行 `expected` 等于 `actual`（网关账号对 `channels` 只有 SELECT；对 `key_stats` 有 SELECT/INSERT/UPDATE、没有 DELETE；对其他表一律没有权限）。
- **生产写**：是。**回滚**：`REVOKE ALL ON channels, key_stats FROM vendor_gateway_ro;`

### 第 10 步 ALB、证书、DNS

1. **证书**：数字证书管理服务里上传或签发 `<VENDOR_DOMAIN>` 的证书，记下证书 ID → `<ALB_CERT_ID>`。ALB 只能用和它同地域可用的证书，选 us-east-1。
2. **ALB 实例与 443 监听**：替换 `k8s/30-albconfig.yaml` 里的 3 个占位（D4 选了白名单就去掉 `aclConfig` 的注释，填出口 IP），然后 apply。`addressType`、`zoneMappings` 建了就改不了，填错只能删掉重建。
3. **入口规则**：替换 `k8s/31-ingress.yaml` 里的 `<VENDOR_DOMAIN>`，然后 apply。
   ```bash
   sed -e 's#<VSW_VENDOR_ISO_1A_ID>#vsw-xxxx#' -e 's#<VSW_VENDOR_ISO_1B_ID>#vsw-yyyy#' -e 's#<ALB_CERT_ID>#证书ID#' \
       deploy/vendor-iso/k8s/30-albconfig.yaml > /tmp/vendor-iso-render/30-albconfig.yaml
   sed -e 's#<VENDOR_DOMAIN>#你的域名#' deploy/vendor-iso/k8s/31-ingress.yaml > /tmp/vendor-iso-render/31-ingress.yaml
   grep -n '<' /tmp/vendor-iso-render/3*.yaml && echo '还有占位没替换' || true
   kubectl apply -f /tmp/vendor-iso-render/30-albconfig.yaml
   kubectl get albconfig vendor-iso-alb -o yaml | grep -i dnsname   # 记下 ALB 域名；字段名以实际输出为准，也可在 ALB 控制台看「DNS 名称」
   kubectl apply -f /tmp/vendor-iso-render/31-ingress.yaml
   ```
4. **DNS**：在域名解析里加 CNAME：`<VENDOR_DOMAIN>` → 上一步的 ALB 域名。
- **怎么验**：
  - `curl -s https://<VENDOR_DOMAIN>/api/status` 返回 `"success":true`，证书链正常（不加 `-k`）。
  - `curl -s -m 5 http://<VENDOR_DOMAIN>/` 连不上（不开 80）。
  - ALB 控制台里后端服务器组健康检查为「正常」。如果一直不健康，先看是不是网络策略挡了健康检查来源（`k8s/40-networkpolicy.yaml` 第 3 条），按 ALB 控制台显示的回源地址段补上。
  - 开了白名单：从白名单外的出口访问应被拒。
- **生产写**：是。**回滚**：删 DNS 记录 → `kubectl delete -f 31-ingress.yaml -f 30-albconfig.yaml`（ALB 实例随 AlbConfig 删除）。

### 第 11 步 给号商建账号、授渠道权限

原版 New API 的渠道接口都要求「管理员」角色（普通用户进不了 `/api/channel`），所以号商账号只能建成管理员，再用权限覆盖收窄。完整的可见范围和风险见附录 C。

接着第 8 步的同一个终端（要用到 `$d/root.hdr` 和 `ROOT_PW`；port-forward 或公网域名都可以，下面用公网）：
```bash
B=https://<VENDOR_DOMAIN>
read -rs -p '号商初始密码（线下单独交给号商）: ' VENDOR_PW; echo; export VENDOR_PW
# 建管理员要先过一次密码复核，拿一次性凭证
python3 -c 'import json,os;print(json.dumps({"method":"password","scope":"admin.user.create","context":{"role":10},"password":os.environ["ROOT_PW"]}))' \
  | curl -s -X POST -H @"$d/root.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/verify \
  | python3 -c 'import sys,json;print("X-Security-Proof: "+json.load(sys.stdin)["data"]["proof_token"])' > "$d/proof.hdr"
python3 -c '
import json,os
print(json.dumps({"username":"vendor01","display_name":"<号商名>","password":os.environ["VENDOR_PW"],"role":10,
  "admin_permissions":{"channel":{"read":True,"write":True,"sensitive_write":True,"operate":False,"secret_view":False}}}))' \
  | curl -s -X POST -H @"$d/root.hdr" -H @"$d/proof.hdr" -H 'Content-Type: application/json' --data-binary @- $B/api/user/; echo
unset ROOT_PW VENDOR_PW; rm -P "$d"/*; rmdir "$d"
```

| 渠道权限点 | 授予 | 理由 |
|---|---|---|
| `channel.read` 查看渠道（不含 key） | 是 | 上号器要看到自己传过的渠道 |
| `channel.write` 改模型、分组等非敏感项 | 是 | 上号器可能要改模型列表 |
| `channel.sensitive_write` 新建渠道、改 key 和 base_url、删除渠道 | 是 | 上 key 就是新建渠道；管理员默认没有这一项 |
| `channel.operate` 测试渠道、查余额、启停 | 否 | 测试会向上游发请求；启停留给我方 |
| `channel.secret_view` 看完整 key | 否 | 另外取 key 的接口本身只允许 root |

- 用户名不超过 12 个字符。初始密码线下交给号商，请号商首次登录改密码并开两步验证。
- **怎么验**：用号商账号登录后台，渠道页能进；「测试」按钮返回权限不足；系统设置页进不去。
- **生产写**：是。**回滚**：root 在用户管理里禁用或删除 `vendor01`。

### 第 12 步 号商为上号器建访问令牌

- **号商操作**：登录 `https://<VENDOR_DOMAIN>` → 个人设置里的访问令牌 → 新建：权限只勾「渠道」下的查看、编辑渠道路由、编辑敏感渠道设置（即 `channel:read`、`channel:write`、`channel:sensitive_write`），有效期 7–30 天。新建时要再输一次密码。令牌只显示一次，号商自己填进上号器。
- **调用方式**：请求头 `Authorization: Bearer <令牌>`。上号器的具体配置以上号器自己的说明为准（我没见过这个工具，未核实）。
- **本地实测的边界**：这种令牌调 `/api/user/`、`/api/log/`、`/api/option/`、取 key、测试渠道都返回 403；调新建渠道成功。
- **生产写**：是。**回滚**：号商或 root 在访问令牌列表里撤销。

### 第 13 步 冒烟：号商上 1 个 key

1. 号商用上号器传 1 个 key。
2. 你用 root 登录后台确认：渠道列表多了这一条，名称、类型、模型对得上；状态没有被系统改成「自动禁用」。
3. 确认没有发生测活：渠道详情里「最后测试时间」为空；`kubectl -n vendor-platform logs deploy/vendor-newapi --since=30m | grep -iE 'test channel|auto.?disable'` 没有输出。
4. （可选）确认网关以后能读到：等网关接入那天用 `vendor_gateway_ro` 执行 `SELECT id, name, type, status FROM channels;`（不要查 `key` 列）。
- **生产写**：是（号商写入）。**回滚**：root 删除该渠道。

### 第 14 步 出网全禁验证

控制台侧（第 0 步做过的再看一遍，集群建完后最容易变）：VPC 里仍然没有 NAT 网关；路由表没有 `0.0.0.0/0`；ECI 实例没有绑 EIP（ECI 控制台看 Pod 对应实例的公网 IP 为空）；VPC 不在云企业网里。

Pod 侧（镜像自带 `wget`）：
```bash
P=deploy/vendor-newapi; N=vendor-platform
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null https://www.aliyun.com; echo "公网域名 exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null http://1.1.1.1; echo "公网 IP exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null https://oss-us-east-1-internal.aliyuncs.com; echo "OSS 内网端点 exit=$?"'
kubectl -n $N exec $P -- sh -c 'wget -q -T 5 -O /dev/null http://100.100.100.200/latest/meta-data/; echo "元数据服务 exit=$?"'
```
- **期望**：4 条都是非 0（超时或拒绝）。前两条失败说明没有公网路径；后两条失败说明网络策略生效（没有策略时阿里云内网端点 `100.64.0.0/10`、`100.100.x.x` 是通的）。
- **已知残留（不在今晚范围）**：Pod 能通过集群 DNS 解析公网域名，理论上存在 DNS 隧道外传的可能。要堵需要给 VPC 配云防火墙 DNS 防护或 PrivateZone 只解析白名单，单独评估。
- **生产写**：否。**回滚**：无。

### 第 15 步 整体回滚

按建的倒序，每一步都要你确认：

| 顺序 | 动作 | 不可逆 |
|---|---|---|
| 1 | 删 DNS 记录（先切断号商入口） | 否 |
| 2 | `kubectl delete -f 31-ingress.yaml -f 30-albconfig.yaml`（ALB 一起删） | 否 |
| 3 | `kubectl -n vendor-platform scale deploy/vendor-newapi --replicas=0` | 否 |
| 4 | 要保留号商已上的 key：到此为止，库不动 | — |
| 5 | 彻底放弃：`sql/99_rollback.sql`（删库删账号） | **是** |
| 6 | `kubectl delete ns vendor-platform` | 是（Secret 一起删） |
| 7 | 删除 ACK Serverless 集群；ACR 访问控制删除该 VPC | 是 |

---

## 附录 A 多副本：为什么先 1 个，升到 2 个要满足什么

结论：今晚 1 副本。New API 多副本**不要求 Redis**，但要求 `SESSION_SECRET`、`CRYPTO_SECRET` 各副本一致，并且要想清楚 master 放几个。

| 问题 | 源码依据（v1.0.0-rc.52） | 对我们的影响 |
|---|---|---|
| `NODE_TYPE` | `common/init.go:91`：`NODE_TYPE != "slave"` 就是 master。只有 master 跑数据库迁移（`model/main.go:215`）、重置内置角色权限（`service/authz/enforcer.go:34`）、系统定时任务（`service/system_task.go:125`）、令牌刷新、订阅重置、登录会话清理等 | 1 副本时它就是 master。升多副本推荐 1 个 master + N 个 slave（另建一个 Deployment，设 `NODE_TYPE=slave`）。代码也支持多个 master（定时任务用数据库租约去重），但其余 master 任务会多跑 |
| `SESSION_SECRET` | `common/constants.go:35`：不设就是每个进程启动时随机生成的 UUID；登录令牌靠它签名 | 不一致的话，A 副本签发的登录在 B 副本失效。已经从 Secret 注入，满足 |
| `CRYPTO_SECRET` | `common/init.go:62-66`：不设就等于 `SESSION_SECRET` | 必须一致且不能换。已单独从 Secret 注入，满足 |
| Redis | `common/redis.go:25`：不设 `REDIS_CONN_STRING` 就不启用。配置、渠道、权限的变更靠数据库版本号轮询同步（`service/node_sync.go:20`，每 3 秒），另有每 60 秒的全量重载 | 不是必需。没有 Redis 时限流是每个副本各算各的（总上限 ≈ 单副本上限 × 副本数），用户和会话缓存也在各副本内存里 |
| 数据库连接 | 默认 `SQL_MAX_OPEN_CONNS=1000`（`model/main.go:212`） | 已压到 20；`vendor_newapi` 账号 `CONNECTION LIMIT 60`，最多撑 2 个副本加运维余量 |

**为什么今晚 1 个就够**：夜A 的使用者是 1 家号商在后台上 key，流量是人工操作量级；网关以后直接读 PG，不经过 New API，New API 重启几十秒不影响网关。1 副本也避免了多 master 的额外问题。

**升到 2 副本的条件（同时满足）**：
1. 有了可用性要求（比如多家号商同时上 key，或隔离补丁上线后号商依赖后台看 key 状态）。
2. 新增一个 `NODE_TYPE=slave` 的 Deployment（或接受 2 个 master），两个 Deployment 共用同一组 Secret。
3. 副本分到 1a、1b 两个可用区（拓扑分布约束），加 PodDisruptionBudget。
4. 核对连接预算：每副本 20 × 副本数 ≤ 60 − 运维预留。
5. 需要全局一致的限流时再加 Redis（隔离区里另建，同样不出网）。

## 附录 B 不支持 NetworkPolicy 时：ECI 专用安全组

在 VPC `vendor-iso` 建安全组 `sg-vendor-newapi-pod`（普通安全组），**删掉默认的出方向全放行**，规则如下：

| 方向 | 协议:端口 | 对端 | 用途 |
|---|---|---|---|
| 出 | TCP 5432 | 10.88.2.0/24 | PolarDB |
| 出 | UDP/TCP 53 | 100.100.2.136/32、100.100.2.138/32 | VPC DNS（ECI 用安全组时可能绕过 CoreDNS 直接问 VPC DNS，未实测） |
| 出 | TCP 443 | ACR VPC 访问地址所在交换机网段 | 拉镜像（第 2 步占用的那个 IP） |
| 出 | TCP 443 | 100.64.0.0/10 | OSS 内网（ACR 镜像层存在 OSS）。放开后 OSS 内网端点可达，有外传到他人 bucket 的残留风险 |
| 入 | TCP 3000 | 10.88.0.0/16、100.64.0.0/10 | ALB 回源与健康检查 |

然后在 `k8s/10-deployment.yaml` 去掉 `k8s.aliyun.com/eci-security-group` 那行的注释并填安全组 ID，重新部署。第 14 步的 OSS 那条预期会变成「通」，记录下来即可。

## 附录 C 号商在原版 New API 里能看到什么、能做什么（夜A 风险）

依据：`router/channel-router.go:42`（渠道接口要求管理员）、`service/authz/resources_channel.go`（渠道 5 个权限点，管理员默认有查看、操作、编辑，没有敏感编辑和看 key）、`router/api-router.go:154` 等（其余后台接口只看是否管理员，原版不能逐项收回）。下表除「能删渠道」外都在本地实测过。

| 类别 | 号商（管理员 + 附录里的覆盖） | 风险与对策 |
|---|---|---|
| 渠道 | 能看**全部**渠道的名称、模型、分组、状态、base_url；看不到 key；能新建、改 key、删除任意渠道（含「删除所有已禁用渠道」） | 原版没有「只看自己的」。夜A 只有 1 家号商，**隔离区 New API 里不要放任何我方或其他号商的渠道**。第 2 家号商前必须上隔离补丁 |
| 用户 | 能看所有用户列表（含 root 的用户名）、新建和禁用普通用户、调整普通用户额度；不能建管理员、不能动 root | 注册已关；号商建出来的用户在夜A 没用处（出网全禁，转发不了）。root 定期看用户列表 |
| 日志与看板 | 能看全站使用日志和统计 | 夜A 没有转发流量，日志基本为空 |
| 兑换码、分组、模型元数据 | 管理员默认可管理 | 夜A 不用这些功能，影响面在隔离区内 |
| 系统设置 | 进不去（root 专属） | — |
| 访问令牌 | 可以给自己建令牌，范围不超过自己的权限 | 第 12 步只勾渠道三项；有效期 7–30 天 |

缓解：D4 的 ALB 白名单；号商开两步验证；root 每天看一次渠道列表和用户列表。

## 附录 D 本地实测记录（2026-12-01，Mac 本机 Docker，用完已清理）

环境：社区版 `postgres:16`（16.15），另建一个非超级用户 `CREATEROLE CREATEDB` 账号模拟 PolarDB 高权限账号；`calciumion/new-api:v1.0.0-rc.52`（同一索引 digest，本机是 arm64 子镜像）。

| 项 | 结果 |
|---|---|
| 01 用模拟高权限账号执行；去掉密码的版本 + 事后改密码 | 通过；库 owner 为 `vendor_newapi` |
| 02 以 `vendor_newapi` 执行 | 通过 |
| New API 以 `vendor_newapi` 启动，AutoMigrate 建表（public 下共 39 张，含 key_stats） | 通过；重启后第二次启动正常 |
| 03 + 90 核对 | 14 项全部符合；网关账号插入/更新 `key_stats` 成功，删除 `key_stats`、改 `channels`、读 `users`、建表均被拒 |
| `/api/status` 作探针 | 返回 200，不依赖数据库 |
| 第 8 步 setup、登录、改 option、注册被拒 | 通过 |
| 第 11 步建管理员 + 渠道权限覆盖 | 通过；数据库里生成 `operate` 拒绝、`sensitive_write` 允许两条覆盖 |
| 第 12 步令牌：渠道三项；用它新建渠道（假 key） | 新建成功；用户、日志、设置、取 key、测试渠道均 403 |
| 号商会话权限 | 测试渠道被拒、系统设置被拒；用户列表和日志**可见**（附录 C） |
| `SESSION_COOKIE_TRUSTED_URL` 未替换 | 进程立即退出（exit 1），符合预期 |
| 清单校验 | kubeconform（Kubernetes 1.33 schema，严格模式）9 个资源通过，AlbConfig 是 CRD 跳过；本机 `kubectl --dry-run=client` 离线跑不了（需要连 API Server），没用 |
| 流水线 | 部署脚本用假 kubectl 跑通、占位未替换时会停；tipsy-pipelines 的 pipelint 只报两条占位错误（集群连接未登记、审批人 ID 是占位） |

**没有实测的**：PolarDB 上的 SQL 行为；ACK Serverless、ECI、Poseidon 网络策略、ALB 注解与健康检查来源段；ACR 跨地域访问；云效步骤本身；上号器。

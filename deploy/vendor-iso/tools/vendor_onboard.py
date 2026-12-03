#!/usr/bin/env python3
"""号池平台（美东 New API）：给一家供应商开号、出上 Key 文档、核对。

用法：
  vendor_onboard.py plan   <代号> <名称>     只读：看平台上有没有这家、差哪几步
  vendor_onboard.py apply  <代号> <名称>     建供应商 → 建号商账号 → 绑定（已有的步骤自动跳过，可重复跑）
  vendor_onboard.py doc    <代号> <名称>     在飞书文件夹里建「号池平台账号与上 Key 说明｜<名称>」
  vendor_onboard.py verify <代号>            用新账号登录 1 次，核对身份和权限后退出
  vendor_onboard.py list                     只读：列出全部供应商和各家 Key 数
  vendor_onboard.py models                   只读：列出模型映射（按云、模型汇总）
  vendor_onboard.py model-add <云> <区域> <模型> <上游模型名> <输出倍率>
                                             新增一行模型映射。云：aws / azure / gcp / anthropic；区域：* 或 us-east-1 这种
  vendor_onboard.py key-models <Key 编号> <模型列表>
                                             改一把 Key 的模型，例如 claude-sonnet-5-5,claude-opus-5-5

代号：小写字母、数字、- 或 _，2–20 位，同时用作号商的登录用户名。

环境变量（都有默认值）：
  NEWAPI_BASE        平台地址，默认 https://vendor.newapi2.com
  NEWAPI_ROOT_ENV    root 账号文件，默认 ~/vendor-iso-secrets/newapi-root.env（权限 600），两行：
                     NEWAPI_ROOT_USER=...  和  NEWAPI_ROOT_PW=...
  VENDOR_ACCOUNT_DIR 号商初始密码落盘目录，默认 ~/vendor-iso-secrets/vendor-accounts（700 目录、600 文件）
  VENDOR_DOC_FOLDER  飞书文件夹 token，默认 GIoUfvlaalu67Nd1ZYLcSnb8nuf

密码只在进程内生成，写进 600 文件和飞书文档（经 stdin 交给 lark-cli），不打印、不进命令行参数。
"""
import hashlib, html, json, os, re, secrets, subprocess, sys, time, urllib.error, urllib.request

BASE = os.environ.get("NEWAPI_BASE", "https://vendor.newapi2.com").rstrip("/")
ROOT_ENV = os.path.expanduser(os.environ.get("NEWAPI_ROOT_ENV", "~/vendor-iso-secrets/newapi-root.env"))
ACC = os.path.expanduser(os.environ.get("VENDOR_ACCOUNT_DIR", "~/vendor-iso-secrets/vendor-accounts"))
FOLDER = os.environ.get("VENDOR_DOC_FOLDER", "GIoUfvlaalu67Nd1ZYLcSnb8nuf")
# 不带浏览器样式的 User-Agent 时，Python 默认值会被 Cloudflare 拦（403，error code: 1010）。
UA = "Mozilla/5.0 (Macintosh) vendor-onboard"
# 并存期：新域名上的退出接口被来源校验拒绝（403）时，改从旧域名退出，保证不留会话。
LOGOUT_FALLBACK = os.environ.get("NEWAPI_LOGOUT_FALLBACK", "https://vendor-test.fantacy.live")
ALPHA = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789"
CODE_RE = re.compile(r"^[a-z0-9][a-z0-9_-]{1,19}$")
_root_token = None


def http(base, method, path, body=None, token=None, tries=4):
    """返回 (状态码, JSON)。网络错误（超时、连接被断）重试；HTTP 错误不重试。"""
    headers = {"Content-Type": "application/json", "User-Agent": UA, "Origin": base}
    if token:
        headers["Authorization"] = "Bearer " + token
    data = None if body is None else json.dumps(body).encode()
    last = ""
    for _ in range(tries):
        try:
            r = urllib.request.urlopen(urllib.request.Request(base + path, method=method, data=data, headers=headers), timeout=25)
            return r.status, json.load(r)
        except urllib.error.HTTPError as e:
            try:
                return e.code, json.load(e)
            except Exception:
                return e.code, {}
        except Exception as e:  # 超时、读不完整、TLS 握手失败
            last = type(e).__name__
            time.sleep(2)
    return 0, {"message": "网络失败：" + last}


def root_login():
    global _root_token
    if not os.path.exists(ROOT_ENV):
        sys.exit(f"找不到 root 账号文件 {ROOT_ENV}。向赵明星要账号后按文件头的格式写进去，权限设成 600。")
    env = dict(l.split("=", 1) for l in open(ROOT_ENV).read().splitlines() if "=" in l)
    # 登录接口按 IP 限流（20 次 / 20 分钟）：只在网络错误时重试，收到 HTTP 响应就不再试。
    c, d = http(BASE, "POST", "/api/user/login", {"username": env["NEWAPI_ROOT_USER"], "password": env["NEWAPI_ROOT_PW"]}, tries=3)
    _root_token = (d.get("data") or {}).get("access_token")
    if not _root_token:
        sys.exit(f"root 登录失败 http={c} {str(d.get('message'))[:100]}（429 = 登录太频繁，等 20 分钟）")


def root(method, path, body=None):
    """以 root 调接口。访问令牌 15 分钟过期，401 时重新登录一次。写接口不做网络重试，避免重复写。"""
    if not _root_token:
        root_login()
    tries = 4 if method == "GET" else 1
    c, d = http(BASE, method, path, body, _root_token, tries)
    if c == 401:
        root_login()
        c, d = http(BASE, method, path, body, _root_token, tries)
    return c, d


def items(d):
    x = d.get("data")
    return x if isinstance(x, list) else ((x or {}).get("items") or [])


def state():
    c, d = root("GET", "/api/pool/suppliers")
    if not d.get("success"):
        sys.exit(f"读供应商列表失败 http={c} {str(d.get('message'))[:100]}")
    suppliers = {x["code"]: x for x in items(d)}
    users, page = {}, 1
    while True:
        c, d = root("GET", f"/api/user/?p={page}&page_size=100")
        if not d.get("success"):
            sys.exit(f"读用户列表失败 http={c} {str(d.get('message'))[:100]}")
        batch = items(d)
        users.update({u["username"]: u for u in batch})
        if len(batch) < 100:
            return suppliers, users
        page += 1


def env_file(code):
    return os.path.join(ACC, code + ".env")


def read_cred(code):
    d = dict(l.split("=", 1) for l in open(env_file(code)).read().splitlines() if "=" in l)
    return d["VENDOR_USER"], d["VENDOR_PW"]


def new_password():
    while True:
        p = "".join(secrets.choice(ALPHA) for _ in range(16))
        if any(c.isupper() for c in p) and any(c.islower() for c in p) and any(c.isdigit() for c in p):
            return p


def sha8(s):
    return hashlib.sha256(s.encode()).hexdigest()[:8]


def check_code(code):
    if not CODE_RE.match(code):
        sys.exit("代号要求：小写字母、数字、- 或 _，以字母或数字开头，2–20 位")


def cmd_plan(code, name, apply=False):
    check_code(code)
    suppliers, users = state()
    s, u, f = suppliers.get(code), users.get(code), os.path.exists(env_file(code))
    same_name = [x["code"] for x in suppliers.values() if x.get("name") == name and x["code"] != code]
    if same_name:
        sys.exit(f"平台上已有同名供应商（代号 {same_name}），停。确认不是同一家再换个名称。")
    todo = []
    if not s:
        todo.append("建供应商")
    if not u:
        todo.append("建账号")
    if u and not f:
        sys.exit(f"停：账号 {code} 已存在，但本机没有它的密码文件 {env_file(code)}。不是这台机器建的，别重建。")
    if not (s and u and u.get("supplier_id") == s["id"]):
        todo.append("绑定")
    print(f"{code} {name}：供应商={'id %s' % s['id'] if s else '无'} 账号={'id %s' % u['id'] if u else '无'} 密码文件={'有' if f else '无'} → {'、'.join(todo) or '已就绪'}")
    if not apply or not todo:
        return
    if not s:
        c, d = root("POST", "/api/pool/suppliers", {"code": code, "name": name})
        if not d.get("success"):
            sys.exit(f"建供应商失败 http={c} {str(d.get('message'))[:120]}")
    if not u:
        if not f:
            os.makedirs(ACC, mode=0o700, exist_ok=True)
            fd = os.open(env_file(code), os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            with os.fdopen(fd, "w") as w:
                w.write(f"VENDOR_USER={code}\nVENDOR_PW={new_password()}\n")
        # role 1 = 普通用户；号商权限 vendor_channel:manage 只有 root 能在建号时一并授予。
        c, d = root("POST", "/api/user/", {"username": code, "password": read_cred(code)[1], "display_name": name, "role": 1,
                                             "admin_permissions": {"vendor_channel": {"manage": True}}})
        if not d.get("success"):
            sys.exit(f"建账号失败 http={c} {str(d.get('message'))[:120]}")
    suppliers, users = state()
    s, u = suppliers[code], users[code]
    if u.get("supplier_id") != s["id"]:
        c, d = root("POST", "/api/pool/supplier_users", {"user_id": u["id"], "supplier_id": s["id"]})
        if not d.get("success"):
            sys.exit(f"绑定失败 http={c} {str(d.get('message'))[:120]}")
    suppliers, users = state()
    s, u = suppliers[code], users[code]
    ok = u.get("supplier_id") == s["id"]
    print(f"读回：供应商 id {s['id']}（{s['name']}），账号 id {u['id']}，已绑定={ok}")
    if not ok:
        sys.exit(1)


def cmd_verify(code):
    user, pw = read_cred(code)
    suppliers, _ = state()
    want = suppliers[code]["id"]
    c, d = http(BASE, "POST", "/api/user/login", {"username": user, "password": pw}, tries=3)
    info = f"密码长度 {len(pw)}，sha8 {sha8(pw)}"
    del pw
    token = (d.get("data") or {}).get("access_token")
    if not token:
        sys.exit(f"号商登录失败 http={c} {str(d.get('message'))[:80]}")
    _, me = http(BASE, "GET", "/api/user/self", token=token)
    c2, keys = http(BASE, "GET", "/api/channel/?p=1&page_size=10", token=token)
    c3, groups = http(BASE, "GET", "/api/supplier/quota_groups", token=token)
    c4, out = http(BASE, "POST", "/api/user/auth/logout", {}, token, tries=1)
    where = "新域名"
    if not out.get("success") and LOGOUT_FALLBACK:
        c4, out = http(LOGOUT_FALLBACK, "POST", "/api/user/auth/logout", {}, token, tries=1)
        where = "旧域名（新域名的退出被来源校验拒绝）"
    c5, _ = http(BASE, "GET", "/api/user/self", token=token)
    sid = (me.get("data") or {}).get("supplier_id")
    ok = sid == want and keys.get("success") and groups.get("success") and c5 == 401
    print(f"{'通过' if ok else '不通过'} {code}：供应商 id {sid}（应为 {want}），列 Key http {c2}，配额组 http {c3}，"
          f"退出 http {c4}（{where}），退出后令牌 http {c5}（应为 401）；{info}")
    if not ok:
        sys.exit(1)


def cmd_list():
    suppliers, users = state()
    bound = {}
    for u in users.values():
        if u.get("supplier_id"):
            bound.setdefault(u["supplier_id"], []).append(u["username"])
    for s in sorted(suppliers.values(), key=lambda x: x["id"]):
        _, d = root("GET", f"/api/pool/keys?supplier_id={s['id']}&p=1&page_size=100")
        ks = items(d) or ((d.get("data") or {}).get("keys") or [])
        by = {}
        for k in ks:
            by[k.get("pool_status")] = by.get(k.get("pool_status"), 0) + 1
        print(f"{s['id']:>4} {s['code']:<14} {s['name']:<14} 状态={s.get('status')} 账号={bound.get(s['id'], [])} Key={by or 0}")


def cmd_models():
    c, d = root("GET", "/api/pool/model_map")
    if not d.get("success"):
        sys.exit(f"读模型映射失败 http={c} {str(d.get('message'))[:100]}")
    agg = {}
    for m in items(d):
        agg.setdefault((m["cloud_type"], m["model"], m.get("output_burndown"), m.get("enabled")), []).append(m["region"])
    for (cloud, model, burn, on), regions in sorted(agg.items(), key=str):
        print(f"{cloud:<10} {model:<20} 输出倍率={burn} 启用={on} 区域数={len(regions)}")


def cmd_model_add(cloud, region, model, upstream, burndown):
    c, d = root("POST", "/api/pool/model_map", {"cloud_type": cloud, "region": region, "model": model, "upstream_model": upstream,
                                                "enabled": True, "output_burndown": float(burndown)})
    print(f"http {c} success={d.get('success')} {str(d.get('message'))[:120]} id={(d.get('data') or {}).get('id')}")
    if not d.get("success"):
        sys.exit(1)


def cmd_key_models(key_id, models):
    # 只带 id 和 models：接口按出现的字段做部分更新。不要带 status（会被拒）和 key（凭证不可改）。
    c, d = root("PUT", "/api/channel/", {"id": int(key_id), "models": models})
    print(f"http {c} success={d.get('success')} {str(d.get('message'))[:120]} models={(d.get('data') or {}).get('models')}")
    if not d.get("success"):
        sys.exit(1)


def e(s):
    return html.escape(s, quote=False)


def table(widths, head, rows):
    assert sum(widths) == 820
    x = "<table><colgroup>" + "".join(f'<col width="{w}"/>' for w in widths) + "</colgroup><thead><tr>"
    x += "".join(f'<th background-color="light-gray"><p>{h}</p></th>' for h in head) + "</tr></thead><tbody>"
    for r in rows:
        x += "<tr>" + "".join(f"<td><p>{c}</p></td>" for c in r) + "</tr>"
    return x + "</tbody></table>"


def render(name, user, pw):
    site = BASE + "/sign-in"
    x = f"<title>号池平台账号与上 Key 说明｜{e(name)}</title>"
    x += '<callout emoji="⚠️" background-color="light-orange" border-color="orange"><p><b>下面是初始密码，首次登录后请立即修改。</b>本文档含账号和密码，请只发给负责上 Key 的同事。</p></callout>'
    x += '<h1 seq="auto">账号信息</h1>'
    x += table([150, 670], ["项目", "内容"], [
        ["登录地址", f'<a href="{site}">{site}</a>'],
        ["用户名", f"<b>{e(user)}</b>"],
        ["初始密码", f"<b>{e(pw)}</b>"],
        ["可用功能", "上传和管理自己的 Key、查看自己 Key 的状态和用量。看不到其他供应商的任何数据。"],
    ])
    x += '<h1 seq="auto">登录并修改密码</h1><ol>'
    x += "<li>打开登录地址，在「用户名或电子邮件」填用户名，在「密码」填初始密码，点「登录」。</li>"
    x += "<li>登录后停在「概览」页。界面语言跟随浏览器，想切换就点右上角的语言图标。</li>"
    x += "<li>左侧菜单「个人」→「安全与访问」，在「登录与认证」里点「更改密码」。</li>"
    x += "<li>填「当前密码」（即初始密码）、「新密码」、「确认新密码」，点「更改密码」。提示「密码更改成功」即完成。</li></ol>"
    x += "<ul><li>新密码要求：8–128 个字符，不能和当前密码相同。</li><li>账号没有绑定邮箱，登录页的「忘记密码？」用不了。忘记密码请联系我方对接人重置。</li></ul>"
    x += '<h1 seq="auto">添加 Key</h1><ol>'
    x += "<li>左侧菜单「号商」→「我的 Key」，点右上角「添加 Key」。</li>"
    x += "<li>「类型」选这把 Key 所在的云，按下表填「密钥」。</li>"
    x += "<li>「模型」填 claude-sonnet-5-5,claude-opus-5-5（Sonnet 5.5 和 Opus 5.5）。两个模型都要有，顺序不限，输入框里缺哪个就补哪个；Key 只能跑其中一个时，删掉另一个。</li>"
    x += "<li>「TPM 上限」「RPM 上限」「每日美元上限」建议按这把 Key 的实际额度填，我方按它控制调用量。不填或填 0 表示不单独限制。「起始 TPM」「名称」「配额组」「备注」可以不填。</li>"
    x += "<li>点「提交」。弹窗顶部显示「成功 X 把，拒绝 Y 把」，被拒的会逐条列出原因。</li></ol>"
    x += table([150, 400, 270], ["类型", "「密钥」怎么填", "其它"], [
        ["AWS Bedrock", "AK|SK|区域，或 Bedrock API key|区域。区域写在最后一段，例如 us-east-1。", "「AWS 调用方式」保持默认的「Bedrock InvokeModel（默认）」。"],
        ["Anthropic", "以 sk-ant- 开头的 API key。", "不支持管理员 Key（sk-ant-admin 开头）。"],
        ["Azure、Google Vertex AI", "暂未开通，上传会被拒。", "有这两类 Key 请先联系我方对接人。"],
    ])
    x += "<ul><li>一次传多把：打开「批量上传（一行一把 Key）」，每行一把，一次最多 500 把。</li><li>Key 里不能有空格或换行。</li></ul>"
    x += '<h1 seq="auto">上传之后</h1>'
    x += '<callout emoji="💡" background-color="light-blue" border-color="blue"><p>上传后请告知我方对接人。我方把贵方接入调用之后，Key 才会从「待确认」变成「生效」；在此之前停在「待确认」是正常的。</p></callout>'
    x += "<p>列表里「号池状态」一列的含义如下，鼠标停在状态上可以看到具体原因。</p>"
    x += table([150, 670], ["号池状态", "含义"], [
        ["待确认", "已收到，等待我方网关验证。"],
        ["生效", "验证通过，正在被调用。"],
        ["冷却中", "被上游限流或当天额度用完，暂停使用，到时间自动恢复。"],
        ["已失效", "验证失败或被判定不可用，例如鉴权失败、欠费、账号被封。需要换一把 Key。"],
        ["备用", "同一把 Key 已经被其他供应商先上传，暂不使用。"],
        ["已移除", "已下线。"],
    ])
    x += "<ul><li>停用和启用：拨动该行「已启用」开关。</li><li>编辑：点该行「操作」里的铅笔图标，可改名称、模型、限额、备注。Key 本身不能改，要换 Key 请下线后重新上传。</li>"
    x += "<li>下线：点该行「操作」里的垃圾桶图标。下线后无法恢复，要再用需作为新 Key 重新上传。</li>"
    x += "<li>看用量：左侧菜单「号商」→「使用日志」。注意「常规」下面还有一个同名菜单，那个不是。</li></ul>"
    x += '<h1 seq="auto">被拒时怎么办</h1>'
    x += table([330, 490], ["页面提示", "处理"], [
        ["Key 格式与所选类型不符", "检查「类型」是否选对；AWS 的 Key 是否以 |区域 结尾；Key 里是否混进空格。"],
        ["该 Key 已上传过或不可用", "这把 Key 贵方已经上传过，不用重复传。"],
        ["不支持的 Key 类型（例如管理员 Key）", "换成普通 API key。"],
        ["添加 Key 失败：models not in the pool model map…", "「模型」里填了不支持的模型，改成 claude-sonnet-5-5,claude-opus-5-5。"],
    ])
    x += "<p>其它问题请把页面提示原文发给我方对接人。</p>"
    return x


def lark(args, stdin=None):
    r = subprocess.run(["lark-cli"] + args, input=stdin, capture_output=True, text=True, timeout=180)
    try:
        return json.loads(r.stdout)
    except Exception:
        return {"ok": False, "error": (r.stderr or r.stdout)[:300]}


def cmd_doc(code, name, dry=False):
    user, pw = read_cred(code)
    xml = render(name, user, pw)
    if dry:
        print(f"渲染成功：{len(xml)} 字符，表格 {xml.count('<table>')} 张，用户名出现 {xml.count(user)} 次，密码出现 {xml.count(pw)} 次（没有建文档）")
        return
    d = lark(["docs", "+create", "--as", "user", "--doc-format", "xml", "--parent-token", FOLDER, "--content", "-"], stdin=xml)
    doc = (d.get("data") or {}).get("document") or {}
    if not doc.get("document_id"):
        sys.exit(f"建文档失败：{str(d.get('error'))[:240]}")
    back = json.dumps(lark(["docs", "+fetch", "--as", "user", "--doc", doc["document_id"], "--format", "json"]), ensure_ascii=False)
    ok = back.count(pw) == 1 and user in back and name in back
    del pw, xml
    print(f"文档已建：{doc.get('url')}　回查（用户名、密码、名称都在）：{'通过' if ok else '不通过'}")
    if not ok:
        sys.exit(1)


def main():
    a = sys.argv[1:]
    if a[:1] == ["list"] and len(a) == 1:
        cmd_list()
    elif a[:1] == ["plan"] and len(a) == 3:
        cmd_plan(a[1], a[2])
    elif a[:1] == ["apply"] and len(a) == 3:
        cmd_plan(a[1], a[2], apply=True)
    elif a[:1] == ["models"] and len(a) == 1:
        cmd_models()
    elif a[:1] == ["model-add"] and len(a) == 6:
        cmd_model_add(*a[1:])
    elif a[:1] == ["key-models"] and len(a) == 3:
        cmd_key_models(a[1], a[2])
    elif a[:1] == ["verify"] and len(a) == 2:
        cmd_verify(a[1])
    elif a[:1] == ["doc"] and len(a) in (3, 4) and (len(a) == 3 or a[3] == "--dry"):
        cmd_doc(a[1], a[2], dry=len(a) == 4)
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main()

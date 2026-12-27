# New API 第三方登录与分组 API Key

本功能让第三方服务使用 New API 账号登录，并在用户同意后领取指定分组的模型调用凭据。原有 GitHub、OIDC 等登录本站的入口继续使用 `/api/oauth/:provider`。

## 部署

默认关闭。先部署到测试环境并完成下方验收。站点和第三方回调都必须提供 HTTPS。站点采用前后端同源部署，反向代理需要转发 `/.well-known/openid-configuration`、`/api/`、`/v1/` 和 `/v1beta/`。前端需能直接访问 `/oauth-consent`。外部托管前端应对该页面设置 `Cache-Control: no-store`、`Content-Security-Policy: frame-ancestors 'none'` 和 `Referrer-Policy: no-referrer`。关闭代理对授权、确认、回调和换码请求的查询串、请求头、正文与响应体采集。

使用专门的 RSA 签名私钥。示例命令生成文件，执行前确认目标文件不存在。仅将私钥挂载到 API 服务进程。

```sh
umask 077
openssl genpkey -algorithm RSA -pkeyopt rsa_keygen_bits:3072 -out oidc-signing.pem
```

| 环境变量 | 值与作用 |
| --- | --- |
| SESSION_SECRET | 使用站点原有的稳定高熵秘密。所有节点一致，缺失时禁用新服务。直接更换会影响会话、应用秘密和既有凭据摘要 |
| OAUTH2_ISSUER | 例如 `https://api.example.com`，仅源地址，结尾不加斜杠，必须和浏览器 Origin 完全一致 |
| OAUTH2_PRIVATE_KEY_FILE | 私钥在容器中的绝对路径，如 `/run/secrets/oidc-signing.pem` |
| OAUTH2_PREVIOUS_PUBLIC_KEY_FILE | 轮换时填上一把签名公钥的 PEM 路径。新旧公钥并列期间验证旧令牌，等待旧令牌及缓存失效后再移除 |
| OAUTH2_ENABLED | 设置为 1 开放登录、管理和协议接口 |
| OAUTH2_GROUP_KEYS | 设置为 1 开放分组签发和模型调用。还需应用自身开启签发权限 |

数据库先备份。沿用现有主节点增量迁移，新增 oauth_clients、oauth_grants、oauth_group_keys、oauth_access_tokens、oauth_grant_events 表，tokens 增加 kind 和 quota_version。旧令牌 kind=0，当前授权为 1，归档为 2。所有网关节点升级并确认对授权记录的保护生效后，先启用登录，再启用分组能力。数据库迁移、签名配置和功能开关需在目标环境验证。

在系统设置的 OAuth 页面登记应用。仅支持有独立后端的保密客户端。回调 URL 每行一个，精确匹配，不接受查询串、片段、通配符或用户信息。保存创建响应中的 client_id 和 client_secret，秘密只显示一次，切勿加入前端构建或源码。修改应用名、回调或开关会使旧换码请求和短期令牌失效。停用应用阻止新调用，重新启用会恢复尚未撤销且仍符合限制的长期凭据。应用秘密泄露时先停用原应用，重新登记新应用并重新授权。

## 接入流程

1. 应用后端从 `GET /.well-known/openid-configuration` 获取端点并匹配预先配置的 issuer。为每次登录生成随机 state、nonce 和 PKCE verifier，把它们与浏览器会话绑定。将浏览器导航到 `GET /api/oauth2/authorize`，传入 client_id、redirect_uri、response_type=code、scope、state、nonce、code_challenge_method=S256 和 code_challenge。后者按 SHA-256 后 Base64URL 无填充编码。仅登录使用 `openid`，申请调用则使用 `openid keys:issue`。
2. New API 在本站恢复登录并显示应用、回调域名和权限。请求有效期 10 分钟，预览的确认票据有效期 5 分钟。拒绝时应用收到 error=access_denied 和 state，错误回调留在本站。用户可选择只登录。仅登录不会创建计费记录，也不会取消此前授权。
3. 应用校验并消费 state，用 HTTP Basic 提交客户端 ID 与秘密，向 `POST /api/oauth2/token` 提交 URL 编码表单，字段为 grant_type=authorization_code、code、redirect_uri 和 code_verifier。授权码 60 秒内只能兑换一次。不要重复兑换，重复使用会撤销同一授权码签发的访问令牌。
4. 根据 `/api/oauth2/jwks` 验证 ID Token 的 RS256 签名、kid、iss、aud、exp、iat 和 nonce。用 (iss, sub) 识别账号。访问令牌有效期 300 秒，无刷新令牌。用 Bearer 访问 `GET /api/oauth2/userinfo`，确认返回的 sub 一致。
5. 仅当实际返回的 scope 包含 keys:issue 时，应用后端才能调用下方领取接口。原始 Key 只在一次成功响应出现。应用应与用户标识、应用和组名一起存入受保护的凭据库。禁止把响应转交浏览器。

### 领取分组凭据

`POST /api/oauth2/group-keys` 是产品扩展接口。使用 HTTPS、客户端 HTTP Basic 身份验证和 JSON 正文。短期访问令牌放在正文，不在 URL 中传输。客户端证书不是接入前提。最多提交 256 个组名，重复项会去重。服务端只允许从当前已同意的组中领取，应用不能替用户指定账户、额度或模型。

```json
{"access_token":"<access_token>","groups":["default","vip"]}
```

```json
{
  "grant_version": 2,
  "results": [
    {"group":"default","status":"existing"},
    {"group":"vip","status":"issued","key":"<一次性明文>"}
  ]
}
```

- issued 表示签发成功，值已含 sk- 前缀。普通 OpenAI 请求使用 Authorization Bearer。兼容的 Anthropic 和 Gemini 路径可使用各自的密钥请求头。不要同时传多种凭据。
- existing 表示已发放，未返回明文。网络中断或应用丢失凭据时，用户在 Keys 页确认重新签发该组，然后应用重新走授权流程领取。旧值在用户确认时作废。
- unavailable 表示该组不能领取。停用、过期、额度耗尽或权限变化也可能使整次请求被拒绝。409 时不要假定任何新值有效。授权变化后重新登录，按最新版本申请。
- 分组 Key 可用于模型列表、模型详情、常用文本、图像、语音、嵌入、重排、审核及已接入的视频任务。具体清单见 `apps/api/internal/security/authenticate.go` 的 oauthRelayRoute。未开放 WebSocket、Midjourney、Suno、文件管理和其他未列出的路径。URL 传 Key、指定渠道后缀、auto 组和跨组重试不可用。

### 用户管理与断开

Keys 页的 OAuth 行聚合同一用户和应用的所有组。修改权限时，已签发且保留的组继续使用原值。清空分组阻止全部调用。模型限制按当前具体分组与所选模型精确求交，开启限制且未选模型时全部拒绝。更改余额使用站点显示单位并校验余额版本。若出现冲突，重新打开编辑器读取最新余额。普通 Key 可以继续查看和复制。

用户可在个人资料中断开授权，包括纯登录。应用端可用 Basic 加 URL 编码表单 `token=<access_token>` 请求 `POST /api/oauth2/revoke`，此操作只撤销短期访问令牌。完整断开请使用 Basic 加 JSON 正文 `{"access_token":"<access_token>"}` 请求 `POST /api/oauth2/disconnect`，它会撤销本应用对该用户的授权及所有子 Key。已签发的身份令牌会自然过期，应用仍应清理本地会话和凭据。

### 管理 API

需有效面板会话，写入需同源 JSON 请求。管理端应用配置另需系统设置权限。

| 方法与路径 | 行为 |
| --- | --- |
| GET、POST /api/oauth2/clients | 列表和注册。提交 name、redirect_uris、enabled、allow_keys |
| PATCH /api/oauth2/clients/:id | 携带 version 和上述完整字段更新应用 |
| GET /api/token/?view=management | 普通 Key 和 OAuth 主记录分页。搜索使用 /api/token/search?view=management |
| GET /api/user/oauth-grants | 当前用户已连接的全部应用 |
| GET、PATCH /api/user/oauth-grants/:id | 分组授权详情与局部编辑。使用 grant_id。示例为 `{"version":2,"policy":{"groups":["default"]}}` |
| POST /api/user/oauth-grants/:id/reissue | 提交 version、group，单组失效后等待领取 |
| POST /api/user/oauth-grants/:id/revoke | 提交 version，断开应用 |

### 随包示例

`examples/oauth2/client.mjs` 仅依赖 Node.js 22 的内置模块。将独立的 HTTPS 域名转发到回环端口，并登记精确的回调地址。示例使用单进程内存，重启后不会保留已领取的明文。请使用测试应用。

```sh
export OAUTH2_ISSUER=https://api.example.com
export CALLBACK_URL=https://client.example.com/callback
export CLIENT_ID='<登记的客户端 ID>'
export CLIENT_SECRET='<从凭据库注入>'
export GROUPS_TO_REQUEST=default,vip
export PORT=28341
node examples/oauth2/client.mjs
```

浏览器打开示例应用根路径。留空 GROUPS_TO_REQUEST 可验证纯登录。启用分组时示例会在服务端用收到的 Key 请求模型列表，只展示账号标识、领取状态和请求结果。

## 验收与回滚

本交付为源码。以下是待执行的验证步骤，不代表已经通过。

- CI 执行后端构建、Go 测试、前端路由生成、类型检查及 Bun 测试。新增数据库任务使用独立的 MySQL 8 与 PostgreSQL 16 服务。SQLite 测试包含模拟 Redis 和批量更新开启的共享余额场景。最低支持版本及真实多节点环境另需验证。
- 验证密码、两步验证、Passkey 及现有外部登录后都能返回相应应用。重复授权、两个标签页、两用户和两应用交错操作不得混用凭据。
- 申请两组后仅显示一行。比较管理响应、取密和批量操作、Chat 与 Dashboard，确认无明文泄漏。测试单组重发、暂停、删除再添加、额度冲突、过期以及应用停用。
- 配置不同倍率和仅一组可用的模型，对比列表、详情、调用、日志和账单。折算后两组消费 12 与 18，应从 100 降到 70。余额 10 同时预扣两笔 8 只允许一笔。覆盖流式追加、失败退款、钱包和订阅、异步任务撤销后结算。预扣不能保证在途任务的最终差额为零。
- OAuth 主记录余额同步写入数据库，不走普通 Key 的延迟批量更新。上线前检查数据库锁等待和请求延迟。发现异常先在全部节点将 OAUTH2_GROUP_KEYS 设为 0，保留管理和结算入口。必要时再关闭 OAUTH2_ENABLED。归档记录仍供原在途任务结算。存在授权主记录时不要直接降级到不区分 kind 的旧程序。

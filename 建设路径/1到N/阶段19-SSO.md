# 阶段19：SSO

## 1. 本阶段目标

- **要解决的问题**：管理端 / 租户管理员登录要能接 OIDC / LDAP / 企业身份源，以及退出联邦。页面能力仍只认 `/auth/me` 下发的 capabilities + data_scope。
- **为什么单独做**：身份源与客户自助注册（阶段20）不是同一件事。SSO 填 `auth.Provider`，不要顺手做开放注册。

本阶段验收口径：**用测试 IdP 登录后 `/auth/me` 仍只返回 user、roles、capabilities、data_scope；登出同时结束本地会话与 IdP 会话（按配置）；网关 sk- Key 路径零改动；前端不按 IdP 组名写死菜单。**

## 2. 本阶段系统边界

**包含：**

- 实现 `auth.Provider` 的 OIDC（必做）与 LDAP（可做一种）
- 登录回调、state/nonce、会话仍走阶段03 Cookie/短 TTL JWT
- 退出联邦（RP-initiated logout）配置开关
- IdP group / role → 平台 `admin_role` 的**映射表**（数据配置，不是前端 if）

**明确不包含：**

- 用 SSO 会话过网关鉴权（网关只认 sk-）
- 按 IdP 组名在 Vue 里写菜单
- 把能力列表写进网关快照
- 客户开放注册、邮箱验证（阶段20）
- 复杂 ABAC

## 3. 核心功能

### 3.1 登录

- `/auth/login` 对 SSO 用户重定向到 IdP；本地账号密码仍可用（配置 `auth.local_enabled`）。
- 回调创建或绑定 `admin_user`（按 `idp_sub` 唯一）。首次登录角色来自映射表默认角色，禁止代码写死 `platform_admin`。

### 3.2 /auth/me

- 返回形状与阶段03 **完全兼容**。新增字段只能是可选（如 `idp=oidc`），前端渲染器继续只读 capabilities。

### 3.3 退出

- 清本地会话；若配置了 end_session_endpoint 则重定向。不要只清前端内存。

### 3.4 界面

| 页面 | 做什么 |
|------|--------|
| 认证源 | OIDC issuer、client_id、绑定角色映射；密钥用 credential_ref |
| 用户 | 显示来源 local/oidc，禁止改 IdP 密码 |

能力码：`iam.idp.read` / `iam.idp.write`。登录页增加「企业登录」按钮，无码也可点（登录前）。

## 4. 相对现有代码

| 位置 | 现状 | 本阶段 |
|------|------|--------|
| `internal/auth.Provider` | 本地 Authenticate(name,password) | 接口可扩展 `StartSSO` / `HandleCallback`，或并列 `SSOProvider`；`CurrentUser` 共用 |
| `controlplane` `/auth/me` | 已返回 capabilities | 不要改字段名 |
| 网关 Auth | sk- | 零改动 |

## 5. 数据设计

### 5.1 `auth_idp`

id、name、type（oidc/ldap）、issuer、client_id、client_secret_ref、status、extra JSON。

### 5.2 `auth_idp_role_map`

idp_id、external_group、role_code。未命中用 `default_role_code`。

### 5.3 `admin_user` 增量

idp_id、idp_sub（唯一）、email 可空。password_hash 对 SSO 用户可空。

不要建第二套用户会话表在网关 Redis 以外「再存一份登录态」到本地磁盘。

## 6. 错误码

登录失败对浏览器用 401 + 已有无效凭据语义。不要把 IdP 错误细节回显给终端用户（日志可记）。

## 7. 下一阶段

**下一步：** 客户自助门户（注册、自助充值、看账单）。SSO 解决的是企业管理员怎么进来。
**当前不足：** 客户仍要运维代为充值和看账。

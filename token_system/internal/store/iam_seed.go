package store

import "log"

type capSeed struct {
	Code   string
	Name   string
	Module string
}

var capabilityCatalog = []capSeed{
	{"channel.read", "查看渠道", "channel"},
	{"channel.write", "编辑渠道", "channel"},
	{"route.read", "查看映射", "route"},
	{"route.write", "编辑映射", "route"},
	{"playground.execute", "试调用", "playground"},
	{"tenant.read", "查看租户", "tenant"},
	{"tenant.write", "编辑租户", "tenant"},
	{"tenant.billing.write", "改计费模式与信用额度", "tenant"},
	{"token.read", "查看 API Key", "token"},
	{"token.issue", "签发 API Key", "token"},
	{"token.revoke", "吊销 API Key", "token"},
	{"token.write", "冻结、轮换、CIDR 与黑名单", "token"},
	{"iam.read", "查看用户与角色", "iam"},
	{"iam.write", "配置用户与角色", "iam"},
	{"iam.idp.read", "查看认证源", "iam"},
	{"iam.idp.write", "配置认证源与角色映射", "iam"},
	{"ratelimit.read", "查看限流", "ratelimit"},
	{"ratelimit.write", "编辑限流", "ratelimit"},
	{"quota.read", "查看配额", "quota"},
	{"quota.write", "编辑配额", "quota"},
	{"budget.read", "查看消费预算", "budget"},
	{"budget.write", "编辑消费预算", "budget"},
	{"validate.read", "查看请求校验规则", "validate"},
	{"validate.write", "编辑请求校验规则", "validate"},
	{"safety.read", "查看内容安全", "safety"},
	{"safety.write", "编辑内容安全", "safety"},
	{"channel.health.read", "查看渠道探活", "channel"},
	{"route.weight.write", "调整映射权重", "route"},
	{"usage.read", "查看用量", "usage"},
	{"metering.read", "查看计量流水与管道", "metering"},
	{"metering.replay", "重放计量死信", "metering"},
	{"account.read", "查看账户余额", "billing"},
	{"ledger.read", "查看资金流水", "billing"},
	{"hold.read", "查看占额", "billing"},
	{"credit.read", "查看赠送与套餐额度", "billing"},
	{"credit.grant", "发放赠送额度", "billing"},
	{"billing.test_topup", "测试充值", "billing"},
	{"price.read", "查看价格版本", "billing"},
	{"price.publish", "发布价格版本", "billing"},
	{"recharge.read", "查看充值", "commerce"},
	{"recharge.write", "创建充值单", "commerce"},
	{"payment.settle", "结清支付单", "commerce"},
	{"payment.refund", "退款原路返回", "commerce"},
	{"order.read", "查看订单", "commerce"},
	{"order.write", "创建与关闭订单", "commerce"},
	{"bill.read", "查看账单", "commerce"},
	{"bill.write", "出账与核对账单", "commerce"},
	{"invoice.read", "查看发票", "commerce"},
	{"invoice.write", "申请发票与开票资料", "commerce"},
	{"invoice.issue", "开具与红冲发票", "commerce"},
	{"compute.pool.read", "查看计算池", "compute"},
	{"compute.pool.write", "编辑计算池", "compute"},
	{"compute.instance.read", "查看算力实例", "compute"},
	{"compute.instance.write", "分配与释放实例", "compute"},
	{"kb.read", "查看知识库", "ai"},
	{"kb.write", "编辑知识库", "ai"},
	{"tool.read", "查看工具", "ai"},
	{"tool.write", "编辑工具", "ai"},
	{"agent.read", "查看 Agent", "ai"},
	{"agent.write", "编辑 Agent", "ai"},
	{"sku.read", "查看商品目录", "catalog"},
	{"sku.write", "编辑 SKU", "catalog"},
	{"bundle.write", "编辑套餐", "catalog"},
	{"provisioning.read", "查看开通任务", "catalog"},
	{"provisioning.retry", "重试开通任务", "catalog"},
	{"provisioning.release", "释放已开通资源", "catalog"},
	{"resource.force_release", "强制释放异常资源（仅平台）", "catalog"},
	{"health.read", "查看健康总览", "observe"},
	{"trace.read", "查看请求排查", "observe"},
	{"alert.read", "查看告警", "observe"},
	{"alert.write", "静默告警", "observe"},
	{"notify.read", "查看站内信", "notify"},
	{"notify.write", "管理通知订阅", "notify"},
	{"notify.admin.read", "查看通知投递", "notify"},
	{"audit.read", "查看审计", "observe"},
	{"auth.register", "客户自助注册（仅审计，不是菜单）", "auth"},
	{"member.read", "查看主账号下的子账号", "member"},
	{"member.write", "创建子账号并管理邮箱域", "member"},
	{"kyc.read", "查看认证状态", "kyc"},
	{"kyc.write", "提交认证材料", "kyc"},
	{"kyc.review", "审核认证材料", "kyc"},
}

func allCapabilityCodes() []string {
	out := make([]string, 0, len(capabilityCatalog))
	for _, c := range capabilityCatalog {
		out = append(out, c.Code)
	}
	return out
}

func readOnlyCodes() []string {
	skip := map[string]struct{}{
		"member.read": {},
		"kyc.read":    {},
		"kb.read":     {},
		"agent.read":  {},
		"budget.read": {},
	}
	out := make([]string, 0)
	for _, c := range capabilityCatalog {
		if _, drop := skip[c.Code]; drop {
			continue
		}
		if len(c.Code) > 5 && c.Code[len(c.Code)-5:] == ".read" {
			out = append(out, c.Code)
		}
	}
	return out
}

func tenantUserCodes() []string {
	return []string{
		"token.read", "token.issue", "token.revoke", "token.write",
		"playground.execute", "usage.read", "quota.read", "budget.read",
		"kb.read", "agent.read", "sku.read", "notify.read",
	}
}

func tenantAdminCodes() []string {
	return []string{
		"token.read", "token.issue", "token.revoke", "token.write",
		"playground.execute",
		"quota.read",
		"budget.read", "budget.write",
		"usage.read",
		"account.read", "ledger.read", "credit.read",
		"recharge.read", "recharge.write", "order.read", "order.write", "bill.read",
		"invoice.read", "invoice.write",
		"kb.read", "kb.write", "tool.read", "agent.read", "agent.write",
		"sku.read", "provisioning.read", "provisioning.release",
		"member.read", "member.write", "kyc.read", "kyc.write",
		"notify.read", "notify.write",
	}
}

func individualCodes() []string {
	return []string{
		"token.read", "token.issue", "token.revoke", "token.write",
		"playground.execute",
		"quota.read",
		"budget.read",
		"usage.read",
		"account.read", "ledger.read", "credit.read",
		"recharge.read", "recharge.write", "order.read", "order.write", "bill.read",
		"kb.read", "kb.write", "tool.read", "agent.read", "agent.write",
		"sku.read", "provisioning.read", "provisioning.release",
		"kyc.read", "kyc.write",
		"notify.read", "notify.write",
	}
}

func operatorCodes() []string {
	return []string{
		"channel.read", "route.read", "tenant.read", "token.read", "usage.read", "metering.read",
		"account.read", "ledger.read", "credit.read", "price.read", "recharge.read", "order.read", "bill.read",
		"invoice.read", "invoice.issue",
		"sku.read", "provisioning.read", "tool.read", "quota.read", "audit.read",
		"kyc.read",
		"sku.write", "bundle.write", "price.publish", "credit.grant", "quota.write",
		"notify.admin.read",
	}
}

func opsCodes() []string {
	return []string{
		"channel.read", "route.read", "channel.health.read", "tenant.read", "token.read", "usage.read", "metering.read",
		"ratelimit.read", "quota.read", "validate.read", "safety.read", "health.read", "trace.read", "alert.read", "alert.write", "audit.read",
		"compute.pool.read", "compute.instance.read", "provisioning.read", "tool.read",
		"route.weight.write", "metering.replay", "token.write", "token.revoke", "provisioning.retry", "compute.instance.write",
		"notify.admin.read",
	}
}

func platformAdminCodes() []string {
	drop := map[string]struct{}{
		"recharge.write":       {},
		"order.write":          {},
		"token.issue":          {},
		"billing.test_topup":   {},
		"playground.execute":   {},
		"kb.read":              {},
		"kb.write":             {},
		"agent.read":           {},
		"agent.write":          {},
		"budget.read":          {},
		"budget.write":         {},
		"invoice.write":        {},
		"provisioning.release": {},
	}
	out := make([]string, 0, len(capabilityCatalog))
	for _, c := range allCapabilityCodes() {
		if _, ok := drop[c]; ok {
			continue
		}
		out = append(out, c)
	}
	return out
}

func (s *Store) SeedIAM(bootstrapPasswordHash string) error {
	for _, c := range capabilityCatalog {
		if _, err := s.DB.Exec(`
			INSERT INTO capability (code, name, module) VALUES (?, ?, ?)
			ON DUPLICATE KEY UPDATE name = VALUES(name), module = VALUES(module)`, c.Code, c.Name, c.Module); err != nil {
			return err
		}
	}

	roles := []struct {
		code string
		name string
		caps []string
	}{
		{"platform_admin", "平台管理员", platformAdminCodes()},
		{"ops_readonly", "运维只读", readOnlyCodes()},
		{"operator", "运营", operatorCodes()},
		{"ops", "运维", opsCodes()},
		{"tenant_user", "子账号", tenantUserCodes()},
		{"tenant_admin", "主账号", tenantAdminCodes()},
		{"individual", "散户", individualCodes()},
	}
	legacyRoleName := map[string]string{
		"tenant_admin": "租户管理员",
		"tenant_user":  "企业员工",
	}
	for _, r := range roles {
		if _, err := s.DB.Exec(`INSERT IGNORE INTO admin_role (code, name, status) VALUES (?, ?, 'active')`, r.code, r.name); err != nil {
			return err
		}
		if old, ok := legacyRoleName[r.code]; ok {
			if _, err := s.DB.Exec(`UPDATE admin_role SET name = ? WHERE code = ? AND name = ?`, r.name, r.code, old); err != nil {
				return err
			}
		}
		role, err := s.GetRoleByCode(r.code)
		if err != nil {
			return err
		}
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM role_capability WHERE role_id = ?`, role.ID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if err := s.ReplaceRoleCapabilities(role.ID, r.caps); err != nil {
				return err
			}
		} else if r.code != "ops_readonly" {
			for _, code := range r.caps {
				if _, err := s.DB.Exec(`INSERT IGNORE INTO role_capability (role_id, capability_code) VALUES (?, ?)`, role.ID, code); err != nil {
					return err
				}
			}
		}
		if _, err := s.DB.Exec(`UPDATE admin_role SET name = ? WHERE code = ?`, r.name, r.code); err != nil {
			return err
		}
	}

	if _, err := s.DB.Exec(`
		INSERT IGNORE INTO role_capability (role_id, capability_code)
		SELECT role_id, 'payment.settle' FROM role_capability WHERE capability_code = 'recharge.confirm'`); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM role_capability WHERE capability_code = 'recharge.confirm'`); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM capability WHERE code = 'recharge.confirm'`); err != nil {
		return err
	}
	if err := s.revokeSurfaceCaps(); err != nil {
		return err
	}
	if err := s.logMixedUsers(); err != nil {
		return err
	}

	count, err := s.CountAdminUsers()
	if err != nil {
		return err
	}
	if count > 0 || bootstrapPasswordHash == "" {
		return nil
	}
	id, err := s.CreateAdminUser("admin", bootstrapPasswordHash, "active")
	if err != nil {
		return err
	}
	role, err := s.GetRoleByCode("platform_admin")
	if err != nil {
		return err
	}
	if err := s.ReplaceUserRoles(id, []int64{role.ID}); err != nil {
		return err
	}
	log.Printf("IAM seed: created bootstrap user %q with role platform_admin", "admin")
	return nil
}

func surfaceRevokes() [][2]string {
	platform := []string{
		"recharge.write", "order.write", "token.issue", "billing.test_topup",
		"playground.execute", "kb.read", "kb.write", "agent.read", "agent.write",
		"budget.read", "budget.write", "invoice.write", "provisioning.release",
	}
	consoleCustomer := []string{"playground.execute", "kb.read", "agent.read", "budget.read"}
	operatorExtra := []string{"budget.write"}
	portalSweep := []string{
		"payment.refund", "tenant.write", "price.read",
		"ratelimit.write", "quota.write", "validate.write", "safety.write",
		"tool.write", "provisioning.retry", "hold.read", "resource.force_release",
		"alert.write",
	}
	adminExtra := []string{"tenant.read", "ratelimit.read", "validate.read", "safety.read"}
	userExtra := []string{
		"recharge.read", "recharge.write", "order.read", "order.write", "bill.read",
		"account.read", "ledger.read", "credit.read",
		"kb.write", "agent.write", "provisioning.read", "provisioning.release",
		"validate.read", "safety.read", "tool.read", "ratelimit.read",
	}
	out := make([][2]string, 0, len(platform)+len(portalSweep)*3+len(adminExtra)+len(userExtra)+len(consoleCustomer)*3+len(operatorExtra))
	for _, code := range platform {
		out = append(out, [2]string{"platform_admin", code})
	}
	for _, role := range []string{"operator", "ops", "ops_readonly"} {
		for _, code := range consoleCustomer {
			out = append(out, [2]string{role, code})
		}
	}
	for _, code := range operatorExtra {
		out = append(out, [2]string{"operator", code})
	}
	for _, role := range []string{"tenant_admin", "tenant_user", "individual"} {
		for _, code := range portalSweep {
			out = append(out, [2]string{role, code})
		}
	}
	for _, code := range adminExtra {
		out = append(out, [2]string{"tenant_admin", code})
	}
	for _, code := range userExtra {
		out = append(out, [2]string{"tenant_user", code})
	}
	return out
}

func (s *Store) revokeSurfaceCaps() error {
	for _, pair := range surfaceRevokes() {
		if _, err := s.DB.Exec(`
			DELETE rc FROM role_capability rc
			JOIN admin_role r ON r.id = rc.role_id
			WHERE r.code = ? AND rc.capability_code = ?`, pair[0], pair[1]); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) logMixedUsers() error {
	users, err := s.ListMixedUsers()
	if err != nil {
		return err
	}
	for _, u := range users {
		log.Printf("IAM mixed identity: user id=%d name=%q has a platform role and an active tenant binding; split into two accounts", u.ID, u.Name)
	}
	return nil
}

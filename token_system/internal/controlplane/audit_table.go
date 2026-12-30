package controlplane

import (
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
)

// auditTable maps "METHOD fullPath" to the audit action and target type of a
// write route. A route found here is audited with exactly these names. A route
// that is in neither auditTable nor auditExempt falls back to the older
// path-matching auditMeta, and TestEveryWriteRouteHasAuditMapping fails, so a
// new write route cannot be forgotten.
//
// Line format: METHOD path action target_type. Paths are relative to /api/v1.
// Existing action names are kept as they were so audit filters keep working.
const auditSpec = `
DELETE /agents/:id agent.delete agent
DELETE /agents/:id/prompt-versions prompt.versions.delete agent
DELETE /channels/:id channel.delete channel
DELETE /channels/:id/credentials/:slot channel.credential.delete channel
DELETE /route-policies/:id route.policy.delete route_policy
DELETE /iam/idps/:id iam.delete iam
DELETE /iam/roles/:id iam.delete iam
DELETE /ip-blacklist/:id ip.blacklist.delete ip_blacklist
DELETE /kb-documents/:docId kb.document.delete kb_document
DELETE /knowledge-bases/:id kb.delete knowledge_base
DELETE /knowledge-bases/:id/prompt-versions prompt.versions.delete knowledge_base
DELETE /members/sub-accounts/:id member.sub_account.delete user
DELETE /price-plans/:id price.delete price_plan
DELETE /quotas/:id quota.delete quota
DELETE /rate-limits/:id ratelimit.delete rate_limit
DELETE /routes/:id route.delete route
DELETE /safety/rules/:id safety.delete safety
DELETE /safety/wordlists/:id safety.delete safety
DELETE /safety/words/:id safety.delete safety
DELETE /skus/:id sku.delete resource_sku
DELETE /spend-budgets/:id budget.delete spend_budget
DELETE /tenants/:id tenant.delete tenant
DELETE /token-blacklist/:id token.blacklist.delete token_blacklist
DELETE /validate-policies/:id validate.delete validate_policy

POST /accounts/:id/test-topup account.test_topup account
POST /agents agent.create agent
POST /agents/:id/prompt-versions prompt.publish agent
POST /agents/:id/prompt-versions/:version_id/production prompt.rollback agent
POST /alerts/silence alert.silence alert
POST /auth/reauth auth.reauth user
POST /bills bill.generate bill
POST /bills/:no/adjust bill.adjust bill
POST /bills/:no/collect bill.collect bill
POST /bills/:no/pay bill.pay bill
POST /bills/:no/reconcile bill.reconcile bill
POST /bills/:no/settle payment.settle bill
POST /bundle-scenarios bundle.scenario.create bundle_scenario
POST /bundles bundle.create bundle
POST /channel-providers/test channel.provider.test channel_provider
POST /channels channel.create channel
POST /channels/:id/credentials channel.credential.create channel
POST /channels/connect channel.create channel
POST /compute/instances compute.instance.allocate compute_instance
POST /compute/instances/:id/release compute.instance.release compute_instance
POST /compute/inventory compute.inventory.apply compute_inventory
POST /compute/pools compute.pool.create compute_pool
POST /compute/sample compute.sample compute_instance
POST /credits credit.grant credit
POST /email-domains member.email_domain.create email_domain
POST /email-domains/verify member.email_domain.verify email_domain
POST /exchange-rates exchange_rate.create exchange_rate
POST /exports export.create export_task
POST /iam/idps iam.create iam
POST /iam/roles iam.create iam
POST /iam/users iam.create iam
POST /iam/users/:id/force-logout auth.session.revoke user
POST /iam/users/:id/reset-password auth.password.reset user
POST /invoice-profile/sync invoice.profile.sync invoice_profile
POST /invoices invoice.request invoice
POST /invoices/:no/credit invoice.credit invoice
POST /invoices/:no/issue invoice.issue invoice
POST /ip-blacklist ip.blacklist.create ip_blacklist
POST /kb-documents/:docId/reindex kb.document.reindex kb_document
POST /knowledge-bases kb.create knowledge_base
POST /knowledge-bases/:id/prompt-versions prompt.publish knowledge_base
POST /knowledge-bases/:id/prompt-versions/:version_id/production prompt.rollback knowledge_base
POST /knowledge-bases/:id/documents kb.document.upload knowledge_base
POST /kyc kyc.submit kyc
POST /kyc/:id/face/query kyc.face.query kyc
POST /kyc/:id/face/start kyc.face.start kyc
POST /kyc/:id/payment kyc.payment.confirm kyc
POST /kyc/:id/payment/dispatch kyc.payment.dispatch kyc
POST /kyc/:id/review kyc.review kyc
POST /kyc/documents kyc.document.upload kyc
POST /me/enterprise-email member.email.bind user
POST /me/invites/accept member.invite.accept invite
POST /members/:id/status member.status.update user
POST /members/invites member.invite.create invite
POST /members/invites/:id/revoke member.invite.revoke invite
POST /metering/replay metering.replay dead_letter
POST /orders order.create order
POST /orders/:no/close order.close order
POST /orders/:no/complete order.complete order
POST /orders/:no/confirm payment.settle order
POST /orders/:no/pay order.pay order
POST /orders/:no/refund payment.refund order
POST /payments/:no/refund payment.refund payment
POST /payments/:no/sandbox-pay payment.sandbox payment
POST /payments/:no/sync payment.settle payment
POST /payments/corporate payment.corporate payment
POST /price-plans price.create price_plan
POST /price-plans/:id/publish price.publish price_plan
POST /price-plans/:id/restore price.restore price_plan
POST /price-plans/:id/retire price.retire price_plan
POST /provisioning/:id/force-release resource.force_release provisioning_job
POST /provisioning/:id/release provisioning.release provisioning_job
POST /provisioning/:id/retry provisioning.retry provisioning_job
POST /quotas quota.create quota
POST /rate-limits ratelimit.create rate_limit
POST /recharges recharge.create recharge
POST /recharges/:no/confirm payment.settle recharge
POST /recon-tickets/:no/close recon.ticket.close recon_ticket
POST /resources/:id/force-release resource.force_release resource_instance
POST /resources/:id/release provisioning.release resource_instance
POST /route-policies route.policy.create route_policy
POST /routes route.create route
POST /safety/rules safety.create safety
POST /safety/wordlists safety.create safety
POST /safety/wordlists/:id/words safety.create safety
POST /sku-mappings sku.mapping.create sku_mapping
POST /skus sku.create resource_sku
POST /spend-budgets budget.create spend_budget
POST /tenants tenant.create tenant
POST /traces/:request_id/scores quality_score.create quality_score
POST /tenants/:id/account tenant.account.ensure tenant
POST /tenants/:id/owner tenant.owner.attach tenant
POST /tenants/:id/suspend tenant.suspend tenant
POST /tenants/:id/unsuspend tenant.unsuspend tenant
POST /token-blacklist token.blacklist.create token_blacklist
POST /tokens token.create token
POST /tokens/:id/blacklist token.blacklist token
POST /tokens/:id/freeze token.freeze token
POST /tokens/:id/revoke token.revoke token
POST /tokens/:id/rotate token.rotate token
POST /tokens/:id/unfreeze token.unfreeze token
POST /tools tool.create tool
POST /validate-policies validate.create validate_policy

PUT /accounts/:id account.credit.update account
PUT /agents/:id agent.update agent
PUT /bundle-scenarios/:code bundle.scenario.update bundle_scenario
PUT /bundles/:id bundle.update bundle
PUT /channels/:id channel.update channel
PUT /channels/:id/credentials/:slot channel.credential.update channel
PUT /compute/pools/:id compute.pool.update compute_pool
PUT /iam/idps/:id iam.update iam
PUT /iam/roles/:id/capabilities iam.capability.map role
PUT /iam/users/:id iam.update iam
PUT /invoice-profile invoice.profile.update invoice_profile
PUT /knowledge-bases/:id kb.update knowledge_base
PUT /notification-destinations/feishu notify.destination.update notify_destination
PUT /notification-subscriptions notify.subscription.update notify_subscription
PUT /price-plans/:id price.update price_plan
PUT /settings/security settings.security.update system_setting
PUT /quotas/:id quota.update quota
PUT /rate-limits/:id ratelimit.update rate_limit
PUT /route-policies/:id route.policy.update route_policy
PUT /routes/:id route.update route
PUT /safety/rules/:id safety.update safety
PUT /safety/wordlists/:id safety.update safety
PUT /safety/words/:id safety.update safety
PUT /sku-mappings/:id sku.mapping.update sku_mapping
PUT /skus/:id sku.update resource_sku
PUT /spend-budgets/:id budget.update spend_budget
PUT /tenants/:id tenant.update tenant
PUT /tenants/:id/billing tenant.billing.update tenant
PUT /tokens/:id token.update token
PUT /tools/:id tool.update tool
PUT /validate-policies/:id validate.update validate_policy
`

// auditExemptSpec lists write routes that are deliberately not audited by the
// middleware, with the reason. Line format: METHOD path | reason.
const auditExemptSpec = `
POST /auth/login | public: no session yet, login attempts are rate-limited instead
POST /auth/logout | public: ends the caller's own session
POST /auth/register | public: self-registration, no admin actor
POST /auth/sms/send | public: sends a login code, no admin actor
POST /auth/phone/status | public: phone lookup, no admin actor
POST /auth/sso/callback | public: identity-provider callback, no admin actor
POST /auth/password/forgot | public: sends a reset code to a verified address, no admin actor
POST /auth/password/reset | public: the handler writes its own auth.password.recover audit row
POST /auth/verify-email | public: token link in a mail, no admin actor
POST /auth/verify-email/resend | the caller's own mail resend, no business change
POST /auth/password | the handler writes its own auth.password audit row
POST /me/invites/decline | the caller declines an invitation, intentionally not audited
POST /members/sub-accounts | the handler writes its own audit row
POST /notifications/:id/read | the caller's own inbox read flag
POST /notifications/read-all | the caller's own inbox read flag
POST /price-plans/quote | read-only price calculation, POST only to carry a body
POST /payments/callback | public: payment-provider callback, verified by signature
POST /payments/callback/:psp | public: payment-provider callback, verified by signature
POST /kyc/face/callback | public: face-check callback, verified by FACE_CALLBACK_TOKEN
POST /studio/conversations | tenant-user content, no admin audit value
PUT /studio/conversations/:id | tenant-user content, no admin audit value
DELETE /studio/conversations/:id | tenant-user content, no admin audit value
POST /studio/references | tenant-user content, no admin audit value
DELETE /studio/references/:id | tenant-user content, no admin audit value
POST /internal/v1/tokens/:id/activate-pending | internal gateway call, no user session
POST /internal/v1/tokens/:id/touch | internal gateway call, no user session
POST /agent/v1/heartbeat | cluster agent heartbeat, bearer token, no user session
POST /agent/v1/tasks/claim | cluster agent task claim, bearer token, no user session
POST /agent/v1/tasks/:id/result | cluster agent task result, bearer token, no user session
`

type auditEntry struct {
	Action     string
	TargetType string
}

var (
	auditTable  = parseAuditSpec()
	auditExempt = parseAuditExempt()
)

func auditKey(method, path string) string {
	if !strings.HasPrefix(path, "/internal/") && !strings.HasPrefix(path, "/agent/") {
		path = "/api/v1" + path
	}
	return method + " " + path
}

func parseAuditSpec() map[string]auditEntry {
	out := map[string]auditEntry{}
	for _, line := range strings.Split(auditSpec, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) != 4 {
			panic("audit table: bad line " + line)
		}
		key := auditKey(f[0], f[1])
		if _, dup := out[key]; dup {
			panic("audit table: duplicate " + key)
		}
		out[key] = auditEntry{Action: f[2], TargetType: f[3]}
	}
	return out
}

func parseAuditExempt() map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(auditExemptSpec, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		head, reason, ok := strings.Cut(line, "|")
		f := strings.Fields(head)
		if !ok || len(f) != 2 || strings.TrimSpace(reason) == "" {
			panic("audit exempt: bad line " + line)
		}
		key := auditKey(f[0], f[1])
		if _, dup := out[key]; dup {
			panic("audit exempt: duplicate " + key)
		}
		if _, dup := auditTable[key]; dup {
			panic("audit exempt: also in table " + key)
		}
		out[key] = strings.TrimSpace(reason)
	}
	return out
}

// auditActionOptions is the deduped action names the audit table can emit.
// The list is the source of the audit page filter, not a scan of admin_audit.
func auditActionOptions() []string {
	seen := map[string]struct{}{}
	out := make([]string, 0)
	for _, line := range strings.Split(auditSpec, "\n") {
		f := strings.Fields(line)
		if len(f) != 4 {
			continue
		}
		action := f[2]
		if _, ok := seen[action]; ok {
			continue
		}
		seen[action] = struct{}{}
		out = append(out, action)
	}
	sort.Strings(out)
	return out
}

// auditRouteKey is the lookup key of the matched route.
func auditRouteKey(c *gin.Context) string {
	path := c.FullPath()
	if path == "" {
		path = c.Request.URL.Path
	}
	return c.Request.Method + " " + path
}

// auditTargetID is the object id from the route parameters, unless a handler set one.
func auditTargetID(c *gin.Context) string {
	if v, ok := c.Get(ctxAuditTargetID); ok {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	for _, name := range []string{"id", "no", "code", "docId"} {
		if v := strings.TrimSpace(c.Param(name)); v != "" {
			return v
		}
	}
	return ""
}

// auditResolve returns the audit action for the request. skip is true for
// routes that are deliberately not audited. Unlisted routes use auditMeta.
func auditResolve(c *gin.Context) (action, targetType, targetID string, skip bool) {
	key := auditRouteKey(c)
	if _, ok := auditExempt[key]; ok {
		return "", "", "", true
	}
	if e, ok := auditTable[key]; ok {
		return e.Action, e.TargetType, auditTargetID(c), false
	}
	action, targetType, targetID = auditMeta(c)
	return action, targetType, targetID, action == ""
}

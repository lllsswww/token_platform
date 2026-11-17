package controlplane

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func (s *Server) listRecharges(c *gin.Context) {
	if !normalizeBillingWindow(c) {
		return
	}
	s.proxyBillingGet(c, "/internal/v1/recharges", true)
}

func (s *Server) createRecharge(c *gin.Context) {
	if s.rejectUnverifiedEmail(c) {
		return
	}
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in map[string]any
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if id, scoped := s.scopeTenantID(c); scoped {
		in["tenant_id"] = id
	}
	if s.denyCommerceTenant(c, in["tenant_id"]) {
		return
	}
	var out gin.H
	if err := cli.Post(c.Request.Context(), "/internal/v1/recharges", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) getRecharge(c *gin.Context) {
	s.proxyBillingItem(c, "/internal/v1/recharges/"+c.Param("no"), true)
}

func (s *Server) confirmRecharge(c *gin.Context) {
	s.auditBeforeBilling(c, "/internal/v1/recharges/"+url.PathEscape(c.Param("no")))
	s.proxyBillingPost(c, "/internal/v1/recharges/"+c.Param("no")+"/confirm", nil)
}

func (s *Server) listPayments(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/payments", true)
}

func (s *Server) getPayment(c *gin.Context) {
	s.proxyBillingItem(c, "/internal/v1/payments/"+c.Param("no"), true)
}

func (s *Server) syncPayment(c *gin.Context) {
	s.proxyBillingPost(c, "/internal/v1/payments/"+c.Param("no")+"/sync", map[string]any{})
}

func (s *Server) refundPayment(c *gin.Context) {
	s.proxyBillingPost(c, "/internal/v1/payments/"+c.Param("no")+"/refund", map[string]any{})
}

func (s *Server) sandboxPay(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	no := url.PathEscape(strings.TrimSpace(c.Param("no")))
	var cur gin.H
	if err := cli.Get(c.Request.Context(), "/internal/v1/payments/"+no, nil, &cur); err != nil {
		failBilling(c, err)
		return
	}
	if s.denyIfOutsideScope(c, jsonTenantID(cur)) {
		return
	}
	var out gin.H
	if err := cli.Post(c.Request.Context(), "/internal/v1/payments/"+no+"/sandbox-pay", map[string]any{}, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) pspCallback(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	body, err := c.GetRawData()
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid body")
		return
	}
	psp := strings.TrimSpace(c.Param("psp"))
	path := "/internal/v1/payments/callback"
	if psp != "" {
		path += "/" + psp
	}
	hdr := make(http.Header)
	hdr.Set("Content-Type", c.GetHeader("Content-Type"))
	if hdr.Get("Content-Type") == "" {
		hdr.Set("Content-Type", "application/json")
	}
	for _, k := range []string{"X-PSP-Signature", "Wechatpay-Signature", "X-Alipay-Signature"} {
		if v := strings.TrimSpace(c.GetHeader(k)); v != "" {
			hdr.Set(k, v)
		}
	}
	var out gin.H
	if err := cli.PostRaw(c.Request.Context(), path, body, hdr, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) listOrders(c *gin.Context) {
	if !normalizeBillingWindow(c) {
		return
	}
	s.proxyBillingGet(c, "/internal/v1/orders", true)
}

func (s *Server) createOrder(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in map[string]any
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if id, scoped := s.scopeTenantID(c); scoped {
		in["tenant_id"] = id
	}
	if s.denyCommerceTenant(c, in["tenant_id"]) {
		return
	}
	var out gin.H
	if err := cli.Post(c.Request.Context(), "/internal/v1/orders", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) getOrder(c *gin.Context) {
	s.proxyBillingItem(c, "/internal/v1/orders/"+c.Param("no"), true)
}

func (s *Server) payOrder(c *gin.Context) {
	var in map[string]any
	_ = c.ShouldBindJSON(&in)
	s.proxyBillingPost(c, "/internal/v1/orders/"+c.Param("no")+"/pay", in)
}

func (s *Server) confirmOrder(c *gin.Context) {
	s.auditBeforeBilling(c, "/internal/v1/orders/"+url.PathEscape(c.Param("no")))
	s.proxyBillingPost(c, "/internal/v1/orders/"+c.Param("no")+"/confirm", map[string]any{})
}

func (s *Server) completeOrder(c *gin.Context) {
	s.proxyBillingPost(c, "/internal/v1/orders/"+c.Param("no")+"/complete", map[string]any{})
}

func (s *Server) closeOrder(c *gin.Context) {
	var in map[string]any
	_ = c.ShouldBindJSON(&in)
	s.proxyBillingPost(c, "/internal/v1/orders/"+c.Param("no")+"/close", in)
}

func (s *Server) refundOrder(c *gin.Context) {
	s.proxyBillingPost(c, "/internal/v1/orders/"+c.Param("no")+"/refund", map[string]any{})
}

func (s *Server) listBills(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/bills", true)
}

func (s *Server) generateBill(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in map[string]any
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if id, scoped := s.scopeTenantID(c); scoped {
		in["tenant_id"] = id
	}
	if s.denyCommerceTenant(c, in["tenant_id"]) {
		return
	}
	var out gin.H
	if err := cli.Post(c.Request.Context(), "/internal/v1/bills", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) getBill(c *gin.Context) {
	s.proxyBillingItem(c, "/internal/v1/bills/"+c.Param("no"), true)
}

func (s *Server) collectBill(c *gin.Context) {
	s.proxyBillingPost(c, "/internal/v1/bills/"+c.Param("no")+"/collect", map[string]any{})
}

func (s *Server) markBillPaid(c *gin.Context) {
	s.auditBeforeBilling(c, "/internal/v1/bills/"+url.PathEscape(c.Param("no")))
	s.proxyBillingPost(c, "/internal/v1/bills/"+c.Param("no")+"/pay", map[string]any{})
}

func (s *Server) settleBill(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		abortJSON(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	if _, tenant := ident.TenantScoped(); tenant {
		if !ident.Has("order.write") && !ident.Has("recharge.write") {
			abortJSON(c, http.StatusForbidden, "missing capability order.write|recharge.write")
			return
		}
	} else if !ident.Has("payment.settle") {
		abortJSON(c, http.StatusForbidden, "platform session required")
		return
	}
	s.proxyBillingPost(c, "/internal/v1/bills/"+c.Param("no")+"/settle", map[string]any{})
}

func (s *Server) reconcileBill(c *gin.Context) {
	s.proxyBillingPost(c, "/internal/v1/bills/"+c.Param("no")+"/reconcile", map[string]any{})
}

func (s *Server) adjustBill(c *gin.Context) {
	var in map[string]any
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	s.auditBeforeBilling(c, "/internal/v1/bills/"+url.PathEscape(c.Param("no")))
	s.proxyBillingPost(c, "/internal/v1/bills/"+c.Param("no")+"/adjust", in)
}

func (s *Server) listInvoices(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/invoices", true)
}

func (s *Server) requestInvoice(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in map[string]any
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if id, scoped := s.scopeTenantID(c); scoped {
		in["tenant_id"] = id
	}
	if s.denyCommerceTenant(c, in["tenant_id"]) {
		return
	}
	var out gin.H
	if err := cli.Post(c.Request.Context(), "/internal/v1/invoices", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) getInvoice(c *gin.Context) {
	s.proxyBillingItem(c, "/internal/v1/invoices/"+c.Param("no"), true)
}

func (s *Server) issueInvoice(c *gin.Context) {
	s.proxyBillingPost(c, "/internal/v1/invoices/"+c.Param("no")+"/issue", map[string]any{})
}

func (s *Server) creditInvoice(c *gin.Context) {
	s.auditBeforeBilling(c, "/internal/v1/invoices/"+url.PathEscape(c.Param("no")))
	s.proxyBillingPost(c, "/internal/v1/invoices/"+c.Param("no")+"/credit", map[string]any{})
}

func (s *Server) getInvoiceProfile(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	q := c.Request.URL.Query()
	if id, scoped := s.scopeTenantID(c); scoped {
		q.Set("tenant_id", strconv.FormatInt(id, 10))
	}
	if q.Get("tenant_id") == "" {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return
	}
	if s.denyCommerceTenant(c, q.Get("tenant_id")) {
		return
	}
	var out gin.H
	if err := cli.Get(c.Request.Context(), "/internal/v1/invoice-profile", q, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) updateInvoiceProfile(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in map[string]any
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if id, scoped := s.scopeTenantID(c); scoped {
		in["tenant_id"] = id
	}
	if s.denyCommerceTenant(c, in["tenant_id"]) {
		return
	}
	var out gin.H
	if err := cli.Put(c.Request.Context(), "/internal/v1/invoice-profile", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) syncInvoiceProfile(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in map[string]any
	_ = c.ShouldBindJSON(&in)
	if in == nil {
		in = map[string]any{}
	}
	if id, scoped := s.scopeTenantID(c); scoped {
		in["tenant_id"] = id
	}
	if s.denyCommerceTenant(c, in["tenant_id"]) {
		return
	}
	var out gin.H
	if err := cli.Post(c.Request.Context(), "/internal/v1/invoice-profile", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// normalizeBillingWindow checks the optional `from` / `to` of a list that is
// proxied to the billing service and rewrites them as RFC 3339 UTC. The billing
// service only reads RFC 3339 and silently ignores anything else, which would
// turn a mistyped window into an unfiltered list (and an export of everything).
// A bad value, or a window that is empty or backwards, is a 400 INVALID_FILTER
// and the request goes no further. It returns false when it has answered.
func normalizeBillingWindow(c *gin.Context) bool {
	from, to, ok := parseCreatedRange(c)
	if !ok {
		return false
	}
	q := c.Request.URL.Query()
	q.Del("from")
	q.Del("to")
	if !from.IsZero() {
		q.Set("from", from.UTC().Format(time.RFC3339Nano))
	}
	if !to.IsZero() {
		q.Set("to", to.UTC().Format(time.RFC3339Nano))
	}
	c.Request.URL.RawQuery = q.Encode()
	return true
}

func (s *Server) listReconTickets(c *gin.Context) {
	if !normalizeBillingWindow(c) {
		return
	}
	s.proxyBillingGet(c, "/internal/v1/recon-tickets", true)
}

func (s *Server) getReconTicket(c *gin.Context) {
	s.proxyBillingItem(c, "/internal/v1/recon-tickets/"+c.Param("no"), true)
}

func (s *Server) closeReconTicket(c *gin.Context) {
	var in map[string]any
	_ = c.ShouldBindJSON(&in)
	if in == nil {
		in = map[string]any{}
	}
	s.proxyBillingPost(c, "/internal/v1/recon-tickets/"+c.Param("no")+"/close", in)
}

func (s *Server) proxyBillingItem(c *gin.Context, path string, scoped bool) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var out gin.H
	if err := cli.Get(c.Request.Context(), path, nil, &out); err != nil {
		failBilling(c, err)
		return
	}
	if scoped {
		if id := jsonTenantID(out); id > 0 && s.denyIfOutsideScope(c, id) {
			return
		}
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) proxyBillingPost(c *gin.Context, path string, body any) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var out gin.H
	if err := cli.Post(c.Request.Context(), path, body, &out); err != nil {
		failBilling(c, err)
		return
	}
	id := jsonTenantID(out)
	auditTenant(c, id)
	if c.GetBool(ctxAuditWantAfter) {
		auditCapture(c, nil, out)
	}
	if id > 0 && s.denyIfOutsideScope(c, id) {
		return
	}
	c.JSON(http.StatusOK, out)
}

// auditBeforeBilling records the billing object a high-risk action is about to
// change, and asks proxyBillingPost to record the response as the "after" state.
// A failed read only means the audit row has no "before"; it never blocks the action.
func (s *Server) auditBeforeBilling(c *gin.Context, path string) {
	cli := s.billingClient()
	if cli == nil {
		return
	}
	var cur gin.H
	if err := cli.Get(c.Request.Context(), path, nil, &cur); err != nil {
		return
	}
	auditCapture(c, cur, nil)
	c.Set(ctxAuditWantAfter, true)
}

func (s *Server) denyCommerceTenant(c *gin.Context, raw any) bool {
	id := anyTenantID(raw)
	if id <= 0 {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return true
	}
	return s.denyIfOutsideScope(c, id)
}

func jsonTenantID(out gin.H) int64 {
	return anyTenantID(out["tenant_id"])
}

func anyTenantID(raw any) int64 {
	switch v := raw.(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		return n
	default:
		return 0
	}
}

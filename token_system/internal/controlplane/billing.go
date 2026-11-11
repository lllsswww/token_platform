package controlplane

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"token_system/internal/billing"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

func (s *Server) billingClient() *billing.Client {
	if s == nil || s.Billing == nil {
		return nil
	}
	return s.Billing
}

func (s *Server) requireBilling(c *gin.Context) *billing.Client {
	cli := s.billingClient()
	if cli == nil {
		failCode(c, http.StatusServiceUnavailable, "billing service is not configured", "BILLING_NOT_CONFIGURED")
		return nil
	}
	return cli
}

func (s *Server) listAccounts(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	q := url.Values{}
	if id, scoped := s.scopeTenantID(c); scoped {
		q.Set("tenant_id", strconv.FormatInt(id, 10))
	} else if t := strings.TrimSpace(c.Query("tenant_id")); t != "" {
		q.Set("tenant_id", t)
	}
	var out gin.H
	if err := cli.Get(c.Request.Context(), "/internal/v1/accounts", q, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) getAccount(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var out billing.AccountDTO
	if err := cli.Get(c.Request.Context(), "/internal/v1/accounts/"+strconv.FormatInt(id, 10), nil, &out); err != nil {
		failBilling(c, err)
		return
	}
	if s.denyIfOutsideScope(c, out.TenantID) {
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) updateAccountCredit(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	prev, err := s.accountForWrite(c, id)
	if err != nil {
		return
	}
	var in map[string]any
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if creditRaised(prev.CreditLimit, in["credit_limit"]) {
		verified, err := s.Store.TenantKYCVerified(prev.TenantID)
		if err != nil {
			fail(c, http.StatusInternalServerError, err.Error())
			return
		}
		if !verified {
			failCode(c, http.StatusForbidden, "kyc required", "KYC_REQUIRED")
			return
		}
	}
	var out billing.AccountDTO
	if err := cli.Put(c.Request.Context(), "/internal/v1/accounts/"+strconv.FormatInt(id, 10), in, &out); err != nil {
		failBilling(c, err)
		return
	}
	auditCapture(c, prev, out)
	auditTenant(c, prev.TenantID)
	c.JSON(http.StatusOK, out)
}

func (s *Server) accountForWrite(c *gin.Context, id int64) (billing.AccountDTO, error) {
	cli := s.requireBilling(c)
	if cli == nil {
		return billing.AccountDTO{}, errors.New("billing unavailable")
	}
	var out billing.AccountDTO
	if err := cli.Get(c.Request.Context(), "/internal/v1/accounts/"+strconv.FormatInt(id, 10), nil, &out); err != nil {
		failBilling(c, err)
		return billing.AccountDTO{}, err
	}
	if s.denyIfOutsideScope(c, out.TenantID) {
		return billing.AccountDTO{}, errors.New("outside scope")
	}
	return out, nil
}

func (s *Server) testTopup(c *gin.Context) {
	fail(c, http.StatusGone, "test topup is disabled; create a recharge and confirm arrival")
}

func (s *Server) listLedger(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/ledger", true)
}

func (s *Server) listHolds(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/holds", true)
}

func (s *Server) listAnomalies(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/anomalies", true)
}

func (s *Server) listTopups(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/topups", true)
}

func (s *Server) listCredits(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/credits", true)
}

func (s *Server) grantCredit(c *gin.Context) {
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
	tid, _ := jsonNumber(in["tenant_id"])
	if s.denyIfOutsideScope(c, tid) {
		return
	}
	in["kind"] = "gift"
	delete(in, "order_no")
	delete(in, "bundle_id")
	var out gin.H
	if err := cli.Post(c.Request.Context(), "/internal/v1/credits", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	auditCapture(c, nil, out)
	auditTenant(c, tid)
	c.JSON(http.StatusCreated, out)
}

func creditRaised(old string, raw any) bool {
	nextRaw := ""
	switch v := raw.(type) {
	case nil:
		return false
	case string:
		nextRaw = strings.TrimSpace(v)
	case float64:
		nextRaw = strconv.FormatFloat(v, 'f', -1, 64)
	default:
		nextRaw = strings.TrimSpace(fmt.Sprint(v))
	}
	if nextRaw == "" {
		return false
	}
	next, err := decimal.NewFromString(nextRaw)
	if err != nil {
		return false
	}
	prev, err := decimal.NewFromString(strings.TrimSpace(old))
	if err != nil {
		prev = decimal.Zero
	}
	return next.GreaterThan(prev)
}

func jsonNumber(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case string:
		i, err := strconv.ParseInt(strings.TrimSpace(n), 10, 64)
		return i, err == nil
	default:
		return 0, false
	}
}

func (s *Server) listPrices(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/price-plans", false)
}

func (s *Server) createPrice(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in billing.PriceWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	var out billing.PricePlanDTO
	if err := cli.Post(c.Request.Context(), "/internal/v1/price-plans", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusCreated, out)
}

func (s *Server) updatePrice(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in billing.PriceWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	var out billing.PricePlanDTO
	if err := cli.Put(c.Request.Context(), "/internal/v1/price-plans/"+strconv.FormatInt(id, 10), in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) publishPrice(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in map[string]any
	_ = c.ShouldBindJSON(&in)
	s.auditBeforeBilling(c, "/internal/v1/price-plans/"+strconv.FormatInt(id, 10))
	var out billing.PricePlanDTO
	if err := cli.Post(c.Request.Context(), "/internal/v1/price-plans/"+strconv.FormatInt(id, 10)+"/publish", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	auditCapture(c, nil, out)
	c.JSON(http.StatusOK, out)
}

func (s *Server) retirePrice(c *gin.Context) {
	s.postPriceAction(c, "retire")
}

func (s *Server) restorePrice(c *gin.Context) {
	s.postPriceAction(c, "restore")
}

func (s *Server) postPriceAction(c *gin.Context, action string) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	s.auditBeforeBilling(c, "/internal/v1/price-plans/"+strconv.FormatInt(id, 10))
	var out billing.PricePlanDTO
	if err := cli.Post(c.Request.Context(), "/internal/v1/price-plans/"+strconv.FormatInt(id, 10)+"/"+action, map[string]any{}, &out); err != nil {
		failBilling(c, err)
		return
	}
	auditCapture(c, nil, out)
	c.JSON(http.StatusOK, out)
}

func (s *Server) deletePrice(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	s.auditBeforeBilling(c, "/internal/v1/price-plans/"+strconv.FormatInt(id, 10))
	var out gin.H
	if err := cli.Delete(c.Request.Context(), "/internal/v1/price-plans/"+strconv.FormatInt(id, 10), &out); err != nil {
		failBilling(c, err)
		return
	}
	auditCapture(c, nil, gin.H{"deleted": true, "id": id})
	c.JSON(http.StatusOK, out)
}

func (s *Server) quotePrice(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in billing.QuoteReq
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if id, ok := s.scopeTenantID(c); ok {
		in.TenantID = id
	}
	var out billing.QuoteDTO
	if err := cli.Post(c.Request.Context(), "/internal/v1/price-plans/quote", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) effectivePrices(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/price-plans/effective", true)
}

func (s *Server) listFX(c *gin.Context) {
	s.proxyBillingGet(c, "/internal/v1/exchange-rates", false)
}

func (s *Server) createFX(c *gin.Context) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	var in billing.FXWrite
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	var out billing.ExchangeRateDTO
	if err := cli.Post(c.Request.Context(), "/internal/v1/exchange-rates", in, &out); err != nil {
		failBilling(c, err)
		return
	}
	auditCapture(c, nil, out)
	c.JSON(http.StatusCreated, out)
}

func (s *Server) proxyBillingGet(c *gin.Context, path string, scoped bool) {
	cli := s.requireBilling(c)
	if cli == nil {
		return
	}
	q := c.Request.URL.Query()
	if scoped {
		if id, ok := s.scopeTenantID(c); ok {
			q.Set("tenant_id", strconv.FormatInt(id, 10))
		}
	}
	var out gin.H
	if err := cli.Get(c.Request.Context(), path, q, &out); err != nil {
		failBilling(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

func (s *Server) ensureTenantAccount(tenantID int64) {
	if s.Billing == nil || tenantID <= 0 {
		return
	}
	_ = s.Billing.EnsureAccount(context.Background(), tenantID)
}

func failBilling(c *gin.Context, err error) {
	if err == nil {
		return
	}
	var rpc billing.RPCError
	if errors.As(err, &rpc) {
		failErrCode(c, rpc.Status, rpc.Message, rpc.Code)
		return
	}
	switch {
	case errors.Is(err, billing.ErrInsufficientBalance):
		fail(c, http.StatusPaymentRequired, err.Error())
	case errors.Is(err, billing.ErrCreditLimitExceeded):
		failCode(c, http.StatusForbidden, err.Error(), "CREDIT_LIMIT_EXCEEDED")
	case errors.Is(err, billing.ErrInvalidAmount), errors.Is(err, billing.ErrInvalidModel), errors.Is(err, billing.ErrInvalidRules), errors.Is(err, billing.ErrInvalidFX), errors.Is(err, billing.ErrNotDraft), errors.Is(err, billing.ErrAlreadyPublished), errors.Is(err, billing.ErrNotPublished), errors.Is(err, billing.ErrNotRetired):
		fail(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, billing.ErrTestTopupDisabled):
		fail(c, http.StatusGone, err.Error())
	default:
		msg := err.Error()
		if strings.Contains(msg, "not found") {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusBadGateway, msg)
	}
}

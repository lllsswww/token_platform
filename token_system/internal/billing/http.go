package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type HTTPAPI struct {
	Svc *Service
}

func (h *HTTPAPI) Handler() http.Handler {
	return h.Mux()
}

func (h *HTTPAPI) Mux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", h.health)
	mux.HandleFunc("/rpc/Freeze", h.rpcFreeze)
	mux.HandleFunc("/rpc/Release", h.rpcRelease)
	mux.HandleFunc("/rpc/EnsureAccount", h.rpcEnsure)
	mux.HandleFunc("/internal/v1/accounts", h.accounts)
	mux.HandleFunc("/internal/v1/accounts/", h.accountItem)
	mux.HandleFunc("/internal/v1/ledger", h.ledger)
	mux.HandleFunc("/internal/v1/holds", h.holds)
	mux.HandleFunc("/internal/v1/anomalies", h.anomalies)
	mux.HandleFunc("/internal/v1/price-plans", h.prices)
	mux.HandleFunc("/internal/v1/price-plans/", h.priceItem)
	mux.HandleFunc("/internal/v1/exchange-rates", h.exchangeRates)
	mux.HandleFunc("/internal/v1/topups", h.topups)
	mux.HandleFunc("/internal/v1/charges", h.charges)
	mux.HandleFunc("/internal/v1/credits", h.credits)
	return mux
}

func (h *HTTPAPI) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *HTTPAPI) rpcFreeze(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in FreezeReq
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	out, err := h.Svc.Freeze(r.Context(), in)
	if err != nil {
		writeMappedErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *HTTPAPI) rpcRelease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in ReleaseReq
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	ok, err := h.Svc.Release(r.Context(), in)
	if err != nil {
		code, msg := MapRPCError(err)
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"released": ok})
}

func (h *HTTPAPI) rpcEnsure(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		TenantID int64 `json:"tenant_id"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	acct, err := h.Svc.Store.EnsureAccount(r.Context(), in.TenantID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"account_id": acct.AccountID})
}

func (h *HTTPAPI) accounts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, _ := strconv.ParseInt(r.URL.Query().Get("tenant_id"), 10, 64)
	items, err := h.Svc.Store.ListAccounts(r.Context(), tenantID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]AccountDTO, 0, len(items))
	for _, a := range items {
		out = append(out, a.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (h *HTTPAPI) accountItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/v1/accounts/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	if len(parts) == 2 && parts[1] == "test-topup" && r.Method == http.MethodPost {
		var in struct {
			Amount   string `json:"amount"`
			TenantID int64  `json:"tenant_id"`
		}
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		acct, err := h.Svc.GetAccountOrTenant(r.Context(), id)
		if err != nil {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		out, err := h.Svc.TestTopup(r.Context(), acct.TenantID, in.Amount)
		if err != nil {
			code, msg := MapRPCError(err)
			writeErr(w, code, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	if r.Method == http.MethodPut && len(parts) == 1 {
		var in struct {
			CreditLimit string `json:"credit_limit"`
		}
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		out, err := h.Svc.UpdateCreditLimit(r.Context(), id, in.CreditLimit)
		if err != nil {
			writeMappedErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	acct, err := h.Svc.Store.GetAccount(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	writeJSON(w, http.StatusOK, acct.ToDTO())
}

func (s *Service) GetAccountOrTenant(ctx context.Context, accountID int64) (Account, error) {
	return s.Store.GetAccount(ctx, accountID)
}

func (s *Service) UpdateCreditLimit(ctx context.Context, accountID int64, amount string) (Account, error) {
	limit, err := parseMoney(amount)
	if err != nil {
		return Account{}, err
	}
	if err := s.Store.UpdateCreditLimit(ctx, accountID, limit); err != nil {
		return Account{}, err
	}
	return s.Store.GetAccount(ctx, accountID)
}

func (h *HTTPAPI) ledger(w http.ResponseWriter, r *http.Request) {
	items, total, err := h.Svc.Store.ListLedger(r.Context(), queryFilter(r))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]LedgerDTO, 0, len(items))
	for _, it := range items {
		out = append(out, it.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": pageOf(r), "page_size": sizeOf(r)})
}

func (h *HTTPAPI) holds(w http.ResponseWriter, r *http.Request) {
	items, total, err := h.Svc.Store.ListHolds(r.Context(), queryFilter(r))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]HoldDTO, 0, len(items))
	for _, it := range items {
		out = append(out, it.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": pageOf(r), "page_size": sizeOf(r)})
}

func (h *HTTPAPI) anomalies(w http.ResponseWriter, r *http.Request) {
	items, err := h.Svc.Store.ListAnomalies(r.Context(), queryFilter(r))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]AnomalyDTO, 0, len(items))
	for _, it := range items {
		out = append(out, it.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (h *HTTPAPI) topups(w http.ResponseWriter, r *http.Request) {
	tenantID, _ := strconv.ParseInt(r.URL.Query().Get("tenant_id"), 10, 64)
	items, err := h.Svc.Store.ListTopups(r.Context(), tenantID, 30)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]TestTopupDTO, 0, len(items))
	for _, it := range items {
		out = append(out, it.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (h *HTTPAPI) prices(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		if r.URL.Query().Get("current") == "1" {
			items, err := h.Svc.CurrentEffective(r.Context())
			if err != nil {
				writeErr(w, http.StatusInternalServerError, err.Error())
				return
			}
			out := make([]PricePlanDTO, 0, len(items))
			for _, it := range items {
				out = append(out, it.ToDTO())
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": out})
			return
		}
		items, err := h.Svc.Store.ListPricesFiltered(r.Context(), PriceFilter{
			Model:   strings.TrimSpace(r.URL.Query().Get("public_model")),
			SKUCode: strings.TrimSpace(r.URL.Query().Get("sku_code")),
			Status:  strings.TrimSpace(r.URL.Query().Get("status")),
		})
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]PricePlanDTO, 0, len(items))
		for _, it := range items {
			out = append(out, it.ToDTO())
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out})
	case http.MethodPost:
		var in PriceWrite
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		p, err := h.Svc.CreateDraft(r.Context(), in)
		if err != nil {
			code, msg := MapRPCError(err)
			writeErr(w, code, msg)
			return
		}
		writeJSON(w, http.StatusCreated, p.ToDTO())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPAPI) priceItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/v1/price-plans/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	if parts[0] == "quote" && r.Method == http.MethodPost {
		var in QuoteReq
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		out, err := h.Svc.Quote(r.Context(), in)
		if err != nil {
			writeMappedErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
		return
	}
	if parts[0] == "effective" && r.Method == http.MethodGet {
		tenantID, _ := strconv.ParseInt(r.URL.Query().Get("tenant_id"), 10, 64)
		items, err := h.Svc.ResolvedPrices(r.Context(), tenantID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]PricePlanDTO, 0, len(items))
		for _, it := range items {
			out = append(out, it.ToDTO())
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out})
		return
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	if len(parts) == 1 && r.Method == http.MethodGet {
		p, err := h.Svc.Store.GetPrice(r.Context(), id)
		if err != nil {
			writeErr(w, http.StatusNotFound, "not found")
			return
		}
		writeJSON(w, http.StatusOK, p.ToDTO())
		return
	}
	if len(parts) == 1 && r.Method == http.MethodPut {
		var in PriceWrite
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		p, err := h.Svc.UpdateDraft(r.Context(), id, in)
		if err != nil {
			code, msg := MapRPCError(err)
			writeErr(w, code, msg)
			return
		}
		writeJSON(w, http.StatusOK, p.ToDTO())
		return
	}
	if len(parts) == 1 && r.Method == http.MethodDelete {
		if err := h.Svc.DeleteDraft(r.Context(), id); err != nil {
			code, msg := MapRPCError(err)
			writeErr(w, code, msg)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if len(parts) == 2 && parts[1] == "publish" && r.Method == http.MethodPost {
		var in struct {
			EffectiveFrom string `json:"effective_from"`
			EffectiveTo   string `json:"effective_to"`
		}
		_ = decodeJSON(r, &in)
		var at time.Time
		if strings.TrimSpace(in.EffectiveFrom) != "" {
			at, _ = time.Parse(time.RFC3339Nano, in.EffectiveFrom)
			if at.IsZero() {
				at, _ = time.Parse(time.RFC3339, in.EffectiveFrom)
			}
		}
		var to time.Time
		if v := strings.TrimSpace(in.EffectiveTo); v != "" {
			var perr error
			to, perr = time.Parse(time.RFC3339Nano, v)
			if perr != nil {
				to, perr = time.Parse(time.RFC3339, v)
			}
			if perr != nil {
				// An end that cannot be read must not silently become "no end".
				code, msg := MapRPCError(fmt.Errorf("%w：失效时间格式应为 RFC3339", ErrInvalidWindow))
				writeErr(w, code, msg)
				return
			}
		}
		p, err := h.Svc.Publish(r.Context(), id, at, to)
		if err != nil {
			code, msg := MapRPCError(err)
			writeErr(w, code, msg)
			return
		}
		writeJSON(w, http.StatusOK, p.ToDTO())
		return
	}
	if len(parts) == 2 && parts[1] == "retire" && r.Method == http.MethodPost {
		p, err := h.Svc.Retire(r.Context(), id)
		if err != nil {
			code, msg := MapRPCError(err)
			writeErr(w, code, msg)
			return
		}
		writeJSON(w, http.StatusOK, p.ToDTO())
		return
	}
	if len(parts) == 2 && parts[1] == "restore" && r.Method == http.MethodPost {
		p, err := h.Svc.Restore(r.Context(), id)
		if err != nil {
			code, msg := MapRPCError(err)
			writeErr(w, code, msg)
			return
		}
		writeJSON(w, http.StatusOK, p.ToDTO())
		return
	}
	http.NotFound(w, r)
}

func (h *HTTPAPI) exchangeRates(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, err := h.Svc.Store.ListRates(r.Context())
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]ExchangeRateDTO, 0, len(items))
		for _, it := range items {
			out = append(out, it.ToDTO())
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out})
	case http.MethodPost:
		var in FXWrite
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		row, err := h.Svc.AppendRate(r.Context(), in)
		if err != nil {
			writeMappedErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, row.ToDTO())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func queryFilter(r *http.Request) ListFilter {
	q := r.URL.Query()
	tenantID, _ := strconv.ParseInt(q.Get("tenant_id"), 10, 64)
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	return ListFilter{
		TenantID:  tenantID,
		RequestID: strings.TrimSpace(q.Get("request_id")),
		Type:      strings.TrimSpace(q.Get("type")),
		Status:    strings.TrimSpace(q.Get("status")),
		Model:     strings.TrimSpace(q.Get("model")),
		From:      parseFilterTime(q.Get("from")),
		To:        parseFilterTime(q.Get("to")),
		Page:      page,
		PageSize:  size,
	}
}

func parseFilterTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t
	}
	return time.Time{}
}

func (h *HTTPAPI) charges(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		TenantID     int64  `json:"tenant_id"`
		RequestID    string `json:"request_id"`
		SKUCode      string `json:"sku_code"`
		Kind         string `json:"kind"`
		Amount       string `json:"amount"`
		PriceVersion int    `json:"price_version"`
		Strict       bool   `json:"strict"`
		CashOnly     bool   `json:"cash_only"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	amt, err := parseMoney(in.Amount)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.Svc.DirectCharge(r.Context(), DirectChargeReq{
		TenantID:     in.TenantID,
		RequestID:    in.RequestID,
		SKUCode:      in.SKUCode,
		Kind:         in.Kind,
		Amount:       amt,
		PriceVersion: in.PriceVersion,
		Strict:       in.Strict,
		CashOnly:     in.CashOnly,
	}); err != nil {
		code, msg := MapRPCError(err)
		writeErr(w, code, msg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (h *HTTPAPI) credits(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		tenantID, _ := strconv.ParseInt(r.URL.Query().Get("tenant_id"), 10, 64)
		items, err := h.Svc.Store.ListWallets(r.Context(), tenantID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		out := make([]CreditWalletDTO, 0, len(items))
		for _, wlt := range items {
			out = append(out, wlt.ToDTO())
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out, "carry_over": false})
	case http.MethodPost:
		var in struct {
			TenantID  int64  `json:"tenant_id"`
			Kind      string `json:"kind"`
			BundleID  int64  `json:"bundle_id"`
			OrderNo   string `json:"order_no"`
			Remaining string `json:"remaining"`
			Currency  string `json:"currency"`
			ExpireAt  string `json:"expire_at"`
		}
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		amt, err := parseMoney(in.Remaining)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		exp, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(in.ExpireAt))
		if err != nil {
			exp, err = time.Parse(time.RFC3339, strings.TrimSpace(in.ExpireAt))
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "expire_at must be RFC3339")
			return
		}
		wlt, err := h.Svc.GrantWallet(r.Context(), GrantWalletReq{
			TenantID:  in.TenantID,
			Kind:      in.Kind,
			BundleID:  in.BundleID,
			OrderNo:   in.OrderNo,
			Remaining: amt,
			Currency:  in.Currency,
			ExpireAt:  exp,
		})
		if err != nil {
			writeMappedErr(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, wlt.ToDTO())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func pageOf(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if n < 1 {
		return 1
	}
	return n
}

func sizeOf(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if n < 1 {
		return 20
	}
	return n
}

func decodeJSON(r *http.Request, dest any) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	return json.Unmarshal(body, dest)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func writeMappedErr(w http.ResponseWriter, err error) {
	status, msg := MapRPCError(err)
	body := map[string]any{"error": msg}
	if code := RPCErrCode(err); code != "" {
		body["code"] = code
	}
	writeJSON(w, status, body)
}

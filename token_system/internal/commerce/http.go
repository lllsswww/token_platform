package commerce

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

type HTTPAPI struct {
	Svc *Service
}

func Register(mux *http.ServeMux, svc *Service) {
	h := &HTTPAPI{Svc: svc}
	mux.HandleFunc("/internal/v1/recharges", h.recharges)
	mux.HandleFunc("/internal/v1/recharges/", h.rechargeItem)
	mux.HandleFunc("/internal/v1/orders", h.orders)
	mux.HandleFunc("/internal/v1/orders/", h.orderItem)
	mux.HandleFunc("/internal/v1/payments", h.payments)
	mux.HandleFunc("/internal/v1/payments/", h.paymentItem)
	mux.HandleFunc("/internal/v1/bills", h.bills)
	mux.HandleFunc("/internal/v1/bills/", h.billItem)
	mux.HandleFunc("/internal/v1/invoices", h.invoices)
	mux.HandleFunc("/internal/v1/invoices/", h.invoiceItem)
	mux.HandleFunc("/internal/v1/invoice-profile", h.invoiceProfile)
	mux.HandleFunc("/internal/v1/recon-tickets", h.reconTickets)
	mux.HandleFunc("/internal/v1/recon-tickets/", h.reconTicketItem)
}

func (h *HTTPAPI) recharges(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, total, err := h.Svc.Store.ListRecharges(r.Context(), queryFilter(r))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "INTERNAL", err.Error())
			return
		}
		out := make([]RechargeDTO, 0, len(items))
		for _, it := range items {
			if it.Payment != nil {
				pay := h.Svc.decoratePayment(*it.Payment)
				it.Payment = &pay
			}
			out = append(out, it.ToDTO())
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": pageOf(r), "page_size": sizeOf(r)})
	case http.MethodPost:
		var in CreateRechargeIn
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid json")
			return
		}
		if in.IdemKey == "" {
			in.IdemKey = r.Header.Get("Idempotency-Key")
		}
		out, err := h.Svc.CreateRecharge(r.Context(), in)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusCreated, out.ToDTO())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPAPI) rechargeItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/v1/recharges/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	no := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		out, err := h.Svc.Store.GetRecharge(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(wrapNotFound(err))
			writeErr(w, code, name, msg)
			return
		}
		if out.Payment != nil {
			pay := h.Svc.decoratePayment(*out.Payment)
			out.Payment = &pay
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	if len(parts) == 2 && parts[1] == "confirm" && r.Method == http.MethodPost {
		out, err := h.Svc.ConfirmRecharge(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	http.NotFound(w, r)
}

func (h *HTTPAPI) orders(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, total, err := h.Svc.Store.ListOrders(r.Context(), queryFilter(r))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "INTERNAL", err.Error())
			return
		}
		out := make([]OrderDTO, 0, len(items))
		for _, it := range items {
			out = append(out, it.ToDTO())
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": pageOf(r), "page_size": sizeOf(r)})
	case http.MethodPost:
		var in CreateOrderIn
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid json")
			return
		}
		if in.IdemKey == "" {
			in.IdemKey = r.Header.Get("Idempotency-Key")
		}
		out, err := h.Svc.CreateOrder(r.Context(), in)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusCreated, out.ToDTO())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPAPI) orderItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/v1/orders/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	no := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		out, err := h.Svc.Store.GetOrder(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(wrapNotFound(err))
			writeErr(w, code, name, msg)
			return
		}
		for i := range out.Payments {
			out.Payments[i] = h.Svc.decoratePayment(out.Payments[i])
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	if len(parts) != 2 || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var (
		out Order
		err error
	)
	switch parts[1] {
	case "pay":
		var in struct {
			PSP string `json:"psp"`
		}
		_ = decodeJSON(r, &in)
		if in.PSP == "" {
			in.PSP = r.URL.Query().Get("psp")
		}
		out, err = h.Svc.PayOrder(r.Context(), no, r.Header.Get("Idempotency-Key"), in.PSP)
	case "confirm":
		out, err = h.Svc.ConfirmOrder(r.Context(), no)
	case "complete":
		out, err = h.Svc.CompleteOrder(r.Context(), no)
	case "close":
		var in struct {
			Reason string `json:"reason"`
		}
		_ = decodeJSON(r, &in)
		out, err = h.Svc.CloseOrder(r.Context(), no, in.Reason)
	case "refund":
		out, err = h.Svc.RefundOrder(r.Context(), no)
	default:
		http.NotFound(w, r)
		return
	}
	if err != nil {
		code, name, msg := MapError(err)
		writeErr(w, code, name, msg)
		return
	}
	writeJSON(w, http.StatusOK, out.ToDTO())
}

func (h *HTTPAPI) payments(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	f := queryFilter(r)
	f.PSP = strings.TrimSpace(r.URL.Query().Get("psp"))
	items, total, err := h.Svc.ListPaymentViews(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", err.Error())
		return
	}
	out := make([]PaymentDTO, 0, len(items))
	for _, it := range items {
		out = append(out, it.ToDTO())
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": pageOf(r), "page_size": sizeOf(r)})
}

func (h *HTTPAPI) paymentItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/v1/payments/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	if parts[0] == "callback" {
		h.callback(w, r, strings.Join(parts[1:], "/"))
		return
	}
	no := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		out, err := h.Svc.GetPaymentView(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	if len(parts) != 2 || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	switch parts[1] {
	case "sync":
		out, err := h.Svc.SyncPayment(r.Context(), no)
		if err != nil && err != ErrPaymentIdempotentReplay {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		if err == ErrPaymentIdempotentReplay {
			writeJSON(w, http.StatusOK, out.ToDTO())
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
	case "refund":
		out, err := h.Svc.RefundPayment(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
	case "sandbox-pay":
		out, err := h.Svc.SandboxPay(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
	default:
		http.NotFound(w, r)
	}
}

func (h *HTTPAPI) callback(w http.ResponseWriter, r *http.Request, psp string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if psp == "" {
		psp = r.URL.Query().Get("psp")
	}
	ack, err := h.Svc.HandleCallback(r.Context(), psp, CallbackReq{
		Body:      body,
		Signature: firstHeader(r, "X-PSP-Signature", "Wechatpay-Signature", "X-Alipay-Signature"),
		PSP:       psp,
	})
	if err != nil {
		code, name, msg := MapError(err)
		writeErr(w, code, name, msg)
		return
	}
	writeJSON(w, http.StatusOK, ack)
}

func firstHeader(r *http.Request, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(r.Header.Get(k)); v != "" {
			return v
		}
	}
	return ""
}

func (h *HTTPAPI) bills(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, total, err := h.Svc.Store.ListBills(r.Context(), queryFilter(r))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "INTERNAL", err.Error())
			return
		}
		out := make([]BillDTO, 0, len(items))
		for i := range items {
			h.Svc.AttachRecon(r.Context(), &items[i])
			out = append(out, items[i].ToDTO())
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": pageOf(r), "page_size": sizeOf(r)})
	case http.MethodPost:
		var in GenerateBillIn
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid json")
			return
		}
		out, err := h.Svc.GenerateBill(r.Context(), in)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusCreated, out.ToDTO())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPAPI) billItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/v1/bills/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	no := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		out, err := h.Svc.Store.GetBill(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(wrapNotFound(err))
			writeErr(w, code, name, msg)
			return
		}
		h.Svc.AttachRecon(r.Context(), &out)
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		switch parts[1] {
		case "collect":
			out, err := h.Svc.CollectBill(r.Context(), no, r.URL.Query().Get("psp"))
			if err != nil {
				code, name, msg := MapError(err)
				writeErr(w, code, name, msg)
				return
			}
			writeJSON(w, http.StatusOK, out.ToDTO())
			return
		case "pay":
			out, err := h.Svc.MarkBillPaid(r.Context(), no)
			if err != nil {
				code, name, msg := MapError(err)
				writeErr(w, code, name, msg)
				return
			}
			writeJSON(w, http.StatusOK, out.ToDTO())
			return
		case "settle":
			out, err := h.Svc.SettleBill(r.Context(), no)
			if err != nil {
				code, name, msg := MapError(err)
				writeErr(w, code, name, msg)
				return
			}
			writeJSON(w, http.StatusOK, out.ToDTO())
			return
		case "reconcile":
			out, err := h.Svc.Store.GetBill(r.Context(), no)
			if err != nil {
				code, name, msg := MapError(wrapNotFound(err))
				writeErr(w, code, name, msg)
				return
			}
			out = h.Svc.withRecon(r.Context(), out)
			writeJSON(w, http.StatusOK, out.ToDTO())
			return
		case "adjust":
			var in struct {
				Amount string `json:"amount"`
				Reason string `json:"reason"`
			}
			if err := decodeJSON(r, &in); err != nil {
				writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid json")
				return
			}
			amt, err := decimal.NewFromString(strings.TrimSpace(in.Amount))
			if err != nil || amt.IsNegative() {
				writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid amount")
				return
			}
			out, err := h.Svc.AdjustBill(r.Context(), no, amt, in.Reason)
			if err != nil {
				code, name, msg := MapError(err)
				writeErr(w, code, name, msg)
				return
			}
			writeJSON(w, http.StatusOK, out.ToDTO())
			return
		}
	}
	http.NotFound(w, r)
}

func (h *HTTPAPI) invoices(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		items, total, err := h.Svc.ListInvoices(r.Context(), queryFilter(r))
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "INTERNAL", err.Error())
			return
		}
		out := make([]InvoiceDTO, 0, len(items))
		for _, it := range items {
			out = append(out, it.ToDTO())
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": pageOf(r), "page_size": sizeOf(r)})
	case http.MethodPost:
		var in RequestInvoiceIn
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid json")
			return
		}
		out, err := h.Svc.RequestInvoice(r.Context(), in)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusCreated, out.ToDTO())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPAPI) invoiceItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/v1/invoices/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	no := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		out, err := h.Svc.GetInvoice(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(wrapNotFound(err))
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	if len(parts) == 2 && r.Method == http.MethodPost {
		switch parts[1] {
		case "issue":
			out, err := h.Svc.FakeIssue(r.Context(), no)
			if err != nil {
				code, name, msg := MapError(err)
				writeErr(w, code, name, msg)
				return
			}
			writeJSON(w, http.StatusOK, out.ToDTO())
			return
		case "credit":
			out, err := h.Svc.CreditInvoice(r.Context(), no)
			if err != nil {
				code, name, msg := MapError(err)
				writeErr(w, code, name, msg)
				return
			}
			writeJSON(w, http.StatusOK, out.ToDTO())
			return
		}
	}
	http.NotFound(w, r)
}

func (h *HTTPAPI) invoiceProfile(w http.ResponseWriter, r *http.Request) {
	tenantID, _ := strconv.ParseInt(r.URL.Query().Get("tenant_id"), 10, 64)
	switch r.Method {
	case http.MethodGet:
		if tenantID <= 0 {
			writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "tenant_id is required")
			return
		}
		out, err := h.Svc.GetInvoiceProfile(r.Context(), tenantID)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
	case http.MethodPut:
		var in UpdateInvoiceProfileIn
		if err := decodeJSON(r, &in); err != nil {
			writeErr(w, http.StatusBadRequest, "INVALID_REQUEST", "invalid json")
			return
		}
		if in.TenantID <= 0 {
			in.TenantID = tenantID
		}
		out, err := h.Svc.UpdateInvoiceProfile(r.Context(), in)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
	case http.MethodPost:
		// Sync from KYC.
		var in struct {
			TenantID int64 `json:"tenant_id"`
		}
		_ = decodeJSON(r, &in)
		if in.TenantID <= 0 {
			in.TenantID = tenantID
		}
		out, err := h.Svc.SyncProfile(r.Context(), in.TenantID)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *HTTPAPI) reconTickets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	tenantID, _ := strconv.ParseInt(q.Get("tenant_id"), 10, 64)
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	filter := ReconTicketFilter{
		TenantID: tenantID,
		BillNo:   strings.TrimSpace(q.Get("bill_no")),
		Status:   strings.TrimSpace(q.Get("status")),
		Page:     page,
		PageSize: size,
		Query:    q.Get("q"),
		Sort:     q.Get("sort"),
		Order:    q.Get("order"),
		From:     parseFilterTime(q.Get("from")),
		To:       parseFilterTime(q.Get("to")),
	}
	items, total, err := h.Svc.ListReconTickets(r.Context(), filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "INTERNAL", err.Error())
		return
	}
	out := make([]ReconTicketDTO, 0, len(items))
	for _, it := range items {
		out = append(out, it.ToDTO())
	}
	// Echo the page size actually applied (capped), not the requested one.
	effSize, _ := filter.LimitOffset()
	writeJSON(w, http.StatusOK, map[string]any{"items": out, "total": total, "page": pageOf(r), "page_size": effSize})
}

func (h *HTTPAPI) reconTicketItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/internal/v1/recon-tickets/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	no := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		out, err := h.Svc.GetReconTicket(r.Context(), no)
		if err != nil {
			code, name, msg := MapError(wrapNotFound(err))
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	if len(parts) == 2 && parts[1] == "close" && r.Method == http.MethodPost {
		var in struct {
			Reason string `json:"reason"`
		}
		_ = decodeJSON(r, &in)
		out, err := h.Svc.CloseReconTicket(r.Context(), no, in.Reason)
		if err != nil {
			code, name, msg := MapError(err)
			writeErr(w, code, name, msg)
			return
		}
		writeJSON(w, http.StatusOK, out.ToDTO())
		return
	}
	http.NotFound(w, r)
}

func queryFilter(r *http.Request) ListFilter {
	q := r.URL.Query()
	tenantID, _ := strconv.ParseInt(q.Get("tenant_id"), 10, 64)
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	return ListFilter{
		TenantID: tenantID,
		Status:   strings.TrimSpace(q.Get("status")),
		PSP:      strings.TrimSpace(q.Get("psp")),
		From:     parseFilterTime(q.Get("from")),
		To:       parseFilterTime(q.Get("to")),
		Page:     page,
		PageSize: size,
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

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "code": code})
}

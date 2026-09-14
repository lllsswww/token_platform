package commerce

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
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
	mux.HandleFunc("/internal/v1/payments/callback", h.callback)
	mux.HandleFunc("/internal/v1/bills", h.bills)
	mux.HandleFunc("/internal/v1/bills/", h.billItem)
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
		out, err = h.Svc.PayOrder(r.Context(), no, r.Header.Get("Idempotency-Key"))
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

func (h *HTTPAPI) callback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_, err := h.Svc.provider().Callback(r.Context(), CallbackReq{
		Body:      body,
		Signature: r.Header.Get("X-PSP-Signature"),
		Secret:    r.Header.Get("X-PSP-Secret"),
	})
	code, name, msg := MapError(err)
	writeErr(w, code, name, msg)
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
		case "pay":
			out, err := h.Svc.MarkBillPaid(r.Context(), no)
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
		}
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
		Page:     page,
		PageSize: size,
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

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "code": code})
}

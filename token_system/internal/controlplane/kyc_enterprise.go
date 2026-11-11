package controlplane

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"token_system/internal/auth"
	"token_system/internal/objectstore"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
)

func (s *Server) submitEnterpriseKYC(c *gin.Context, ident auth.Identity, tenantID int64, in kycBody) {
	if !hasRole(ident, "individual") && !hasRole(ident, "tenant_admin") {
		failCode(c, http.StatusForbidden, "applicant required", "APPLICANT_REQUIRED")
		return
	}
	company := strings.TrimSpace(in.CompanyName)
	if company == "" || utf8.RuneCountInString(company) > 128 {
		fail(c, http.StatusBadRequest, "company_name is required")
		return
	}
	credit := normalizeCreditCode(in.CreditCode)
	if credit == "" {
		fail(c, http.StatusBadRequest, "credit_code is required")
		return
	}
	legal := strings.TrimSpace(in.LegalPerson)
	if legal == "" || utf8.RuneCountInString(legal) > 64 {
		fail(c, http.StatusBadRequest, "legal_person is required")
		return
	}
	role := strings.ToLower(strings.TrimSpace(in.ApplicantRole))
	if role != "legal" && role != "authorized" {
		fail(c, http.StatusBadRequest, "applicant_role must be legal or authorized")
		return
	}
	method := strings.ToLower(strings.TrimSpace(in.VerifyMethod))
	if method != "manual" && method != "corporate_payment" && method != "face" {
		fail(c, http.StatusBadRequest, "verify_method must be manual, corporate_payment or face")
		return
	}
	license := strings.TrimSpace(in.LicenseKey)
	if !s.ownKYCObject(c, tenantID, license) {
		return
	}
	authKey := ""
	if role == "authorized" {
		authKey = strings.TrimSpace(in.AuthKey)
		if !s.ownKYCObject(c, tenantID, authKey) {
			return
		}
	}
	rec, err := s.Store.SubmitEnterpriseKYC(store.EnterpriseKYC{
		TenantID:      tenantID,
		UserID:        ident.User.ID,
		CompanyName:   company,
		CreditHash:    store.HashSecret(credit),
		CreditMask:    store.MaskIDNumber(credit),
		LegalPerson:   legal,
		ApplicantRole: role,
		LicenseKey:    license,
		AuthKey:       authKey,
		VerifyMethod:  method,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrKYCOpen):
			failCode(c, http.StatusConflict, "kyc pending", "KYC_OPEN")
		case errors.Is(err, store.ErrKYCDone):
			failCode(c, http.StatusConflict, "enterprise kyc already verified", "KYC_VERIFIED")
		default:
			fail(c, http.StatusInternalServerError, err.Error())
		}
		return
	}
	c.JSON(http.StatusCreated, s.withKYCPayment(rec))
}

func (s *Server) uploadKYCDocument(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	tenantID, scoped := ident.TenantScoped()
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	if s.Objects == nil {
		failCode(c, http.StatusServiceUnavailable, "object store not configured", "OBJECT_STORE_NOT_CONFIGURED")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(c.PostForm("kind")))
	if kind != "license" && kind != "authorization" {
		fail(c, http.StatusBadRequest, "kind must be license or authorization")
		return
	}
	fh, err := c.FormFile("file")
	if err != nil {
		fail(c, http.StatusBadRequest, "file is required")
		return
	}
	if fh.Size <= 0 || fh.Size > 8<<20 {
		fail(c, http.StatusBadRequest, "file too large (max 8MB)")
		return
	}
	ct, ok := kycContentType(fh.Filename, fh.Header.Get("Content-Type"))
	if !ok {
		fail(c, http.StatusBadRequest, "file must be jpg, png, webp or pdf")
		return
	}
	src, err := fh.Open()
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	defer src.Close()
	key, err := objectstore.KYCObjectKey(tenantID, fh.Filename)
	if err != nil {
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.Objects.Put(c.Request.Context(), key, src, fh.Size, ct); err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{"object_key": key, "kind": kind})
}

func (s *Server) downloadKYCDocument(c *gin.Context) {
	key := strings.TrimSpace(c.Query("key"))
	if !validKYCObjectKey(key) {
		fail(c, http.StatusBadRequest, "invalid key")
		return
	}
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	if tenantID, scoped := ident.TenantScoped(); scoped {
		if err := objectstore.AssertTenantPrefix(key, tenantID); err != nil {
			fail(c, http.StatusForbidden, "object key denied")
			return
		}
	} else if !ident.Has("kyc.review") {
		fail(c, http.StatusForbidden, "kyc.review required")
		return
	}
	if s.Objects == nil {
		failCode(c, http.StatusServiceUnavailable, "object store not configured", "OBJECT_STORE_NOT_CONFIGURED")
		return
	}
	rc, obj, err := s.Objects.Get(c.Request.Context(), key)
	if err != nil {
		if errors.Is(err, objectstore.ErrNotFound) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	defer rc.Close()
	ct := obj.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	c.Header("Content-Type", ct)
	c.Status(http.StatusOK)
	_, _ = io.Copy(c.Writer, rc)
}

func (s *Server) confirmKYCPayment(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	tenantID, scoped := ident.TenantScoped()
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in struct {
		Amount string `json:"amount"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	rec, err := s.Store.SettleKYCPayment(id, tenantID, strings.TrimSpace(in.Amount))
	if err != nil {
		var miss *store.PaymentMiss
		if errors.As(err, &miss) {
			if miss.Closed {
				failCode(c, http.StatusConflict, "payment failed", "PAYMENT_FAILED")
				return
			}
			failCode(c, http.StatusBadRequest, "amount mismatch", "AMOUNT_MISMATCH")
			return
		}
		if errors.Is(err, store.ErrKYCMethod) || errors.Is(err, store.ErrKYCPayment) {
			fail(c, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if rec.Status == store.KYCVerified {
		s.emitKYC(c, rec, "approve", "")
	}
	c.JSON(http.StatusOK, s.withKYCPayment(rec))
}

func (s *Server) startFaceKYC(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	tenantID, scoped := ident.TenantScoped()
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	rec, err := s.Store.MarkKYCReviewing(id, tenantID)
	if err != nil {
		if errors.Is(err, store.ErrKYCMethod) {
			fail(c, http.StatusConflict, "face verification is not selected")
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": rec.Status, "provider": ""})
}

func (s *Server) faceKYCCallback(c *gin.Context) {
	token := strings.TrimSpace(s.FaceCallbackToken)
	if token == "" {
		failCode(c, http.StatusNotImplemented, "face provider not configured", "FACE_PROVIDER_NOT_CONFIGURED")
		return
	}
	got := strings.TrimSpace(c.GetHeader("X-Face-Callback-Token"))
	if len(got) != len(token) || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
		fail(c, http.StatusUnauthorized, "invalid token")
		return
	}
	if s.Store == nil {
		failCode(c, http.StatusServiceUnavailable, "portal unavailable", "PORTAL_UNAVAILABLE")
		return
	}
	var in struct {
		KYCID  int64  `json:"kyc_id"`
		Result string `json:"result"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.KYCID <= 0 {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	rec, err := s.Store.GetKYC(in.KYCID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if rec.VerifyMethod != "face" {
		fail(c, http.StatusConflict, "face verification is not selected")
		return
	}
	result := strings.ToLower(strings.TrimSpace(in.Result))
	switch result {
	case "passed":
		rec, err = s.Store.ReviewKYC(in.KYCID, true, "")
	case "failed":
		rec, err = s.Store.ReviewKYC(in.KYCID, false, "人脸核验未通过")
	default:
		fail(c, http.StatusBadRequest, "result must be passed or failed")
		return
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if result == "passed" {
		s.emitKYC(c, rec, "approve", "")
	} else {
		s.emitKYC(c, rec, "reject", "人脸核验未通过")
	}
	c.JSON(http.StatusOK, gin.H{"id": rec.ID, "status": rec.Status})
}

func (s *Server) withKYCPayment(rec store.KYCRecord) store.KYCRecord {
	if s.Store == nil || rec.VerifyMethod != "corporate_payment" {
		return rec
	}
	if rec.Status != "submitted" && rec.Status != "reviewing" {
		return rec
	}
	pay, err := s.Store.KYCPaymentOf(rec.ID)
	if err != nil {
		return rec
	}
	payee := s.kycPayee()
	pay.AccountName = payee.AccountName
	pay.Bank = payee.Bank
	pay.AccountNo = payee.AccountNo
	rec.Payment = &pay
	return rec
}

func (s *Server) kycPayee() store.KYCPayment {
	name := strings.TrimSpace(s.KYCPayeeName)
	if name == "" {
		name = "Token 运营平台"
	}
	bank := strings.TrimSpace(s.KYCPayeeBank)
	if bank == "" {
		bank = "对公账户"
	}
	no := strings.TrimSpace(s.KYCPayeeAccount)
	if no == "" {
		no = "请向平台索取收款账号"
	}
	return store.KYCPayment{AccountName: name, Bank: bank, AccountNo: no}
}

func (s *Server) ownKYCObject(c *gin.Context, tenantID int64, key string) bool {
	if !validKYCObjectKey(key) {
		fail(c, http.StatusBadRequest, "document is required")
		return false
	}
	if err := objectstore.AssertTenantPrefix(key, tenantID); err != nil {
		fail(c, http.StatusBadRequest, "document is required")
		return false
	}
	if s.Objects == nil {
		failCode(c, http.StatusServiceUnavailable, "object store not configured", "OBJECT_STORE_NOT_CONFIGURED")
		return false
	}
	rc, _, err := s.Objects.Get(c.Request.Context(), key)
	if err != nil {
		fail(c, http.StatusBadRequest, "document is required")
		return false
	}
	rc.Close()
	return true
}

func validKYCObjectKey(key string) bool {
	if key == "" || strings.Contains(key, "..") || strings.Contains(key, `\`) || strings.HasPrefix(key, "/") {
		return false
	}
	parts := strings.Split(key, "/")
	return len(parts) >= 3 && parts[0] != "" && parts[1] == "kyc" && parts[len(parts)-1] != ""
}

func normalizeCreditCode(raw string) string {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if len(code) != 18 {
		return ""
	}
	for _, r := range code {
		if (r < '0' || r > '9') && (r < 'A' || r > 'Z') {
			return ""
		}
	}
	return code
}

func kycContentType(name, header string) (string, bool) {
	ct := strings.ToLower(strings.TrimSpace(header))
	if i := strings.Index(ct, ";"); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	switch ct {
	case "image/jpeg", "image/png", "image/webp", "application/pdf":
		return ct, true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg":
		return "image/jpeg", true
	case ".png":
		return "image/png", true
	case ".webp":
		return "image/webp", true
	case ".pdf":
		return "application/pdf", true
	default:
		return "", false
	}
}

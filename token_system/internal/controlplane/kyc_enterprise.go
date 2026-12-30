package controlplane

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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
	var bankName, bank, bankNo, legalHash, legalMask string
	if method == "corporate_payment" {
		var ok bool
		bankName, bank, bankNo, ok = normalizeCorporateAccount(in.BankAccountName, in.BankName, in.BankAccountNo)
		if !ok {
			fail(c, http.StatusBadRequest, "bank account is required")
			return
		}
	}
	if method == "face" {
		legalNo := strings.ToUpper(strings.TrimSpace(in.LegalIDNumber))
		if !validChineseID(legalNo) {
			fail(c, http.StatusBadRequest, "legal_id_number is required")
			return
		}
		legalHash = store.HashSecret(legalNo)
		legalMask = store.MaskIDNumber(legalNo)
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
		TenantID:        tenantID,
		UserID:          ident.User.ID,
		CompanyName:     company,
		CreditHash:      store.HashSecret(credit),
		CreditMask:      store.MaskIDNumber(credit),
		LegalPerson:     legal,
		ApplicantRole:   role,
		LicenseKey:      license,
		AuthKey:         authKey,
		VerifyMethod:    method,
		CreditCode:      credit,
		LegalIDHash:     legalHash,
		LegalIDMask:     legalMask,
		BankAccountName: bankName,
		BankName:        bank,
		BankAccountNo:   bankNo,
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
	c.JSON(http.StatusCreated, s.withKYCPayment(rec, false))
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
		if errors.Is(err, store.ErrKYCNotDispatched) {
			failCode(c, http.StatusConflict, "payment not dispatched", "PAYMENT_NOT_DISPATCHED")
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
	c.JSON(http.StatusOK, s.withKYCPayment(rec, false))
}

func (s *Server) dispatchKYCPayment(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	rec, err := s.Store.DispatchKYCPayment(id)
	if err != nil {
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
	c.JSON(http.StatusOK, s.withKYCPayment(rec, true))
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
	if s.Face == nil {
		rec, err := s.Store.MarkKYCReviewing(id, tenantID, "")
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
		return
	}
	rec, err := s.Store.GetKYC(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if rec.TenantID != tenantID {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	if rec.VerifyMethod != "face" {
		fail(c, http.StatusConflict, "face verification is not selected")
		return
	}
	if rec.Status == store.KYCVerified || rec.Status == "rejected" {
		c.JSON(http.StatusOK, gin.H{"status": rec.Status, "provider": "alipay"})
		return
	}
	if rec.LegalIDHash == "" {
		failCode(c, http.StatusConflict, "legal id was not collected", "FACE_IDENTITY_MISSING")
		return
	}
	var in struct {
		LegalID string `json:"legal_id_number"`
	}
	if err := c.ShouldBindJSON(&in); err != nil && !errors.Is(err, io.EOF) {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	legalNo := strings.ToUpper(strings.TrimSpace(in.LegalID))
	if !validChineseID(legalNo) || store.HashSecret(legalNo) != rec.LegalIDHash {
		failCode(c, http.StatusBadRequest, "legal id does not match", "LEGAL_ID_MISMATCH")
		return
	}
	certifyID, verifyURL, err := s.Face.StartFace(c.Request.Context(), faceOrderNo(rec.ID), rec.LegalPerson, legalNo, s.FaceReturnURL)
	if err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	rec, err = s.Store.MarkKYCReviewing(id, tenantID, certifyID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": rec.Status, "provider": "alipay", "verify_url": verifyURL})
}

func (s *Server) queryFaceKYC(c *gin.Context) {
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
	if s.Face == nil {
		failCode(c, http.StatusNotImplemented, "face provider not configured", "FACE_PROVIDER_NOT_CONFIGURED")
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	rec, err := s.Store.GetKYC(id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if rec.TenantID != tenantID {
		fail(c, http.StatusNotFound, "not found")
		return
	}
	if rec.VerifyMethod != "face" {
		fail(c, http.StatusConflict, "face verification is not selected")
		return
	}
	if rec.Status == store.KYCVerified {
		c.JSON(http.StatusOK, gin.H{"status": rec.Status, "passed": true})
		return
	}
	if rec.FaceCertifyID == "" {
		failCode(c, http.StatusConflict, "face verification has not started", "FACE_NOT_STARTED")
		return
	}
	passed, err := s.Face.QueryFace(c.Request.Context(), rec.FaceCertifyID)
	if err != nil {
		fail(c, http.StatusBadGateway, err.Error())
		return
	}
	if !passed {
		failCode(c, http.StatusConflict, "face verification not passed", "FACE_NOT_PASSED")
		return
	}
	rec, err = s.Store.ReviewKYC(id, true, "")
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.emitKYC(c, rec, "approve", "")
	c.JSON(http.StatusOK, gin.H{"status": rec.Status, "passed": true})
}

func faceOrderNo(id int64) string {
	return "kyc" + strconv.FormatInt(id, 10) + "t" + strconv.FormatInt(time.Now().Unix()%100000000, 10)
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

func (s *Server) withKYCPayment(rec store.KYCRecord, reveal bool) store.KYCRecord {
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
	legacy := strings.TrimSpace(pay.AccountNo) == ""
	if legacy {
		payee := s.kycPayee()
		pay.AccountName = payee.AccountName
		pay.Bank = payee.Bank
		pay.AccountNo = payee.AccountNo
	}
	pay = shapeKYCPayment(pay, legacy, reveal)
	rec.Payment = &pay
	return rec
}

// shapeKYCPayment hides the random amount from the applicant.
// A challenge with no enterprise account is an in-flight application from before the direction change:
// the applicant already saw the amount, and it stays visible so that application can still be finished.
func shapeKYCPayment(p store.KYCPayment, legacy, reveal bool) store.KYCPayment {
	if legacy {
		p.Dispatched = p.Status == "pending"
		return p
	}
	p.Dispatched = p.Status == "pending" || p.Status == "matched"
	if !reveal {
		p.ExpectedAmount = ""
	}
	return p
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

func normalizeCorporateAccount(name, bank, number string) (string, string, string, bool) {
	name = strings.TrimSpace(name)
	bank = strings.TrimSpace(bank)
	var digits strings.Builder
	for _, r := range number {
		if r == ' ' || r == '-' {
			continue
		}
		if r < '0' || r > '9' {
			return "", "", "", false
		}
		digits.WriteRune(r)
	}
	number = digits.String()
	if utf8.RuneCountInString(name) < 2 || utf8.RuneCountInString(name) > 128 ||
		utf8.RuneCountInString(bank) < 2 || utf8.RuneCountInString(bank) > 128 ||
		len(number) < 8 || len(number) > 32 {
		return "", "", "", false
	}
	return name, bank, number, true
}

func validChineseID(id string) bool {
	id = strings.ToUpper(strings.TrimSpace(id))
	if len(id) != 18 {
		return false
	}
	weights := []int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	check := "10X98765432"
	sum := 0
	for i := 0; i < 17; i++ {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
		sum += int(id[i]-'0') * weights[i]
	}
	return id[17] == check[sum%11]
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

// kycPortalView is the tenant KYC page payload. The embedded record stays the
// latest application of either subject, so older callers keep working.
// personal_status and enterprise_status are each the newest row of that subject.
// A later enterprise filing must not look like the personal check passed.
type kycPortalView struct {
	store.KYCRecord
	hasLatest        bool
	PersonalStatus   string
	EnterpriseStatus string
	Personal         *store.KYCRecord
	Enterprise       *store.KYCRecord
}

func (s *Server) loadKYCPortal(tenantID int64) (kycPortalView, error) {
	latest, err := s.Store.LatestKYC(tenantID)
	hasLatest := true
	if errors.Is(err, sql.ErrNoRows) {
		hasLatest = false
		latest = store.KYCRecord{}
	} else if err != nil {
		return kycPortalView{}, err
	} else {
		latest = s.withKYCPayment(latest, false)
	}
	personal, err := takeKYC(s.Store.LatestKYCBySubject(tenantID, "personal"))
	if err != nil {
		return kycPortalView{}, err
	}
	if personal != nil {
		paid := s.withKYCPayment(*personal, false)
		personal = &paid
	}
	enterprise, err := takeKYC(s.Store.LatestKYCBySubject(tenantID, "enterprise"))
	if err != nil {
		return kycPortalView{}, err
	}
	if enterprise != nil {
		paid := s.withKYCPayment(*enterprise, false)
		enterprise = &paid
	}
	return buildKYCPortalView(latest, hasLatest, personal, enterprise), nil
}

func takeKYC(rec store.KYCRecord, err error) (*store.KYCRecord, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &rec, nil
}

func buildKYCPortalView(latest store.KYCRecord, hasLatest bool, personal, enterprise *store.KYCRecord) kycPortalView {
	view := kycPortalView{
		hasLatest:        hasLatest,
		PersonalStatus:   "none",
		EnterpriseStatus: "none",
		Personal:         personal,
		Enterprise:       enterprise,
	}
	if hasLatest {
		view.KYCRecord = latest
	}
	if personal != nil && personal.Status != "" {
		view.PersonalStatus = personal.Status
	}
	if enterprise != nil && enterprise.Status != "" {
		view.EnterpriseStatus = enterprise.Status
	}
	return view
}

func (v kycPortalView) MarshalJSON() ([]byte, error) {
	payload := map[string]any{}
	if v.hasLatest {
		raw, err := json.Marshal(v.KYCRecord)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, err
		}
	} else {
		payload["status"] = "none"
	}
	payload["personal_status"] = v.PersonalStatus
	payload["enterprise_status"] = v.EnterpriseStatus
	if v.Personal != nil {
		payload["personal"] = v.Personal
	}
	if v.Enterprise != nil {
		payload["enterprise"] = v.Enterprise
	}
	return json.Marshal(payload)
}

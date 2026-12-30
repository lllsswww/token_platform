package controlplane

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"token_system/internal/auth"
	"token_system/internal/notify"
	"token_system/internal/store"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

func (s *Server) memberTenantID(c *gin.Context) (int64, bool) {
	if id, scoped := s.scopeTenantID(c); scoped {
		return id, true
	}
	raw := strings.TrimSpace(c.Query("tenant_id"))
	if raw == "" {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		fail(c, http.StatusBadRequest, "tenant_id is required")
		return 0, false
	}
	return id, true
}

func (s *Server) listMembers(c *gin.Context) {
	id, ok := s.memberTenantID(c)
	if !ok {
		return
	}
	items, err := s.Store.ListMembers(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.MemberRow{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type memberStatusBody struct {
	Status string `json:"status"`
}

func (s *Server) setMemberStatus(c *gin.Context) {
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	userID, ok := pathID(c)
	if !ok {
		return
	}
	var in memberStatusBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	out, err := s.Store.SetMemberStatus(tenantID, userID, strings.TrimSpace(in.Status))
	if err != nil {
		if errors.Is(err, store.ErrMixedIdentity) {
			fail(c, http.StatusConflict, "mixed identity")
			return
		}
		if errors.Is(err, sql.ErrNoRows) {
			fail(c, http.StatusNotFound, "not found")
			return
		}
		fail(c, http.StatusBadRequest, err.Error())
		return
	}
	if s.Tokens != nil {
		s.Tokens.DropMany(c.Request.Context(), out.TokenHashes)
	}
	if ident, ok := identityFrom(c); ok {
		_ = s.Store.AppendAudit(store.AuditRow{
			ActorUserID: ident.User.ID,
			Action:      "member.status",
			TargetType:  "user",
			TargetID:    strconv.FormatInt(userID, 10),
			Result:      "ok",
		})
	}
	c.JSON(http.StatusOK, out)
}

type inviteBody struct {
	Phone  string `json:"phone"`
	Target string `json:"target"`
}

type subAccountBody struct {
	DisplayName string `json:"display_name"`
	Phone       string `json:"phone"`
}

func (s *Server) createSubAccount(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !hasRole(ident, "tenant_admin") {
		failCode(c, http.StatusForbidden, "main account required", "MAIN_ACCOUNT_REQUIRED")
		return
	}
	tenantID, scoped := ident.TenantScoped()
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	var in subAccountBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	phone, err := auth.NormalizePhone(in.Phone)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid phone")
		return
	}
	displayName, err := store.NormalizeDisplayName(in.DisplayName)
	if err != nil {
		fail(c, http.StatusBadRequest, "display_name is too long")
		return
	}
	if displayName == "" {
		fail(c, http.StatusBadRequest, "display_name is required")
		return
	}
	ten, err := s.Store.GetTenant(tenantID)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if ten.Kind != store.TenantEnterprise {
		failCode(c, http.StatusForbidden, "personal tenant cannot create sub accounts", "SUB_ACCOUNT_DENIED")
		return
	}
	hash, err := auth.HashPassword(auth.InitialPassword)
	if err != nil {
		fail(c, http.StatusInternalServerError, "create failed")
		return
	}
	row, err := s.Store.CreateSubAccount(tenantID, phone, displayName, hash)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrPhoneTaken):
			failCode(c, http.StatusConflict, "phone already registered", "PHONE_TAKEN")
		case errors.Is(err, store.ErrDisplayName):
			fail(c, http.StatusBadRequest, "display_name is required")
		case errors.Is(err, store.ErrSubAccountDenied):
			failCode(c, http.StatusForbidden, "personal tenant cannot create sub accounts", "SUB_ACCOUNT_DENIED")
		case errors.Is(err, store.ErrMainAccountRequired):
			failCode(c, http.StatusConflict, "main account required", "MAIN_ACCOUNT_REQUIRED")
		case errors.Is(err, sql.ErrNoRows):
			fail(c, http.StatusNotFound, "not found")
		default:
			fail(c, http.StatusInternalServerError, err.Error())
		}
		return
	}
	_ = s.Store.AppendAudit(store.AuditRow{
		ActorUserID: ident.User.ID,
		Action:      "member.sub_account.create",
		TargetType:  "user",
		TargetID:    strconv.FormatInt(row.UserID, 10),
		Result:      "ok",
	})
	c.JSON(http.StatusCreated, row)
}

func (s *Server) deleteSubAccount(c *gin.Context) {
	ident, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	if !hasRole(ident, "tenant_admin") {
		failCode(c, http.StatusForbidden, "main account required", "MAIN_ACCOUNT_REQUIRED")
		return
	}
	tenantID, scoped := ident.TenantScoped()
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	userID, ok := pathID(c)
	if !ok {
		return
	}
	if s.Store == nil {
		fail(c, http.StatusServiceUnavailable, "delete failed")
		return
	}
	hashes, err := s.Store.DeleteUnreadySubAccount(tenantID, userID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrSubAccountDeleteDenied):
			failCode(c, http.StatusConflict, "sub account cannot be deleted", "SUB_ACCOUNT_DELETE_DENIED")
		case errors.Is(err, sql.ErrNoRows):
			fail(c, http.StatusNotFound, "not found")
		default:
			fail(c, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if s.Tokens != nil {
		s.Tokens.DropMany(c.Request.Context(), hashes)
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (s *Server) inviteMember(c *gin.Context) {
	_, ok := identityFrom(c)
	if !ok {
		fail(c, http.StatusUnauthorized, "unauthorized")
		return
	}
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	ten, err := s.Store.GetTenant(tenantID)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if ten.Kind == store.TenantPersonal {
		fail(c, http.StatusForbidden, "personal tenant cannot invite members")
		return
	}
	var in inviteBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	rawPhone := strings.TrimSpace(in.Phone)
	if rawPhone == "" {
		rawPhone = strings.TrimSpace(in.Target)
	}
	phone, err := auth.NormalizePhone(rawPhone)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid phone")
		return
	}
	user, err := s.Store.GetAdminUserByPhone(phone)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			failCode(c, http.StatusNotFound, "phone is not a portal account", "INVITE_TARGET_MISSING")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if err := s.gateInviteUser(user.ID, tenantID); err != nil {
		s.failInvite(c, err)
		return
	}
	open, err := s.Store.OpenInviteExists(tenantID, user.ID, "", phone)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if open {
		failCode(c, http.StatusConflict, "invite already open", "INVITE_OPEN")
		return
	}
	plain, err := newVerifyToken()
	if err != nil {
		fail(c, http.StatusInternalServerError, "invite failed")
		return
	}
	id, err := s.Store.InsertInvite(store.InviteDraft{
		TenantID: tenantID,
		Phone:    phone,
		UserID:   user.ID,
		CodeHash: store.HashSecret(plain),
		Expire:   time.Now().Add(7 * 24 * time.Hour),
	})
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	s.deliverInvite(c, ten, id, user)
	body := gin.H{
		"id":        id,
		"phone":     phone,
		"existing":  true,
		"expire_in": "168h",
	}
	if s.ExposeVerifyToken {
		body["invite"] = plain
	}
	c.JSON(http.StatusCreated, body)
}

func (s *Server) listEmailDomains(c *gin.Context) {
	id, ok := s.memberTenantID(c)
	if !ok {
		return
	}
	items, err := s.Store.ListEmailDomains(id)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.EmailDomain{}
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type domainBody struct {
	Domain string `json:"domain"`
}

func (s *Server) createEmailDomain(c *gin.Context) {
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	ten, err := s.Store.GetTenant(tenantID)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if ten.Kind != store.TenantEnterprise {
		fail(c, http.StatusForbidden, "personal tenant has no email domain")
		return
	}
	ok, err := s.Store.TenantKYCVerified(tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		failCode(c, http.StatusForbidden, "kyc required", "KYC_REQUIRED")
		return
	}
	var in domainBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	domain, err := store.NormalizeDomain(in.Domain)
	if err != nil {
		fail(c, http.StatusBadRequest, "invalid domain")
		return
	}
	plain, err := newVerifyToken()
	if err != nil {
		fail(c, http.StatusInternalServerError, "domain failed")
		return
	}
	if _, err := s.Store.CreateEmailDomain(tenantID, domain, store.HashSecret(plain)); err != nil {
		if errors.Is(err, store.ErrDomainConflict) {
			failCode(c, http.StatusConflict, "email domain conflict", "DOMAIN_CONFLICT")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if s.Mailer != nil {
		ident, _ := identityFrom(c)
		if ident.User.Email != "" {
			_ = s.Mailer.SendVerify(ident.User.Email, plain)
		}
	}
	body := gin.H{"domain": domain, "status": "pending"}
	if s.ExposeVerifyToken {
		body["verify_token"] = plain
	}
	c.JSON(http.StatusCreated, body)
}

func (s *Server) verifyEmailDomain(c *gin.Context) {
	tenantID, scoped := s.scopeTenantID(c)
	if !scoped {
		fail(c, http.StatusForbidden, "tenant session required")
		return
	}
	var in verifyBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	plain := strings.TrimSpace(in.Token)
	if plain == "" {
		fail(c, http.StatusBadRequest, "invalid token")
		return
	}
	if err := s.Store.VerifyEmailDomain(tenantID, store.HashSecret(plain)); err != nil {
		if errors.Is(err, store.ErrVerifyToken) {
			fail(c, http.StatusBadRequest, "invalid token")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "verified"})
}

type kycBody struct {
	Subject         string `json:"subject"`
	IDType          string `json:"id_type"`
	IDNumber        string `json:"id_number"`
	CompanyName     string `json:"company_name"`
	CreditCode      string `json:"credit_code"`
	LegalPerson     string `json:"legal_person"`
	ApplicantRole   string `json:"applicant_role"`
	LicenseKey      string `json:"license_object_key"`
	AuthKey         string `json:"auth_object_key"`
	VerifyMethod    string `json:"verify_method"`
	BankAccountName string `json:"bank_account_name"`
	BankName        string `json:"bank_name"`
	BankAccountNo   string `json:"bank_account_no"`
	LegalIDNumber   string `json:"legal_id_number"`
}

func (s *Server) getKYC(c *gin.Context) {
	if _, scoped := s.scopeTenantID(c); !scoped {
		s.listKYCReviews(c)
		return
	}
	tenantID, _ := s.scopeTenantID(c)
	view, err := s.loadKYCPortal(tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusOK, view)
}

func (s *Server) submitKYC(c *gin.Context) {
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
	var in kycBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.EqualFold(strings.TrimSpace(in.Subject), "enterprise") {
		s.submitEnterpriseKYC(c, ident, tenantID, in)
		return
	}
	idType := strings.TrimSpace(in.IDType)
	number := strings.TrimSpace(in.IDNumber)
	if idType == "" || len(number) < 4 {
		fail(c, http.StatusBadRequest, "id_type and id_number are required")
		return
	}
	rec, err := s.Store.SubmitKYC(tenantID, ident.User.ID, idType, store.HashSecret(number), store.MaskIDNumber(number), "")
	if err != nil {
		if errors.Is(err, store.ErrKYCOpen) {
			failCode(c, http.StatusConflict, "kyc pending", "KYC_OPEN")
			return
		}
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, rec)
}

func (s *Server) listKYCReviews(c *gin.Context) {
	items, err := s.Store.ListKYCReviews(c.Query("status"))
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.KYCRecord{}
	}
	for i := range items {
		items[i] = s.withKYCPayment(items[i], true)
	}
	c.JSON(http.StatusOK, gin.H{"items": items})
}

type reviewBody struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

func (s *Server) reviewKYC(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in reviewBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	decision := strings.ToLower(strings.TrimSpace(in.Decision))
	if decision != "approve" && decision != "reject" {
		fail(c, http.StatusBadRequest, "decision must be approve or reject")
		return
	}
	rec, err := s.Store.ReviewKYC(id, decision == "approve", strings.TrimSpace(in.Reason))
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	s.emitKYC(c, rec, decision, strings.TrimSpace(in.Reason))
	c.JSON(http.StatusOK, rec)
}

func (s *Server) emitKYC(c *gin.Context, rec store.KYCRecord, decision, reason string) {
	if s.Notes == nil {
		return
	}
	want := "rejected"
	if decision == "approve" {
		want = "verified"
	}
	if rec.Status != want {
		return
	}
	ev, ok := notify.KYCEvent(rec.TenantID, rec.ID, decision, reason)
	if !ok {
		return
	}
	if err := s.Notes.Emit(c.Request.Context(), ev); err != nil {
		log.Printf("notify kyc %d: %v", rec.ID, err)
	}
}

type corporateBody struct {
	Amount string `json:"amount"`
}

func (s *Server) corporatePay(c *gin.Context) {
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
	ten, err := s.Store.GetTenant(tenantID)
	if err != nil {
		notFoundOr500(c, err)
		return
	}
	if ten.Kind != store.TenantEnterprise {
		failCode(c, http.StatusForbidden, "personal tenant cannot pay by corporate transfer", "CORPORATE_DENIED")
		return
	}
	verified, err := s.Store.TenantKYCVerified(tenantID)
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	if !verified {
		failCode(c, http.StatusForbidden, "kyc required", "KYC_REQUIRED")
		return
	}
	var in corporateBody
	if err := c.ShouldBindJSON(&in); err != nil {
		fail(c, http.StatusBadRequest, "invalid json")
		return
	}
	amount, err := decimal.NewFromString(strings.TrimSpace(in.Amount))
	if err != nil || !amount.IsPositive() {
		fail(c, http.StatusBadRequest, "amount must be positive")
		return
	}
	id, err := s.Store.InsertCorporateTransfer(tenantID, ident.User.ID, amount.StringFixed(4))
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return
	}
	c.JSON(http.StatusCreated, gin.H{"id": id, "status": "submitted"})
}

func employeeOwner(c *gin.Context) (int64, bool) {
	ident, ok := identityFrom(c)
	if !ok {
		return 0, false
	}
	for _, role := range ident.Roles {
		if role == "tenant_user" {
			return ident.User.ID, true
		}
	}
	return 0, false
}

func portalKind(c *gin.Context) (string, bool) {
	ident, ok := identityFrom(c)
	if !ok || ident.DataScope.Type != "tenant" {
		return "", false
	}
	kind := strings.TrimSpace(ident.DataScope.TenantKind)
	if kind == "" {
		kind = store.TenantEnterprise
	}
	return kind, true
}

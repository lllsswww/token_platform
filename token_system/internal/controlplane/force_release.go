package controlplane

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"token_system/internal/catalog"

	"github.com/gin-gonic/gin"
)

// Force release (batch 2B). Two route pairs, one for a provisioning job and one
// for a resource instance; both end up releasing the whole job, because the
// instances of one job are bound to each other. The GET answers "what would it
// do" (the impact summary); the POST does it. Platform sessions only, with the
// resource.force_release capability, a written reason of at least
// catalog.ForceReleaseMinReason characters on every call (not only while
// REAUTH_ENFORCE is on: the reason is part of the feature), and a fresh password
// re-check on every call, whatever REAUTH_ENFORCE says: this is the one
// irreversible operator action on customer resources, so it is always behind
// "sudo mode" (the way GitHub, AWS and Stripe guard their destructive actions).

// forceReleaseBody is the POST body. Confirm must repeat the id in the URL: it is
// what the console makes the operator type, and it keeps a stray or replayed
// request from releasing anything.
type forceReleaseBody struct {
	Reason   string `json:"reason"`
	TicketNo string `json:"ticket_no"`
	Confirm  string `json:"confirm"`
}

func (s *Server) previewForceRelease(targetType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		cat := s.requireCatalog(c)
		if cat == nil {
			return
		}
		plan, err := cat.PlanForceRelease(c.Request.Context(), targetType, c.Param("id"))
		if err != nil {
			s.failForceRelease(c, err)
			return
		}
		c.JSON(http.StatusOK, plan)
	}
}

func (s *Server) forceRelease(targetType string) gin.HandlerFunc {
	return func(c *gin.Context) {
		cat := s.requireCatalog(c)
		if cat == nil {
			return
		}
		id := strings.TrimSpace(c.Param("id"))
		var in forceReleaseBody
		if err := c.ShouldBindJSON(&in); err != nil {
			failCode(c, http.StatusBadRequest, "请求内容不正确：需要 reason、confirm，可选 ticket_no", "INVALID_REQUEST")
			return
		}
		if strings.TrimSpace(in.Confirm) != id {
			failCode(c, http.StatusBadRequest, "确认编号不匹配：请输入 "+id+" 以确认强制释放", "CONFIRM_MISMATCH")
			return
		}
		reason := strings.TrimSpace(in.Reason)
		if utf8.RuneCountInString(reason) < catalog.ForceReleaseMinReason {
			failCode(c, http.StatusBadRequest, "请填写强制释放的原因（至少 10 个字）", "REASON_REQUIRED")
			return
		}
		ticket := strings.TrimSpace(in.TicketNo)
		res, err := cat.ForceRelease(c.Request.Context(), targetType, id, catalog.ForceReleaseOpts{Reason: reason, TicketNo: ticket})
		if res.Plan.ProvisioningID != "" {
			// Recorded on refusals and failures too: the attempt is what an audit needs.
			auditTenant(c, res.Plan.TenantID)
			auditCapture(c, forceAuditBefore(res), forceAuditAfter(res, ticket, err))
		}
		if err != nil {
			s.failForceRelease(c, err)
			return
		}
		released := res.Released
		if released == nil {
			released = []string{}
		}
		c.JSON(http.StatusOK, gin.H{
			"ok":              true,
			"no_op":           res.NoOp,
			"previous_status": res.PreviousStatus,
			"job":             res.Job.ToDTO(),
			"released":        released,
			"notified":        res.Notified,
			"refund":          "none",
			"notice":          "强制释放不会自动退款，订单款项由财务走红字流程。",
		})
	}
}

// failForceRelease answers a force release error. The provider failure keeps
// its own sentence (it names the instance and says what to do, and holds no
// provider text), which fail() would otherwise replace because the status is 5xx.
func (s *Server) failForceRelease(c *gin.Context, err error) {
	if errors.Is(err, catalog.ErrForceReleaseProvider) {
		status, code, msg := catalog.MapError(err)
		failCode(c, status, msg, code)
		return
	}
	failCatalog(c, err)
}

// forceAuditBefore is the state the release started from.
func forceAuditBefore(res catalog.ForceReleaseResult) gin.H {
	insts := make([]gin.H, 0, len(res.Plan.Instances))
	for _, in := range res.Plan.Instances {
		insts = append(insts, gin.H{
			"instance_id":    in.InstanceID,
			"sku_code":       in.SKUCode,
			"resource_type":  in.ResourceType,
			"status":         in.Status,
			"inventory_hold": in.Hold,
		})
	}
	return gin.H{
		"provisioning_id": res.Plan.ProvisioningID,
		"order_id":        res.Plan.OrderID,
		"tenant_id":       res.Plan.TenantID,
		"job_status":      res.PreviousStatus,
		"rollback_reason": res.Plan.RollbackReason,
		"instances":       insts,
		"totals":          res.Plan.Totals,
	}
}

// forceAuditAfter is the state it ended in; on a refusal or a failure it says
// so and shows the state that was left.
func forceAuditAfter(res catalog.ForceReleaseResult, ticket string, err error) gin.H {
	insts := make([]gin.H, 0, len(res.Job.Instances))
	for _, in := range res.Job.Instances {
		insts = append(insts, gin.H{"instance_id": in.InstanceID, "status": in.Status})
	}
	out := gin.H{
		"job_status":      res.Job.Status,
		"rollback_reason": res.Job.RollbackReason,
		"instances":       insts,
		"released":        res.Released,
		"no_op":           res.NoOp,
		"notified":        res.Notified,
		"ticket_no":       ticket,
		"refund":          "none",
	}
	if err != nil {
		_, code, _ := catalog.MapError(err)
		out["error_code"] = code
	}
	return out
}

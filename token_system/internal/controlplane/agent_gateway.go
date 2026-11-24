package controlplane

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"token_system/internal/clustertask"

	"github.com/gin-gonic/gin"
)

const agentWaitMax = 20

// mountAgent exposes the cluster agent gateway. It is outside the user
// session: the caller proves a cluster with a bearer token. Orders do not
// use this queue yet.
func (s *Server) mountAgent(r *gin.Engine) {
	g := r.Group("/agent/v1")
	g.POST("/heartbeat", s.agentHeartbeat)
	g.POST("/tasks/claim", s.agentClaim)
	g.POST("/tasks/:id/result", s.agentResult)
}

func (s *Server) agentCluster(c *gin.Context) (string, bool) {
	if s.Agents == nil {
		failCode(c, http.StatusServiceUnavailable, "集群任务通道未启用", "CLUSTER_AGENT_NOT_CONFIGURED")
		return "", false
	}
	token := bearerToken(c.GetHeader("Authorization"))
	if token == "" {
		failCode(c, http.StatusUnauthorized, "集群身份无效", "AGENT_UNAUTHORIZED")
		return "", false
	}
	cluster, err := s.Agents.Authenticate(c.Request.Context(), token)
	if errors.Is(err, clustertask.ErrUnauthorized) {
		failCode(c, http.StatusUnauthorized, "集群身份无效", "AGENT_UNAUTHORIZED")
		return "", false
	}
	if err != nil {
		fail(c, http.StatusInternalServerError, err.Error())
		return "", false
	}
	return cluster, true
}

func bearerToken(header string) string {
	const prefix = "bearer "
	h := strings.TrimSpace(header)
	if len(h) < len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(h[len(prefix):])
}

func (s *Server) agentHeartbeat(c *gin.Context) {
	cluster, ok := s.agentCluster(c)
	if !ok {
		return
	}
	var body struct {
		Owner string `json:"owner"`
	}
	if err := readAgentJSON(c, &body); err != nil {
		failCode(c, http.StatusBadRequest, "请求体不合法", "INVALID_TASK")
		return
	}
	if err := s.Agents.Heartbeat(c.Request.Context(), cluster, s.now()); err != nil {
		writeAgentErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true, "cluster_ref": cluster})
}

func (s *Server) agentClaim(c *gin.Context) {
	cluster, ok := s.agentCluster(c)
	if !ok {
		return
	}
	var body struct {
		TaskID  string   `json:"task_id"`
		WaitSec int      `json:"wait_sec"`
		Owner   string   `json:"owner"`
		Kinds   []string `json:"kinds"`
	}
	if err := readAgentJSON(c, &body); err != nil {
		failCode(c, http.StatusBadRequest, "请求体不合法", "INVALID_TASK")
		return
	}
	if body.WaitSec < 0 || body.WaitSec > agentWaitMax {
		failCode(c, http.StatusBadRequest, "wait_sec 必须在 0 到 20 之间", "INVALID_TASK")
		return
	}
	deadline := time.Now().Add(time.Duration(body.WaitSec) * time.Second)
	for {
		task, replay, err := s.Agents.Claim(c.Request.Context(), clustertask.ClaimRequest{
			Cluster: cluster, Owner: body.Owner, TaskID: body.TaskID, Kinds: body.Kinds, Now: s.now(),
		})
		if err == nil {
			c.JSON(http.StatusOK, gin.H{"task": task, "replay": replay})
			return
		}
		if !errors.Is(err, clustertask.ErrEmpty) {
			writeAgentErr(c, err)
			return
		}
		if body.WaitSec == 0 || !time.Now().Before(deadline) {
			c.JSON(http.StatusOK, gin.H{"task": nil})
			return
		}
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-c.Request.Context().Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *Server) agentResult(c *gin.Context) {
	cluster, ok := s.agentCluster(c)
	if !ok {
		return
	}
	var body struct {
		Status  string          `json:"status"`
		Outputs json.RawMessage `json:"outputs"`
		Error   string          `json:"error"`
		Owner   string          `json:"owner"`
	}
	if err := readAgentJSON(c, &body); err != nil {
		failCode(c, http.StatusBadRequest, "请求体不合法", "INVALID_TASK")
		return
	}
	task, replay, err := s.Agents.Finish(c.Request.Context(), clustertask.FinishRequest{
		Cluster: cluster,
		Owner:   body.Owner,
		TaskID:  c.Param("id"),
		Status:  body.Status,
		Outputs: body.Outputs,
		Error:   body.Error,
		Now:     s.now(),
	})
	if err != nil {
		writeAgentErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"task": task, "replay": replay})
}

func readAgentJSON(c *gin.Context, dst any) error {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	dec := json.NewDecoder(c.Request.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(dst)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func writeAgentErr(c *gin.Context, err error) {
	switch {
	case errors.Is(err, clustertask.ErrUnauthorized):
		failCode(c, http.StatusUnauthorized, "集群身份无效", "AGENT_UNAUTHORIZED")
	case errors.Is(err, clustertask.ErrNotFound):
		failCode(c, http.StatusNotFound, "任务不存在", "TASK_NOT_FOUND")
	case errors.Is(err, clustertask.ErrConflict):
		failCode(c, http.StatusConflict, "同一任务号的参数不一致", "TASK_CONFLICT")
	case errors.Is(err, clustertask.ErrLeaseHeld):
		failCode(c, http.StatusConflict, "任务正由其他代理执行", "TASK_LEASE_HELD")
	case errors.Is(err, clustertask.ErrClosed):
		failCode(c, http.StatusConflict, "任务已结束，不能改成不同的结果", "TASK_CLOSED")
	case errors.Is(err, clustertask.ErrNotClaimed):
		failCode(c, http.StatusConflict, "任务不在本代理的执行租约内", "TASK_NOT_CLAIMED")
	case errors.Is(err, clustertask.ErrBadTask):
		failCode(c, http.StatusBadRequest, "任务参数不合法", "INVALID_TASK")
	default:
		fail(c, http.StatusInternalServerError, err.Error())
	}
}

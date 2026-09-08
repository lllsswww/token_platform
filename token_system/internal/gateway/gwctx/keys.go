package gwctx

import (
	"token_system/internal/snapshot"

	"github.com/gin-gonic/gin"
)

const (
	RequestIDKey   = "gw_request_id"
	RawBodyKey     = "gw_raw_body"
	PublicModelKey = "gw_public_model"
	TargetKey      = "gw_route_target"
)

func RequestID(c *gin.Context) string {
	v, _ := c.Get(RequestIDKey)
	s, _ := v.(string)
	return s
}

func RawBody(c *gin.Context) []byte {
	v, _ := c.Get(RawBodyKey)
	b, _ := v.([]byte)
	return b
}

func PublicModel(c *gin.Context) string {
	return c.GetString(PublicModelKey)
}

func Target(c *gin.Context) (snapshot.RouteTarget, bool) {
	v, ok := c.Get(TargetKey)
	if !ok {
		return snapshot.RouteTarget{}, false
	}
	t, ok := v.(snapshot.RouteTarget)
	return t, ok
}

package controlplane

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
)

// newErrEngine is a tiny engine that runs the real middleware and error helpers.
func newErrEngine() *gin.Engine {
	e := gin.New()
	e.Use(requestIDMiddleware(), gin.CustomRecovery(recoverJSON))
	e.GET("/leak", func(c *gin.Context) {
		fail(c, http.StatusInternalServerError, "Error 1062: Duplicate entry; dial tcp 10.0.0.9:3306: connectex: refused; sql: no rows")
	})
	e.GET("/deliberate", func(c *gin.Context) {
		failCode(c, http.StatusServiceUnavailable, "inventory is not configured", "INVENTORY_NOT_CONFIGURED")
	})
	e.GET("/notfound500", func(c *gin.Context) {
		notFoundOr500(c, errors.New("Error 1062 (23000): Duplicate entry 'x'"))
	})
	e.GET("/panic", func(c *gin.Context) {
		var m map[string]int
		m["x"] = 1 // assignment to entry in nil map
	})
	e.GET("/bad", func(c *gin.Context) {
		fail(c, http.StatusBadRequest, "name is required")
	})
	return e
}

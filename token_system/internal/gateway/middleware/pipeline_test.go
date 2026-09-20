package middleware

import (
	"net/http"
	"testing"
)

func TestInferGateDoesNotMapForbiddenToQuota(t *testing.T) {
	if got := inferGate(http.StatusForbidden); got == "quota" {
		t.Fatal("403 must not infer quota when SetGate was missed")
	}
	if got := inferGate(http.StatusUnauthorized); got != "auth" {
		t.Fatalf("401 gate=%s", got)
	}
	if got := inferGate(http.StatusNotFound); got != "validate" {
		t.Fatalf("404 gate=%s", got)
	}
	if got := inferGate(http.StatusBadRequest); got != "validate" {
		t.Fatalf("400 gate=%s", got)
	}
	if got := inferGate(http.StatusUnprocessableEntity); got != "validate" {
		t.Fatalf("422 gate=%s", got)
	}
}

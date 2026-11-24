package commerce

import (
	"strings"
	"testing"

	"token_system/internal/catalog"
	"token_system/internal/httperr"
)

func TestAnchorShortReachesTheClientWithoutAClusterName(t *testing.T) {
	status, code, msg := MapError(catalog.ErrAnchorShort)
	if status != 400 || code != httperr.CodeAnchorClusterShort || msg != "原集群资源不足" {
		t.Fatalf("%d %s %q", status, code, msg)
	}
	if strings.Contains(msg, "cluster") {
		t.Fatalf("message names a cluster: %q", msg)
	}
}

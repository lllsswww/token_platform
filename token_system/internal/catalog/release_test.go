package catalog

import (
	"errors"
	"testing"

	"token_system/internal/compute"
)

func TestIsBenignReleaseErr(t *testing.T) {
	if !isBenignReleaseErr(nil) {
		t.Fatal("nil")
	}
	if !isBenignReleaseErr(compute.ErrAlreadyReleased) {
		t.Fatal("already released")
	}
	if !isBenignReleaseErr(compute.ErrInstanceNotFound) {
		t.Fatal("not found")
	}
	if !isBenignReleaseErr(errors.New("instance already released")) {
		t.Fatal("wrapped text")
	}
	if isBenignReleaseErr(errors.New("capacity exhausted")) {
		t.Fatal("real errors must surface")
	}
}

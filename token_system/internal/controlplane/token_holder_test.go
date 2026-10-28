package controlplane

import "testing"

func TestChooseTokenHolder(t *testing.T) {
	self, err := chooseTokenHolder(holderChoice{Self: 7, Employee: true})
	if err != nil || self == nil || *self != 7 {
		t.Fatal("employee omit assigns self")
	}
	if _, err := chooseTokenHolder(holderChoice{Self: 7, Employee: true, Requested: 8}); err == nil {
		t.Fatal("employee cannot name another holder")
	}
	if _, err := chooseTokenHolder(holderChoice{Self: 7, Employee: true, Shared: true}); err == nil {
		t.Fatal("employee cannot issue a shared key")
	}
	shared, err := chooseTokenHolder(holderChoice{Self: 3, PortalAdmin: true, Shared: true, Requested: 9})
	if err != nil || shared != nil {
		t.Fatal("portal admin shared key has no holder")
	}
	held, err := chooseTokenHolder(holderChoice{Self: 3, PortalAdmin: true, Requested: 9})
	if err != nil || held == nil || *held != 9 {
		t.Fatal("portal admin can assign a member")
	}
	own, err := chooseTokenHolder(holderChoice{Self: 4})
	if err != nil || own == nil || *own != 4 {
		t.Fatal("omitted holder stays with the issuer")
	}
}

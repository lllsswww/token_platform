package catalog

import "testing"

func TestVisibleToTenant(t *testing.T) {
	if VisibleToTenant(StatusOffSale, AudienceAll, AudienceEnterprise) {
		t.Fatal("off sale must stay hidden")
	}
	if VisibleToTenant(StatusOnSale, AudienceEnterprise, AudiencePersonal) {
		t.Fatal("enterprise sku must not show to a personal tenant")
	}
	if !VisibleToTenant(StatusOnSale, AudienceAll, AudiencePersonal) {
		t.Fatal("all audience stays visible")
	}
	if !VisibleToTenant(StatusOnSale, AudiencePersonal, AudiencePersonal) {
		t.Fatal("personal sku stays visible to a personal tenant")
	}
}

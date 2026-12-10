package notify

import "testing"

func TestTrimDeliveryPage(t *testing.T) {
	items := make([]DeliveryItem, 0, 4)
	for i := int64(4); i >= 1; i-- {
		items = append(items, DeliveryItem{ID: i})
	}
	page, more := trimDeliveryPage(items, 3)
	if !more || len(page) != 3 || page[0].ID != 4 || page[2].ID != 2 {
		t.Fatalf("page=%v more=%v", page, more)
	}
	all, more := trimDeliveryPage(items, 200)
	if more || len(all) != 4 {
		t.Fatalf("short page more=%v len=%d", more, len(all))
	}
	capped, more := trimDeliveryPage(items, 0)
	if more || len(capped) != 4 {
		t.Fatal("a non-positive size uses the default cap and still returns a short page")
	}
}

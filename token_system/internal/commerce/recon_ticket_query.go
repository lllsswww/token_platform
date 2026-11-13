package commerce

import "strings"

// Search and sort for the reconciliation ticket list (batch 3A). The sort key
// is only looked up in reconTicketSort; it is never placed into SQL as given.

var reconTicketSort = map[string]string{
	"created_at": "t.created_at",
	"closed_at":  "t.closed_at",
	"ticket_no":  "t.ticket_no",
	"bill_no":    "t.bill_no",
	"status":     "t.status",
	"tenant":     "tn.name",
}

// defaultReconTicketOrder is the order the list always had.
const defaultReconTicketOrder = "t.created_at DESC"

// reconTicketOrder returns the ORDER BY expression. An unknown or empty sort
// key gives the default order whatever `order` says; a known key sorts
// ascending unless order is "desc", with the ticket number as tiebreak.
func reconTicketOrder(f ReconTicketFilter) string {
	col, ok := reconTicketSort[strings.ToLower(strings.TrimSpace(f.Sort))]
	if !ok {
		return defaultReconTicketOrder
	}
	dir := "ASC"
	if strings.EqualFold(strings.TrimSpace(f.Order), "desc") {
		dir = "DESC"
	}
	return col + " " + dir + ", t.ticket_no ASC"
}

// reconSearchClause matches q against ticket number, bill number and tenant
// name (substring, wildcards in q taken literally). Empty q gives no clause.
func reconSearchClause(q string) (string, []any) {
	q = strings.TrimSpace(q)
	if q == "" {
		return "", nil
	}
	if r := []rune(q); len(r) > 100 {
		q = string(r[:100])
	}
	pat := "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(q) + "%"
	return "(t.ticket_no LIKE ? ESCAPE '!' OR t.bill_no LIKE ? ESCAPE '!' OR tn.name LIKE ? ESCAPE '!')",
		[]any{pat, pat, pat}
}

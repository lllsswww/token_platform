package store

import "fmt"

// pagingIndexes are the indexes the paged console lists lean on. They carry the
// default order of a list (newest first) and the name sort of the tenant list,
// so page N of a large table is read from the index instead of sorting every
// row for each request. `q` is a substring search (LIKE '%…%') that no B-tree
// index can serve; these indexes do not change that.
var pagingIndexes = []struct{ table, name, ddl string }{
	{"compute_instance", "idx_compute_instance_created", "ALTER TABLE compute_instance ADD INDEX idx_compute_instance_created (created_at, instance_id)"},
	{"recon_ticket", "idx_recon_ticket_created", "ALTER TABLE recon_ticket ADD INDEX idx_recon_ticket_created (created_at)"},
	{"tenant", "idx_tenant_name", "ALTER TABLE tenant ADD INDEX idx_tenant_name (name)"},
}

// ensurePagingIndexes adds the indexes above to databases created before they
// were part of schema.sql. Idempotent.
func (s *Store) ensurePagingIndexes() error {
	for _, ix := range pagingIndexes {
		has, err := s.hasIndex(ix.table, ix.name)
		if err != nil {
			return err
		}
		if has {
			continue
		}
		if _, err := s.DB.Exec(ix.ddl); err != nil {
			return fmt.Errorf("migrate %s.%s: %w", ix.table, ix.name, err)
		}
	}
	return nil
}

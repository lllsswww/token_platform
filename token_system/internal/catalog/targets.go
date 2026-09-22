package catalog

import "context"

func (s *Store) EnabledPublicModels(ctx context.Context) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT DISTINCT r.public_model
		FROM model_route r
		JOIN channel c ON c.id = r.channel_id
		WHERE r.status = 'enabled' AND c.status = 'enabled'
		ORDER BY r.public_model ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var model string
		if err := rows.Scan(&model); err != nil {
			return nil, err
		}
		if model != "" {
			out = append(out, model)
		}
	}
	return out, rows.Err()
}

func (s *Store) ActiveComputePools(ctx context.Context) ([]PoolTarget, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT p.id, p.name, p.gpu_type, p.capacity,
		       p.capacity - IFNULL((
		         SELECT SUM(i.gpu_count) FROM compute_instance i
		         WHERE i.pool_id = p.id AND i.status IN ('creating', 'running')
		       ), 0)
		FROM compute_pool p
		WHERE p.status = 'active'
		ORDER BY p.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]PoolTarget, 0)
	for rows.Next() {
		var p PoolTarget
		if err := rows.Scan(&p.ID, &p.Name, &p.GPUType, &p.Capacity, &p.Available); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

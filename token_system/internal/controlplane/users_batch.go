package controlplane

import "token_system/internal/store"

// buildUserDTOs assembles the console view of several users with a fixed
// number of queries (roles, bindings and identity providers each in one), no
// matter how many users there are. loadUserDTO (one user) goes through it too,
// so the list and the detail can not drift apart.
func (s *Server) buildUserDTOs(users []store.AdminUser) ([]userDTO, error) {
	ids := make([]int64, 0, len(users))
	var idpIDs []int64
	seenIdP := map[int64]bool{}
	for _, u := range users {
		ids = append(ids, u.ID)
		if u.IdPID != nil && !seenIdP[*u.IdPID] {
			seenIdP[*u.IdPID] = true
			idpIDs = append(idpIDs, *u.IdPID)
		}
	}
	if len(ids) == 0 {
		return []userDTO{}, nil
	}
	roles, err := s.Store.ListUserRolesDetailedMany(ids)
	if err != nil {
		return nil, err
	}
	binds, err := s.Store.ListBindingsDetailedMany(ids)
	if err != nil {
		return nil, err
	}
	idpType := map[int64]string{}
	if len(idpIDs) > 0 {
		if idpType, err = s.Store.IdPTypes(idpIDs); err != nil {
			return nil, err
		}
	}
	out := make([]userDTO, 0, len(users))
	for _, u := range users {
		source := "local"
		if u.IdPID != nil {
			// an identity provider that was deleted since still reads as "oidc"
			if typ, ok := idpType[*u.IdPID]; ok {
				source = typ
			} else {
				source = "oidc"
			}
		}
		out = append(out, toUserDTO(u, roles[u.ID], binds[u.ID], source))
	}
	return out, nil
}

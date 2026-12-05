package domain

import "slices"

// RoleSourceDirect marks a role held through User.Groups itself.
const RoleSourceDirect = "direct"

// EffectiveGroups returns the user's direct groups followed by every role
// group that lists one of the user's organization groups. Assignment is one
// level deep: only organization groups count, so a role listed in another
// role's Groups grants nothing. Unknown group IDs are kept as they are.
func EffectiveGroups(user User, groups []Group) []string {
	result := slices.Clone(user.Groups)
	if result == nil {
		result = []string{}
	}
	orgs := userOrgGroups(user, groups)
	for _, group := range groups {
		if group.Kind != GroupRole || slices.Contains(result, group.ID) {
			continue
		}
		for _, id := range group.Groups {
			if orgs[id] {
				result = append(result, group.ID)
				break
			}
		}
	}
	return result
}

// RoleSources tells, for every role group the user effectively holds, how
// the user holds it: RoleSourceDirect and/or the IDs of the organization
// groups the role is assigned to. Roles are returned in the order of groups.
func RoleSources(user User, groups []Group) []RoleSource {
	orgs := userOrgGroups(user, groups)
	var result []RoleSource
	for _, group := range groups {
		if group.Kind != GroupRole {
			continue
		}
		var via []string
		if slices.Contains(user.Groups, group.ID) {
			via = append(via, RoleSourceDirect)
		}
		for _, id := range group.Groups {
			if orgs[id] && !slices.Contains(via, id) {
				via = append(via, id)
			}
		}
		if len(via) > 0 {
			result = append(result, RoleSource{RoleID: group.ID, Via: via})
		}
	}
	return result
}

// RoleSource is one role a user holds and where it comes from.
type RoleSource struct {
	RoleID string
	Via    []string
}

func userOrgGroups(user User, groups []Group) map[string]bool {
	roles := make(map[string]bool)
	for _, group := range groups {
		if group.Kind == GroupRole {
			roles[group.ID] = true
		}
	}
	orgs := make(map[string]bool, len(user.Groups))
	for _, id := range user.Groups {
		if !roles[id] {
			orgs[id] = true
		}
	}
	return orgs
}

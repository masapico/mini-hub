package domain

import (
	"reflect"
	"testing"
)

func TestEffectiveGroupsAddsRolesAssignedToOrganizationGroups(t *testing.T) {
	groups := []Group{
		{ID: "sales", Name: "営業"},
		{ID: "dev", Name: "開発"},
		{ID: "crm", Name: "CRM", Kind: GroupRole, Groups: []string{"sales"}},
		{ID: "wiki", Name: "Wiki", Kind: GroupRole, Groups: []string{"sales", "dev"}},
		{ID: "admin-app", Name: "管理", Kind: GroupRole},
		// A role listing another role grants nothing: assignment is one level.
		{ID: "nested", Name: "入れ子", Kind: GroupRole, Groups: []string{"admin-app"}},
	}
	user := User{ID: "alice", Groups: []string{"sales", "wiki", "admin-app", "gone"}}
	got := EffectiveGroups(user, groups)
	want := []string{"sales", "wiki", "admin-app", "gone", "crm"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("EffectiveGroups = %v, want %v", got, want)
	}
	if &got[0] == &user.Groups[0] {
		t.Fatal("EffectiveGroups must not alias user.Groups")
	}
	sources := RoleSources(user, groups)
	wantSources := []RoleSource{
		{RoleID: "crm", Via: []string{"sales"}},
		{RoleID: "wiki", Via: []string{RoleSourceDirect, "sales"}},
		{RoleID: "admin-app", Via: []string{RoleSourceDirect}},
	}
	if !reflect.DeepEqual(sources, wantSources) {
		t.Fatalf("RoleSources = %+v, want %+v", sources, wantSources)
	}
	if got := EffectiveGroups(User{ID: "bob"}, groups); len(got) != 0 || got == nil {
		t.Fatalf("EffectiveGroups for a user without groups = %#v, want empty slice", got)
	}
}

package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/service"
)

func ptr[T any](v T) *T { return &v }

func TestUserEmailIsOptional(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()
	created, err := svc.CreateUsers(ctx, "admin", []service.NewUser{
		{ID: "no-mail", Name: "メールなし", Password: "temporary-pass"},
		{ID: "with-mail", Name: "メールあり", Password: "temporary-pass", Email: " taro@example.lg.jp "},
	})
	if err != nil {
		t.Fatal(err)
	}
	if created[0].Email != "" || created[1].Email != "taro@example.lg.jp" {
		t.Fatalf("emails=%q %q", created[0].Email, created[1].Email)
	}
	for _, bad := range []string{"taro", "Taro <taro@example.lg.jp>", "a@b@c", "taro@"} {
		if _, err := svc.CreateUsers(ctx, "admin", []service.NewUser{{ID: "bad", Name: "Bad", Password: "temporary-pass", Email: bad}}); !errors.Is(err, service.ErrInvalid) {
			t.Fatalf("email %q error=%v", bad, err)
		}
	}
	update := service.UpdateUser{Name: "メールあり", Role: domain.RoleUser, Enabled: true}
	user, err := svc.UpdateUser(ctx, "admin", "with-mail", update)
	if err != nil || user.Email != "taro@example.lg.jp" {
		t.Fatalf("omitted email must be kept: %q %v", user.Email, err)
	}
	update.Email = ptr("")
	user, err = svc.UpdateUser(ctx, "admin", "with-mail", update)
	if err != nil || user.Email != "" {
		t.Fatalf("empty email must clear: %q %v", user.Email, err)
	}
	update.Email = ptr("not-an-address")
	if _, err := svc.UpdateUser(ctx, "admin", "with-mail", update); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("invalid update error=%v", err)
	}
}

func TestRoleGroupsCannotBeAssignedToChannels(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()
	if _, err := svc.CreateGroup(ctx, "admin", domain.Group{ID: "hrns-admin", Name: "duckhrns 管理者", Kind: "superuser"}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("unknown kind error=%v", err)
	}
	if _, err := svc.CreateGroup(ctx, "admin", domain.Group{ID: "hrns-admin", Name: "duckhrns 管理者", Kind: domain.GroupRole}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateChannel(ctx, "admin", domain.Channel{ID: "room", Name: "Room", Type: domain.ChannelPrivate, Groups: []string{"hrns-admin"}}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("create with role group error=%v", err)
	}
	if _, err := svc.CreateChannel(ctx, "admin", domain.Channel{ID: "room", Name: "Room", Type: domain.ChannelPrivate}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangeChannelMembers(ctx, "admin", "room", service.ChannelMemberChanges{AddGroups: []string{"hrns-admin"}}); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("add role group error=%v", err)
	}

	if _, err := svc.CreateGroup(ctx, "admin", domain.Group{ID: "sales", Name: "営業部"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangeChannelMembers(ctx, "admin", "room", service.ChannelMemberChanges{AddGroups: []string{"sales"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateGroup(ctx, "admin", "sales", "営業部", ptr(domain.GroupRole)); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("assigned group became role group: %v", err)
	}
	group, err := svc.UpdateGroup(ctx, "admin", "sales", "営業課", nil)
	if err != nil || group.Kind != domain.GroupOrg || group.Name != "営業課" {
		t.Fatalf("rename keeps kind: %#v %v", group, err)
	}
	group, err = svc.UpdateGroup(ctx, "admin", "hrns-admin", "duckhrns 管理者", ptr(domain.GroupOrg))
	if err != nil || group.Kind != domain.GroupOrg {
		t.Fatalf("role group back to org: %#v %v", group, err)
	}
}

func TestRoleGroupMentionNotifiesNobody(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()
	for _, g := range []domain.Group{{ID: "sales", Name: "営業部"}, {ID: "hrns-admin", Name: "管理", Kind: domain.GroupRole}} {
		if _, err := svc.CreateGroup(ctx, "admin", g); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.ChangeGroupMembers(ctx, "admin", g.ID, []string{"alice"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.CreateChannel(ctx, "admin", domain.Channel{ID: "open", Name: "Open", Type: domain.ChannelPublic, Members: []string{"alice", "bob"}}); err != nil {
		t.Fatal(err)
	}
	m, err := svc.PostMessage(ctx, "bob", "open", "@group:hrns-admin 確認お願いします")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.MentionUserIDs) != 0 {
		t.Fatalf("role group mention notified %v", m.MentionUserIDs)
	}
	m, err = svc.PostMessage(ctx, "bob", "open", "@group:sales 確認お願いします")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.MentionUserIDs) != 1 || m.MentionUserIDs[0] != "alice" {
		t.Fatalf("org group mention=%v", m.MentionUserIDs)
	}
}

func TestRoleGroupAssignmentGrantsRoleToGroupMembers(t *testing.T) {
	svc := setup(t)
	ctx := context.Background()
	for _, g := range []domain.Group{
		{ID: "sales", Name: "営業"},
		{ID: "dev", Name: "開発"},
		{ID: "crm", Name: "CRM", Kind: domain.GroupRole},
		{ID: "wiki", Name: "Wiki", Kind: domain.GroupRole},
	} {
		if _, err := svc.CreateGroup(ctx, "admin", g); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.ChangeGroupMembers(ctx, "admin", "sales", []string{"alice"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangeGroupMembers(ctx, "admin", "crm", []string{"alice", "bob"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ChangeRoleGroups(ctx, "alice", "crm", []string{"sales"}, nil); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("non-admin error=%v", err)
	}
	if _, err := svc.ChangeRoleGroups(ctx, "admin", "sales", []string{"dev"}, nil); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("assigning to an organization group error=%v", err)
	}
	if _, err := svc.ChangeRoleGroups(ctx, "admin", "crm", []string{"wiki"}, nil); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("assigning a role error=%v", err)
	}
	if _, err := svc.ChangeRoleGroups(ctx, "admin", "crm", []string{"missing"}, nil); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("assigning an unknown group error=%v", err)
	}
	if _, err := svc.ChangeRoleGroups(ctx, "admin", "missing", []string{"sales"}, nil); !errors.Is(err, service.ErrNotFound) {
		t.Fatalf("unknown role error=%v", err)
	}
	for _, role := range []string{"crm", "wiki"} {
		if _, err := svc.ChangeRoleGroups(ctx, "admin", role, []string{"sales", "dev"}, nil); err != nil {
			t.Fatal(err)
		}
	}
	detail, err := svc.GetGroupDetail(ctx, "admin", "crm")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.AssignedGroups) != 2 || detail.AssignedGroups[0].Name != "営業" {
		t.Fatalf("assigned groups=%+v", detail.AssignedGroups)
	}
	via := map[string][]string{}
	for _, m := range detail.Members {
		via[m.ID] = m.Via
	}
	if len(via) != 2 || len(via["alice"]) != 2 || via["alice"][0] != domain.RoleSourceDirect || via["alice"][1] != "sales" || len(via["bob"]) != 1 || via["bob"][0] != domain.RoleSourceDirect {
		t.Fatalf("members via=%v", via)
	}
	org, err := svc.GetGroupDetail(ctx, "admin", "sales")
	if err != nil || len(org.Roles) != 2 || org.Roles[0].ID != "crm" {
		t.Fatalf("organization group roles=%+v err=%v", org, err)
	}

	access, err := svc.GetUserAccess(ctx, "admin", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(access.Groups) != 1 || access.Groups[0].ID != "sales" || len(access.Roles) != 2 || access.Roles[1].ID != "wiki" || access.Roles[1].Via[0] != "sales" {
		t.Fatalf("access=%+v", access)
	}
	if _, err := svc.GetUserAccess(ctx, "alice", "alice"); !errors.Is(err, service.ErrForbidden) {
		t.Fatalf("non-admin access error=%v", err)
	}

	// Kind changes must not leave dangling assignments.
	if _, err := svc.UpdateGroup(ctx, "admin", "sales", "営業", ptr(domain.GroupRole)); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("assigned group to role error=%v", err)
	}
	if _, err := svc.UpdateGroup(ctx, "admin", "crm", "CRM", ptr(domain.GroupOrg)); !errors.Is(err, service.ErrInvalid) {
		t.Fatalf("role with groups to organization error=%v", err)
	}
	if _, err := svc.UpdateGroup(ctx, "admin", "crm", "CRM 改", nil); err != nil {
		t.Fatal(err)
	}
	detail, err = svc.GetGroupDetail(ctx, "admin", "crm")
	if err != nil || len(detail.Groups) != 2 {
		t.Fatalf("rename lost assignments: %+v err=%v", detail, err)
	}

	// Deleting an organization group removes it from every role.
	if err := svc.DeleteGroup(ctx, "admin", "sales"); err != nil {
		t.Fatal(err)
	}
	detail, err = svc.GetGroupDetail(ctx, "admin", "wiki")
	if err != nil || len(detail.Groups) != 1 || detail.Groups[0] != "dev" || len(detail.Members) != 0 {
		t.Fatalf("after delete wiki=%+v err=%v", detail, err)
	}
	detail, err = svc.ChangeRoleGroups(ctx, "admin", "wiki", nil, []string{"dev"})
	if err != nil || detail.Groups != nil || detail.AssignedGroups == nil {
		t.Fatalf("after removal wiki=%+v err=%v", detail, err)
	}
	if _, err := svc.UpdateGroup(ctx, "admin", "wiki", "Wiki", ptr(domain.GroupOrg)); err != nil {
		t.Fatalf("role without groups to organization: %v", err)
	}
}

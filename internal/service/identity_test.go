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

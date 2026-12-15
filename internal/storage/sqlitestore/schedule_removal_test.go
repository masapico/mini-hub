package sqlitestore

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/masapico/minihub/internal/domain"
)

func TestUpgradeV10RemovesScheduleData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	before, err := s.AddMessage(ctx, "chat", domain.Message{UserID: "alice", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	announcement, err := s.AddMessage(ctx, "chat", domain.Message{UserID: "alice", Text: "予定調整を公開しました: meeting"})
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the v10 schedule tables and links that older builds wrote.
	if _, err := s.write.Exec(fmt.Sprintf(`CREATE TABLE schedules(id TEXT PRIMARY KEY, data TEXT NOT NULL CHECK(json_valid(data)));
CREATE TABLE response_events(schedule_id TEXT NOT NULL,seq INTEGER NOT NULL,user_id TEXT NOT NULL,data TEXT NOT NULL CHECK(json_valid(data)),PRIMARY KEY(schedule_id,seq));
CREATE INDEX response_latest ON response_events(schedule_id,user_id,seq DESC);
INSERT INTO schedules(id,data) VALUES('plan','{"id":"plan","channelId":"chat"}');
INSERT INTO response_events(schedule_id,seq,user_id,data) VALUES('plan',1,'bob','{}');
INSERT INTO counters(kind,id,last_seq) VALUES('schedule','plan',1);
INSERT INTO withdrawals(kind,channel_id,target_id,data) VALUES('schedule','chat','plan','{"version":1,"kind":"schedule","channelId":"chat","targetId":"plan","actorId":"alice","at":"2026-01-02T03:04:05Z"}');
UPDATE messages SET schedule_id='plan',schedule_event='published' WHERE channel_id='chat' AND seq=%d;
PRAGMA user_version=10;`, announcement.Seq)); err != nil {
		t.Fatal(err)
	}
	var linked int
	if err := s.write.QueryRow("SELECT COUNT(*) FROM messages WHERE schedule_id='plan'").Scan(&linked); err != nil || linked != 1 {
		t.Fatalf("setup linked=%d err=%v", linked, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = OpenExisting(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var ver int
	if err := s.read.QueryRowContext(ctx, "PRAGMA user_version").Scan(&ver); err != nil || ver != SchemaVersion {
		t.Fatalf("version=%d err=%v", ver, err)
	}
	for _, table := range []string{"schedules", "response_events"} {
		var n int
		if err := s.read.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE name=?", table).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s remains: n=%d err=%v", table, n, err)
		}
	}
	var leftovers int
	if err := s.read.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM counters WHERE kind='schedule')+(SELECT COUNT(*) FROM withdrawals WHERE kind='schedule')+(SELECT COUNT(*) FROM messages WHERE schedule_id IS NOT NULL OR schedule_event IS NOT NULL)`).Scan(&leftovers); err != nil || leftovers != 0 {
		t.Fatalf("leftovers=%d err=%v", leftovers, err)
	}
	m, err := s.GetMessage(ctx, "chat", announcement.Seq)
	if err != nil || m.Text != announcement.Text || m.ID != announcement.ID {
		t.Fatalf("announcement=%+v err=%v", m, err)
	}
	if _, err := s.GetMessage(ctx, "chat", before.Seq); err != nil {
		t.Fatal(err)
	}
	w, err := s.GetWithdrawal(ctx, "message", "chat", fmt.Sprint(announcement.Seq))
	if err != nil || w.Kind != "message" || w.ActorID != "alice" || w.TargetID != fmt.Sprint(announcement.Seq) {
		t.Fatalf("withdrawn schedule announcement became visible: %+v err=%v", w, err)
	}
	if _, err := s.GetWithdrawal(ctx, "message", "chat", fmt.Sprint(before.Seq)); err == nil {
		t.Fatal("unrelated message was withdrawn")
	}
	next, err := s.AddMessage(ctx, "chat", domain.Message{UserID: "alice", Text: "after"})
	if err != nil || next.Seq <= announcement.Seq {
		t.Fatalf("next seq=%d err=%v", next.Seq, err)
	}
}

func TestNewDatabaseHasNoScheduleTables(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var ver, n int
	if err := s.read.QueryRow("PRAGMA user_version").Scan(&ver); err != nil || ver != SchemaVersion {
		t.Fatalf("version=%d err=%v", ver, err)
	}
	if err := s.read.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name IN ('schedules','response_events','response_latest')").Scan(&n); err != nil || n != 0 {
		t.Fatalf("schedule objects=%d err=%v", n, err)
	}
}

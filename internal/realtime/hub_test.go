package realtime_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/crypto/bcrypt"

	"github.com/masapico/minihub/internal/auth"
	"github.com/masapico/minihub/internal/domain"
	"github.com/masapico/minihub/internal/httpapi"
	"github.com/masapico/minihub/internal/realtime"
	"github.com/masapico/minihub/internal/service"
	"github.com/masapico/minihub/internal/storage/storetest"
)

func TestHubPublishesOnlyAuthorizedEvents(t *testing.T) {
	hub := realtime.New(
		func(*http.Request) (string, error) { return "alice", nil },
		func(_ context.Context, userID, channelID string) bool {
			return userID == "alice" && channelID == "general"
		},
		func(_ context.Context, userID, channelID string) bool {
			return userID == "alice" && channelID == "general"
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	server := httptest.NewServer(hub)
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	waitConnections(t, hub, 1)

	hub.NewMessage(context.Background(), "secret", 1)
	hub.NewMessage(context.Background(), "general", 42)
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var event realtime.Event
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "new_message" || event.ChannelID != "general" || event.Seq != 42 {
		t.Fatalf("unexpected event: %#v", event)
	}
	hub.ThreadUpdated(context.Background(), "secret", 1, 2, "bob")
	hub.ThreadUpdated(context.Background(), "general", 40, 43, "bob")
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "thread_updated" || event.ThreadRootSeq != 40 || event.Seq != 43 || event.UserID != "bob" {
		t.Fatalf("unexpected thread event: %#v", event)
	}
	hub.ReactionChanged(context.Background(), "general", 41)
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "reaction_changed" || event.ChannelID != "general" || event.MessageSeq != 41 {
		t.Fatalf("unexpected reaction event: %#v", event)
	}
	hub.PollChanged(context.Background(), "general", "poll1", 7)
	event = realtime.Event{}
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "poll_changed" || event.ChannelID != "general" || event.PollID != "poll1" || event.Revision != 7 {
		t.Fatalf("unexpected poll event: %#v", event)
	}
	hub.ChannelsChanged(context.Background())
	event = realtime.Event{}
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "channels_changed" || event.ChannelID != "" {
		t.Fatalf("unexpected channels event: %#v", event)
	}
}

// waitConnections waits until the hub has registered conns connections. The hub
// registers a connection after the handshake response, so Dial can return first
// and an event published in between would have no recipient.
func waitConnections(t *testing.T, hub *realtime.Hub, conns int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, n := hub.ConnectionStats()
		if n == conns {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected %d connections, got %d", conns, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestHubRejectsUnknownUser(t *testing.T) {
	hub := realtime.New(
		func(*http.Request) (string, error) { return "", errors.New("unauthenticated") },
		func(context.Context, string, string) bool { return false },
		func(context.Context, string, string) bool { return false },
		nil,
	)
	server := httptest.NewServer(hub)
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	conn, response, err := websocket.DefaultDialer.Dial(url, nil)
	if conn != nil {
		conn.Close()
	}
	if err == nil {
		t.Fatal("expected handshake failure")
	}
	if response == nil || response.StatusCode != 401 {
		t.Fatalf("response=%v error=%v", response, err)
	}
}

type presenceFixture struct {
	t      *testing.T
	hub    *realtime.Hub
	server *httptest.Server
}

// newPresenceHub lets alice and carol watch "general" (members alice, bob, carol);
// "other" has only mallory as a member.
func newPresenceHub(t *testing.T) *presenceFixture {
	t.Helper()
	hub := realtime.New(
		func(r *http.Request) (string, error) { return r.Header.Get("X-User-ID"), nil },
		func(context.Context, string, string) bool { return true },
		func(context.Context, string, string) bool { return true },
		nil,
	)
	hub.SetPresenceInterval(50 * time.Millisecond)
	hub.SetPresenceMembers(func(_ context.Context, userID, channelID string) ([]string, error) {
		if channelID != "general" || (userID != "alice" && userID != "carol") {
			return nil, errors.New("forbidden")
		}
		return []string{"alice", "bob", "carol"}, nil
	})
	server := httptest.NewServer(hub)
	t.Cleanup(func() {
		server.Close()
		hub.Close()
	})
	return &presenceFixture{t: t, hub: hub, server: server}
}

func (f *presenceFixture) dial(id string) *websocket.Conn {
	f.t.Helper()
	header := http.Header{"X-User-ID": []string{id}}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(f.server.URL, "http"), header)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = conn.Close() })
	return conn
}

// presenceReader collects presence events from a connection in the background, because
// a timed-out read leaves a gorilla/websocket connection unusable.
type presenceReader struct {
	conn   *websocket.Conn
	events chan realtime.Event
}

func readPresence(conn *websocket.Conn) *presenceReader {
	r := &presenceReader{conn: conn, events: make(chan realtime.Event, 64)}
	go func() {
		defer close(r.events)
		for {
			var event realtime.Event
			if err := conn.ReadJSON(&event); err != nil {
				return
			}
			if strings.HasPrefix(event.Type, "presence_") {
				r.events <- event
			}
		}
	}()
	return r
}

func (r *presenceReader) next(t *testing.T, wait time.Duration) (realtime.Event, bool) {
	t.Helper()
	select {
	case event, ok := <-r.events:
		return event, ok
	case <-time.After(wait):
		return realtime.Event{}, false
	}
}

func (r *presenceReader) watch(t *testing.T, channelID string) realtime.Event {
	t.Helper()
	if err := r.conn.WriteJSON(realtime.Event{Type: "presence_watch", ChannelID: channelID}); err != nil {
		t.Fatal(err)
	}
	event, ok := r.next(t, 2*time.Second)
	if !ok {
		t.Fatal("no presence reply")
	}
	return event
}

func joinIDs(ids []string) string { return strings.Join(ids, ",") }

func TestPresenceWatchSendsSnapshotThenOnlyChanges(t *testing.T) {
	f := newPresenceHub(t)
	alice := readPresence(f.dial("alice"))
	bob1 := f.dial("bob")
	bob2 := f.dial("bob")
	time.Sleep(150 * time.Millisecond) // let the initial connections flush
	if event := alice.watch(t, "other"); event.Type != "presence_unavailable" {
		t.Fatalf("denied watch: %+v", event)
	}
	// The snapshot excludes the watcher itself.
	event := alice.watch(t, "general")
	if event.Type != "presence_snapshot" || event.OnlineUserIDs == nil || joinIDs(*event.OnlineUserIDs) != "bob" {
		t.Fatalf("snapshot: %+v", event)
	}
	// Carol connecting is sent alone, as a change rather than a new snapshot.
	carol := readPresence(f.dial("carol"))
	event, ok := alice.next(t, 2*time.Second)
	if !ok || event.Type != "presence_changed" || joinIDs(event.Online) != "carol" || len(event.Offline) != 0 || event.OnlineUserIDs != nil {
		t.Fatalf("carol online: %+v", event)
	}
	time.Sleep(150 * time.Millisecond)
	if event := carol.watch(t, "general"); joinIDs(*event.OnlineUserIDs) != "alice,bob" {
		t.Fatalf("carol snapshot: %+v", event)
	}
	// A remaining tab keeps Bob online: closing one tab sends nothing.
	_ = bob1.Close()
	if event, ok := alice.next(t, 300*time.Millisecond); ok {
		t.Fatalf("one of two tabs closed: %+v", event)
	}
	_ = bob2.Close()
	event, ok = alice.next(t, 2*time.Second)
	if !ok || event.Type != "presence_changed" || joinIDs(event.Offline) != "bob" || len(event.Online) != 0 {
		t.Fatalf("bob offline: %+v", event)
	}
	// Users outside the watched channel never produce events.
	f.dial("mallory")
	if event, ok := alice.next(t, 300*time.Millisecond); ok {
		t.Fatalf("unwatched user: %+v", event)
	}
}

func TestPresenceSuppressesReconnectWithinInterval(t *testing.T) {
	f := newPresenceHub(t)
	f.hub.SetPresenceInterval(500 * time.Millisecond)
	alice := readPresence(f.dial("alice"))
	bob := f.dial("bob")
	time.Sleep(700 * time.Millisecond) // let the initial connections flush
	alice.watch(t, "general")
	// Bob reloads: disconnect and reconnect inside one window.
	_ = bob.Close()
	time.Sleep(50 * time.Millisecond)
	f.dial("bob")
	if event, ok := alice.next(t, time.Second); ok {
		t.Fatalf("reconnect within interval: %+v", event)
	}
	// Connect then disconnect within one window sends nothing either.
	carol := f.dial("carol")
	time.Sleep(50 * time.Millisecond)
	_ = carol.Close()
	if event, ok := alice.next(t, time.Second); ok {
		t.Fatalf("connect and disconnect within interval: %+v", event)
	}
}

func TestPresenceWatchDuringPendingChangeReceivesFinalState(t *testing.T) {
	f := newPresenceHub(t)
	f.hub.SetPresenceInterval(500 * time.Millisecond)
	alice := readPresence(f.dial("alice"))
	bob := f.dial("bob")
	time.Sleep(700 * time.Millisecond) // let Bob's connection flush
	// Bob drops, Alice's snapshot sees him offline, then he returns in the same window.
	_ = bob.Close()
	deadline := time.Now().Add(2 * time.Second)
	for {
		event := alice.watch(t, "general")
		if joinIDs(*event.OnlineUserIDs) == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("bob did not go offline")
		}
		time.Sleep(10 * time.Millisecond)
	}
	f.dial("bob")
	event, ok := alice.next(t, 2*time.Second)
	if !ok || event.Type != "presence_changed" || joinIDs(event.Online) != "bob" {
		t.Fatalf("watch taken mid-window must be corrected: %+v", event)
	}
}

func TestPresenceWatchesResetOnChannelsChanged(t *testing.T) {
	f := newPresenceHub(t)
	alice := readPresence(f.dial("alice"))
	time.Sleep(150 * time.Millisecond)
	alice.watch(t, "general")
	f.hub.ChannelsChanged(context.Background())
	f.dial("bob")
	if event, ok := alice.next(t, 500*time.Millisecond); ok {
		t.Fatalf("watch survived channels_changed: %+v", event)
	}
}

func TestHubRelaysTypingForAuthorizedPoster(t *testing.T) {
	hub := realtime.New(
		func(r *http.Request) (string, error) {
			id := r.Header.Get("X-User-ID")
			if id == "" {
				return "", errors.New("unauthenticated")
			}
			return id, nil
		},
		func(_ context.Context, userID, channelID string) bool {
			return channelID == "general" && (userID == "alice" || userID == "bob" || userID == "charlie")
		},
		func(_ context.Context, userID, channelID string) bool {
			return channelID == "general" && userID == "alice"
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	server := httptest.NewServer(hub)
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	dial := func(userID string) *websocket.Conn {
		t.Helper()
		header := http.Header{}
		header.Set("X-User-ID", userID)
		conn, _, err := websocket.DefaultDialer.Dial(url, header)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	alice := dial("alice")
	defer alice.Close()
	bob := dial("bob")
	defer bob.Close()
	charlie := dial("charlie")
	defer charlie.Close()
	waitConnections(t, hub, 3)

	if err := alice.WriteJSON(realtime.Event{Type: "typing_start", ChannelID: "general", ThreadRootSeq: 42, UserID: "mallory"}); err != nil {
		t.Fatal(err)
	}
	_ = bob.SetReadDeadline(time.Now().Add(2 * time.Second))
	var event realtime.Event
	if err := bob.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "typing_start" || event.ChannelID != "general" || event.ThreadRootSeq != 42 || event.UserID != "alice" || event.TypingID == "" {
		t.Fatalf("unexpected typing event: %#v", event)
	}
	if err := alice.WriteJSON(realtime.Event{Type: "typing_start", ChannelID: "general", ThreadRootSeq: 43}); err != nil {
		t.Fatal(err)
	}
	if err := bob.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "typing_stop" || event.ThreadRootSeq != 42 || event.UserID != "alice" {
		t.Fatalf("unexpected typing scope stop: %#v", event)
	}
	if err := bob.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "typing_start" || event.ThreadRootSeq != 43 || event.UserID != "alice" {
		t.Fatalf("unexpected typing scope start: %#v", event)
	}
	if err := alice.WriteJSON(realtime.Event{Type: "typing_stop", ChannelID: "general", ThreadRootSeq: 42}); err != nil {
		t.Fatal(err)
	}
	if err := alice.WriteJSON(realtime.Event{Type: "typing_stop", ChannelID: "general", ThreadRootSeq: 43}); err != nil {
		t.Fatal(err)
	}
	if err := bob.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "typing_stop" || event.ThreadRootSeq != 43 || event.UserID != "alice" {
		t.Fatalf("unexpected final typing stop: %#v", event)
	}

	if err := charlie.WriteJSON(realtime.Event{Type: "typing_start", ChannelID: "general"}); err != nil {
		t.Fatal(err)
	}
	_ = bob.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if err := bob.ReadJSON(&event); err == nil {
		t.Fatalf("unauthorized typing event was relayed: %#v", event)
	}
	_ = alice.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if err := alice.ReadJSON(&event); err == nil {
		t.Fatalf("sender received its own typing event: %#v", event)
	}
}

func TestCommittedHTTPMessageProducesRealtimeEvent(t *testing.T) {
	ctx := context.Background()
	store, err := storetest.New(t, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("a-secure-test-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	for _, user := range []domain.User{{ID: "admin", Name: "Admin", Role: domain.RoleAdmin, Enabled: true}, {ID: "alice", Name: "Alice", Role: domain.RoleUser, Enabled: true, PasswordHash: string(hash)}} {
		user := user
		if err := store.SaveUser(ctx, &user); err != nil {
			t.Fatal(err)
		}
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.New(store)
	if _, err := svc.CreateChannel(ctx, "admin", domain.Channel{ID: "general", Name: "General", Type: domain.ChannelPublic, Members: []string{"alice"}}); err != nil {
		t.Fatal(err)
	}
	sessions := auth.NewManager(store, false)
	hub := realtime.New(sessions.Authenticate, svc.CanReadChannel, svc.CanPostChannel, logger)
	svc.SetMessagePublisher(hub)
	mux := http.NewServeMux()
	mux.Handle("/api/realtime", hub)
	mux.Handle("/api/", httpapi.New(svc, sessions, logger))
	server := httptest.NewServer(mux)
	defer server.Close()

	loginBody, _ := json.Marshal(map[string]string{"userId": "alice", "password": "a-secure-test-password"})
	loginResponse, err := http.Post(server.URL+"/api/auth/login", "application/json", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatal(err)
	}
	defer loginResponse.Body.Close()
	var login struct {
		CSRFToken string `json:"csrfToken"`
	}
	if err := json.NewDecoder(loginResponse.Body).Decode(&login); err != nil {
		t.Fatal(err)
	}
	if len(loginResponse.Cookies()) != 1 {
		t.Fatal("session cookie was not returned")
	}
	requestHeader := http.Header{}
	requestHeader.Set("Cookie", loginResponse.Cookies()[0].String())
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/realtime"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, requestHeader)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	waitConnections(t, hub, 1)
	body, _ := json.Marshal(map[string]string{"text": "hello"})
	req, err := http.NewRequest(http.MethodPost, server.URL+"/api/channels/general/messages", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(loginResponse.Cookies()[0])
	req.Header.Set("X-CSRF-Token", login.CSRFToken)
	req.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("post status=%d", response.StatusCode)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	var event realtime.Event
	if err := conn.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.ChannelID != "general" || event.Seq != 1 {
		t.Fatalf("unexpected event: %#v", event)
	}
}

func TestOnlineCountWatchAndConnectionStats(t *testing.T) {
	hub := realtime.New(
		func(r *http.Request) (string, error) { return r.Header.Get("X-User-ID"), nil },
		func(context.Context, string, string) bool { return true },
		func(context.Context, string, string) bool { return true },
		nil,
	)
	defer hub.Close()

	server := httptest.NewServer(hub)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	dial := func(id string) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"X-User-ID": []string{id}})
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	// The hub registers a connection after the handshake response, so Dial can
	// return before ConnectionStats reflects it.
	waitStats := func(wantUsers, wantConns int) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			users, conns := hub.ConnectionStats()
			if users == wantUsers && conns == wantConns {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected %d users, %d conns; got %d users, %d conns", wantUsers, wantConns, users, conns)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	conn1 := dial("user-1")
	defer conn1.Close()
	conn2 := dial("user-2")
	defer conn2.Close()
	waitStats(2, 2)

	// conn1 registers for online count watch
	if err := conn1.WriteJSON(realtime.Event{Type: "online_count_watch"}); err != nil {
		t.Fatal(err)
	}
	_ = conn1.SetReadDeadline(time.Now().Add(2 * time.Second))
	var event realtime.Event
	if err := conn1.ReadJSON(&event); err != nil {
		t.Fatal(err)
	}
	if event.Type != "online_count" || event.OnlineCount != 2 {
		t.Fatalf("expected onlineCount=2, got %#v", event)
	}

	// conn2 disconnects
	_ = conn2.Close()

	// conn1 should receive updated onlineCount=1 after debounce flush. The flush
	// scheduled by the connections may still deliver onlineCount=2 first.
	_ = conn1.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		if err := conn1.ReadJSON(&event); err != nil {
			t.Fatal(err)
		}
		if event.Type != "online_count" || (event.OnlineCount != 1 && event.OnlineCount != 2) {
			t.Fatalf("expected onlineCount=1, got %#v", event)
		}
		if event.OnlineCount == 1 {
			break
		}
	}

	waitStats(1, 1)
}

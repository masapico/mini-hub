package realtime_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/masapico/minihub/internal/realtime"
)

func TestDisconnectSessionClosesOnlyMatchingSession(t *testing.T) {
	hub := realtime.New(
		func(r *http.Request) (string, error) { return "alice", nil },
		func(context.Context, string, string) bool { return true },
		func(context.Context, string, string) bool { return true },
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	hub.SetSessionValidator(func(r *http.Request) (string, time.Time) {
		return r.Header.Get("X-Session-Hash"), time.Now().Add(time.Hour)
	}, func(context.Context, string) bool { return true })
	server := httptest.NewServer(hub)
	defer server.Close()
	defer hub.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/"
	c1, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"X-Session-Hash": {"sess-a"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c1.Close()
	c2, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"X-Session-Hash": {"sess-b"}})
	if err != nil {
		t.Fatal(err)
	}
	defer c2.Close()
	waitConnections(t, hub, 2)

	hub.DisconnectSession("sess-a")
	waitConnections(t, hub, 1)

	_ = c1.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := c1.ReadMessage(); err == nil {
		t.Fatal("expected sess-a connection to be closed")
	}
	hub.NewMessage(context.Background(), "general", 7)
	_ = c2.SetReadDeadline(time.Now().Add(time.Second))
	var event realtime.Event
	if err := c2.ReadJSON(&event); err != nil || event.Seq != 7 {
		t.Fatalf("expected sess-b to stay open and receive event: %+v err=%v", event, err)
	}
}

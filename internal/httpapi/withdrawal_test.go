package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/masapico/minihub/internal/domain"
)

func TestWithdrawalHTTPRoutes(t *testing.T) {
	h := setupAPI(t)
	created := request(t, h, http.MethodPost, "/api/channels", "admin", map[string]any{"id": "c", "name": "Chat", "type": "public", "members": []string{"alice"}})
	if created.Code != http.StatusCreated {
		t.Fatal(created.Body.String())
	}
	m := request(t, h, http.MethodPost, "/api/channels/c/messages", "alice", map[string]any{"text": "wrong text"})
	if m.Code != http.StatusCreated {
		t.Fatal(m.Body.String())
	}
	w := request(t, h, http.MethodPost, "/api/channels/c/messages/1/withdraw", "alice", nil)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "wrong text") || !strings.Contains(w.Body.String(), "withdrawnAt") {
		t.Fatalf("message withdrawal=%d %s", w.Code, w.Body.String())
	}
	history := request(t, h, http.MethodGet, "/api/channels/c/messages?limit=10", "alice", nil)
	if strings.Contains(history.Body.String(), "wrong text") {
		t.Fatalf("message leaked: %s", history.Body.String())
	}
	p := request(t, h, http.MethodPost, "/api/polls", "alice", map[string]any{"channelId": "c", "question": "wrong question", "options": []string{"A", "B"}})
	if p.Code != http.StatusCreated {
		t.Fatal(p.Body.String())
	}
	var poll struct {
		Poll domain.Poll `json:"poll"`
	}
	if err := json.Unmarshal(p.Body.Bytes(), &poll); err != nil {
		t.Fatal(err)
	}
	w = request(t, h, http.MethodPost, "/api/polls/"+poll.Poll.ID+"/withdraw", "alice", nil)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "wrong question") {
		t.Fatalf("poll withdrawal=%d %s", w.Code, w.Body.String())
	}
	detail := request(t, h, http.MethodGet, "/api/polls/"+poll.Poll.ID, "alice", nil)
	if strings.Contains(detail.Body.String(), "wrong question") {
		t.Fatalf("poll leaked: %s", detail.Body.String())
	}
	history = request(t, h, http.MethodGet, "/api/channels/c/messages?limit=10", "alice", nil)
	if strings.Contains(history.Body.String(), "wrong question") {
		t.Fatalf("announcement leaked: %s", history.Body.String())
	}
	for _, tc := range []struct{ path, content string }{
		{"/api/channels/c/messages/1/restore", "wrong text"},
		{"/api/polls/" + poll.Poll.ID + "/restore", "wrong question"},
	} {
		r := request(t, h, http.MethodPost, tc.path, "alice", nil)
		if r.Code != http.StatusOK || !strings.Contains(r.Body.String(), tc.content) {
			t.Fatalf("restore %s=%d %s", tc.path, r.Code, r.Body.String())
		}
	}
}

func TestScheduleRoutesAreRemoved(t *testing.T) {
	h := setupAPI(t)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/schedules"},
		{http.MethodPost, "/api/schedules"},
		{http.MethodGet, "/api/schedules/abc"},
	} {
		if r := request(t, h, tc.method, tc.path, "alice", nil); r.Code != http.StatusNotFound {
			t.Fatalf("%s %s=%d %s", tc.method, tc.path, r.Code, r.Body.String())
		}
	}
}

func TestPollShowVotersHTTP(t *testing.T) {
	h := setupAPI(t)
	if created := request(t, h, http.MethodPost, "/api/channels", "admin", map[string]any{"id": "c", "name": "Chat", "type": "public", "members": []string{"alice"}}); created.Code != http.StatusCreated {
		t.Fatal(created.Body.String())
	}
	p := request(t, h, http.MethodPost, "/api/polls", "alice", map[string]any{"channelId": "c", "question": "named", "options": []string{"A", "B"}, "showVoters": true})
	if p.Code != http.StatusCreated {
		t.Fatal(p.Body.String())
	}
	var created struct {
		Poll domain.Poll `json:"poll"`
	}
	if err := json.Unmarshal(p.Body.Bytes(), &created); err != nil || !created.Poll.ShowVoters {
		t.Fatalf("poll=%+v err=%v", created.Poll, err)
	}
	v := request(t, h, http.MethodPut, "/api/polls/"+created.Poll.ID+"/vote", "alice", map[string]any{"revision": 0, "optionIds": []string{"o1"}})
	if v.Code != http.StatusOK || !strings.Contains(v.Body.String(), `"voters":["alice"]`) {
		t.Fatalf("vote=%d %s", v.Code, v.Body.String())
	}
	read := request(t, h, http.MethodGet, "/api/channels/c/read", "alice", nil)
	if read.Code != http.StatusOK || !strings.Contains(read.Body.String(), `"unreadCount":0`) {
		t.Fatalf("author read status=%d %s", read.Code, read.Body.String())
	}
}

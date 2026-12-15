package domain

import (
	"encoding/json"
	"testing"
)

func TestPollWithoutShowVotersIsAnonymous(t *testing.T) {
	var p Poll
	if err := json.Unmarshal([]byte(`{"version":1,"id":"p","channelId":"c","question":"Q","options":[],"multiple":false,"status":"open"}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.ShowVoters {
		t.Fatal("poll stored before voter visibility existed must stay anonymous")
	}
}

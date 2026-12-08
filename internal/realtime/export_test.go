package realtime

import "time"

// SetPresenceInterval shortens presence batching so tests do not wait for the production interval.
func (h *Hub) SetPresenceInterval(d time.Duration) {
	h.mu.Lock()
	h.presenceInterval = d
	h.mu.Unlock()
}

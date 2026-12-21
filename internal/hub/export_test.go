package hub

// holding reports whether a holder is running for stream (tests only).
func (h *Hub) holding(stream string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.holders[stream] != nil
}

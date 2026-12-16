package debugbar

import (
	"sync"
)

// store keeps the most recent requests' snapshots in memory.
type store struct {
	mu       sync.RWMutex
	capacity int
	order    []string
	byID     map[string]*Snapshot
}

func newStore(capacity int) *store {
	return &store{capacity: capacity, byID: map[string]*Snapshot{}}
}

// put keeps s, dropping the oldest snapshot when the store is full.
func (st *store) put(s *Snapshot) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.byID[s.ID]; !ok {
		st.order = append(st.order, s.ID)
	}
	st.byID[s.ID] = s
	for len(st.order) > st.capacity {
		delete(st.byID, st.order[0])
		st.order = st.order[1:]
	}
}

func (st *store) get(id string) (*Snapshot, bool) {
	st.mu.RLock()
	defer st.mu.RUnlock()
	s, ok := st.byID[id]

	return s, ok
}

// list returns the summaries of the kept snapshots, newest first.
func (st *store) list() []Summary {
	st.mu.RLock()
	defer st.mu.RUnlock()
	out := make([]Summary, 0, len(st.order))
	for i := len(st.order) - 1; i >= 0; i-- {
		out = append(out, st.byID[st.order[i]].summary())
	}

	return out
}

func (st *store) len() int {
	st.mu.RLock()
	defer st.mu.RUnlock()

	return len(st.order)
}

package engine

import (
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"approute/internal/model"
)

type flowRecord struct {
	mu sync.Mutex
	c  model.Connection

	sent     atomic.Int64
	received atomic.Int64
	lastSeen atomic.Int64
}

func newFlowRecord(c model.Connection) *flowRecord {
	now := time.Now()
	if c.StartedAt == "" {
		c.StartedAt = now.Format(time.RFC3339)
	}
	if c.LastSeen == "" {
		c.LastSeen = c.StartedAt
	}
	r := &flowRecord{c: c}
	r.lastSeen.Store(now.UnixNano())
	return r
}

func (r *flowRecord) addSent(n int64) {
	if n <= 0 {
		return
	}
	r.sent.Add(n)
	r.lastSeen.Store(time.Now().UnixNano())
}

func (r *flowRecord) addReceived(n int64) {
	if n <= 0 {
		return
	}
	r.received.Add(n)
	r.lastSeen.Store(time.Now().UnixNano())
}

func (r *flowRecord) touch() {
	r.lastSeen.Store(time.Now().UnixNano())
}

func (r *flowRecord) snapshot() model.Connection {
	r.mu.Lock()
	c := r.c
	r.mu.Unlock()
	c.BytesSent = r.sent.Load()
	c.BytesReceived = r.received.Load()
	if ns := r.lastSeen.Load(); ns > 0 {
		c.LastSeen = time.Unix(0, ns).Format(time.RFC3339)
	}
	return c
}

func (r *flowRecord) finish(status, errText string) model.Connection {
	r.mu.Lock()
	r.c.Status = status
	r.c.Error = errText
	r.mu.Unlock()
	return r.snapshot()
}

type Store struct {
	mu        sync.RWMutex
	active    map[string]*flowRecord
	recent    []model.Connection
	maxRecent int
}

func NewStore() *Store {
	return &Store{
		active:    make(map[string]*flowRecord),
		recent:    make([]model.Connection, 0, 128),
		maxRecent: 300,
	}
}

func (s *Store) Add(c model.Connection) *flowRecord {
	rec := newFlowRecord(c)
	s.mu.Lock()
	s.active[c.ID] = rec
	s.mu.Unlock()
	return rec
}

func (s *Store) AddRecent(c model.Connection) {
	now := time.Now().Format(time.RFC3339)
	if c.ID == "" {
		c.ID = "failed-" + now
	}
	if c.StartedAt == "" {
		c.StartedAt = now
	}
	if c.LastSeen == "" {
		c.LastSeen = c.StartedAt
	}
	s.mu.Lock()
	s.recent = append(s.recent, c)
	if len(s.recent) > s.maxRecent {
		s.recent = s.recent[len(s.recent)-s.maxRecent:]
	}
	s.mu.Unlock()
}

func (s *Store) Finish(id, status, errText string) {
	s.mu.Lock()
	rec, ok := s.active[id]
	if ok {
		delete(s.active, id)
	}
	s.mu.Unlock()
	if !ok {
		return
	}
	s.mu.Lock()
	s.recent = append(s.recent, rec.finish(status, errText))
	if len(s.recent) > s.maxRecent {
		s.recent = s.recent[len(s.recent)-s.maxRecent:]
	}
	s.mu.Unlock()
}

func (s *Store) Touch(id string) {
	s.mu.RLock()
	rec := s.active[id]
	s.mu.RUnlock()
	if rec != nil {
		rec.touch()
	}
}

func (s *Store) FinishAll(status, errText string) {
	s.mu.Lock()
	if len(s.active) == 0 {
		s.mu.Unlock()
		return
	}
	recs := make([]*flowRecord, 0, len(s.active))
	for _, rec := range s.active {
		recs = append(recs, rec)
	}
	s.active = make(map[string]*flowRecord)
	s.mu.Unlock()

	s.mu.Lock()
	for _, rec := range recs {
		s.recent = append(s.recent, rec.finish(status, errText))
	}
	if len(s.recent) > s.maxRecent {
		s.recent = s.recent[len(s.recent)-s.maxRecent:]
	}
	s.mu.Unlock()
}

func (s *Store) Count() int {
	s.mu.RLock()
	n := len(s.active)
	s.mu.RUnlock()
	return n
}

func (s *Store) Snapshot() model.ConnectionsResponse {
	s.mu.RLock()
	active := make([]model.Connection, 0, len(s.active))
	for _, rec := range s.active {
		active = append(active, rec.snapshot())
	}
	recent := make([]model.Connection, len(s.recent))
	for i := range s.recent {
		recent[len(s.recent)-1-i] = s.recent[i]
	}
	s.mu.RUnlock()

	sort.Slice(active, func(i, j int) bool {
		if active[i].StartedAt == active[j].StartedAt {
			return active[i].ID > active[j].ID
		}
		return active[i].StartedAt > active[j].StartedAt
	})
	return model.ConnectionsResponse{Active: active, Recent: recent}
}

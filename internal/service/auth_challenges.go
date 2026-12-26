package service

import (
	"errors"
	"github.com/ciliverse/cilikube/internal/store"
	"sync"
	"time"
)

const (
	challengeLifetime = 5 * time.Minute
	challengeLimit    = 4096
)

type pendingChallenge[T any] struct {
	value   T
	expires time.Time
	timer   *time.Timer
}

// Standalone stores local state. HA uses the shared encrypted store.
// Timers remove abandoned requests even when the server receives no traffic.
type challengeStore[T any] struct {
	shared *store.SharedChallenges
	mu     sync.Mutex
	items  map[string]*pendingChallenge[T]
}

func (s *challengeStore[T]) put(key string, value T) error {
	if s.shared != nil {
		return s.shared.Put(key, value, challengeLifetime, challengeLimit)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.items == nil {
		s.items = make(map[string]*pendingChallenge[T])
	}
	if previous := s.items[key]; previous != nil {
		previous.timer.Stop()
	} else if len(s.items) >= challengeLimit {
		return errors.New("too many pending authentication requests")
	}
	entry := &pendingChallenge[T]{value: value, expires: time.Now().Add(challengeLifetime)}
	entry.timer = time.AfterFunc(challengeLifetime, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		// A second enrollment in this session may have replaced this one.
		if s.items[key] == entry {
			delete(s.items, key)
		}
	})
	s.items[key] = entry
	return nil
}

// consume takes an unexpired request exactly once. An enrollment can keep its
// secret after a mistyped code. Login attempts always consume their request.
func (s *challengeStore[T]) consume(key string, keep func(T) bool) (T, bool) {
	if s.shared != nil {
		var v T
		if s.shared.Take(key, &v, func() bool { return keep != nil && keep(v) }) {
			return v, true
		}
		var zero T
		return zero, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero T
	entry := s.items[key]
	if entry == nil {
		return zero, false
	}
	expired := !time.Now().Before(entry.expires)
	if !expired && keep != nil && keep(entry.value) {
		return zero, false
	}
	entry.timer.Stop()
	delete(s.items, key)
	if expired {
		return zero, false
	}
	return entry.value, true
}

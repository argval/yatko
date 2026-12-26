package cache

import (
	"errors"
	"sync"
	"time"
)

const (
	// notFoundTTL is how long a not-found answer is reused, so a new release
	// appears within this time.
	notFoundTTL = 90 * time.Second
	// failurePause is how long a stale entry waits after a failed refresh.
	failurePause = 30 * time.Second
	// maxFailures bounds the memory a flood of unknown repos can use.
	maxFailures = 10_000
	// maxFailureKey is the longest key to remember. Real names are far shorter,
	// but visitors choose the text.
	maxFailureKey = 512
)

// Only a 404 needs its original error. Other failures can carry large partial results.
var errPaused = errors.New("refresh paused")

type failure struct {
	err   error
	until time.Time
}

// failureMemory remembers recent fetch errors by cache key.
// ponytail: process-local, so each instance asks GitHub once per pause; move
// not-found answers to Redis if many instances make that costly.
type failureMemory struct {
	mu       sync.Mutex
	failures map[string]failure
}

// noteFetch records the outcome of a fetch. A nil err clears the key.
func (m *failureMemory) noteFetch(key string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil {
		delete(m.failures, key)
		return
	}
	if len(key) > maxFailureKey {
		return
	}
	now := time.Now()
	if len(m.failures) >= maxFailures {
		for k, f := range m.failures {
			if !now.Before(f.until) {
				delete(m.failures, k)
			}
		}
	}
	if m.failures == nil || len(m.failures) >= maxFailures {
		m.failures = make(map[string]failure)
	}
	pause := failurePause
	if isNotFound(err) {
		pause = notFoundTTL
	} else {
		err = errPaused
	}
	m.failures[key] = failure{err: err, until: now.Add(pause)}
}

func (m *failureMemory) recent(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if f, ok := m.failures[key]; ok && time.Now().Before(f.until) {
		return f.err
	}
	return nil
}

// RecentlyFailed reports whether the last fetch for key failed and its pause
// has not ended. Callers with optional data use it to skip a new attempt.
func (m *failureMemory) RecentlyFailed(key string) bool {
	return m.recent(key) != nil
}

// recentNotFound returns the remembered error only when the origin said the
// resource does not exist. Other errors may pass, so they are asked again.
func (m *failureMemory) recentNotFound(key string) error {
	if err := m.recent(key); isNotFound(err) {
		return err
	}
	return nil
}

// isNotFound recognizes origin errors through a method, so this package does
// not depend on the GitHub client.
func isNotFound(err error) bool {
	var nf interface{ NotFound() bool }
	return errors.As(err, &nf) && nf.NotFound()
}

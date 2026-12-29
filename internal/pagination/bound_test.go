package pagination

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestBoundCursorsDenyOtherBooksAndLegacyWithoutConsumingOrDeleting(t *testing.T) {
	store, _ := NewStore(Config{})
	state := json.RawMessage(`{"retained":"private-state"}`)
	token, err := store.SaveBound(KindRange, state, "book-a")
	if err != nil {
		t.Fatal(err)
	}
	for _, binding := range []string{"book-b", ""} {
		if _, err := store.take(KindRange, token, binding); !errors.Is(err, ErrInvalidToken) {
			t.Fatal("foreign take", err)
		}
		if err := store.delete(token, binding); !errors.Is(err, ErrInvalidToken) {
			t.Fatal("foreign delete", err)
		}
	}
	if _, err := store.TakeBound(KindFind, token, "book-a"); !errors.Is(err, ErrKindMismatch) {
		t.Fatal(err)
	}
	got, err := store.TakeBound(KindRange, token, "book-a")
	if err != nil || string(got) != string(state) {
		t.Fatal("own cursor lost", err)
	}
	if _, err := store.TakeBound(KindRange, token, "book-a"); !errors.Is(err, ErrExpired) {
		t.Fatal("one-shot cursor replay", err)
	}
	legacy, _ := store.Save(KindFind, state)
	if _, err := store.TakeBound(KindFind, legacy, "book-a"); !errors.Is(err, ErrInvalidToken) {
		t.Fatal(err)
	}
	if err := store.DeleteBound(legacy, "book-a"); !errors.Is(err, ErrInvalidToken) {
		t.Fatal(err)
	}
	if _, err := store.Take(KindFind, legacy); err != nil {
		t.Fatal("legacy cursor damaged", err)
	}
}

func TestBoundCursorCapacityTTLAndCleanup(t *testing.T) {
	now := time.Now()
	store, _ := NewStore(Config{Now: func() time.Time { return now }})
	for i := 0; i < MaxCursorsPerBinding; i++ {
		if _, err := store.SaveBound(KindRange, json.RawMessage(`{}`), "book-a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.SaveBound(KindRange, json.RawMessage(`{}`), "book-a"); !errors.Is(err, ErrLimit) {
		t.Fatal("per-book limit", err)
	}
	for i := MaxCursorsPerBinding; i < MaxBoundCursors; i++ {
		if _, err := store.SaveBound(KindFind, json.RawMessage(`{}`), string(rune(i))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.SaveBound(KindFind, json.RawMessage(`{}`), "fresh-book"); !errors.Is(err, ErrLimit) {
		t.Fatal("total limit", err)
	}
	legacy, err := store.Save(KindRange, json.RawMessage(`{}`))
	if err != nil {
		t.Fatal("bound capacity changed legacy", err)
	}
	now = now.Add(store.TTL())
	if got := store.Cleanup(now); got != MaxBoundCursors+1 {
		t.Fatal("expiry cleanup", got)
	}
	if _, err := store.Take(KindRange, legacy); !errors.Is(err, ErrExpired) {
		t.Fatal(err)
	}
	if _, err := store.SaveBound(KindRange, json.RawMessage(`{}`), "book-a"); err != nil {
		t.Fatal("capacity not released", err)
	}
	for _, binding := range []string{"", string(make([]byte, 129))} {
		if _, err := store.SaveBound(KindRange, json.RawMessage(`{}`), binding); !errors.Is(err, ErrInvalidState) {
			t.Fatal(err)
		}
	}
}

func TestBoundCursorConcurrentConsumersHaveExactlyOneWinner(t *testing.T) {
	store, _ := NewStore(Config{})
	token, _ := store.SaveBound(KindRange, json.RawMessage(`{}`), "book-a")
	var winners atomic.Int32
	var wait sync.WaitGroup
	for i := 0; i < 32; i++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, err := store.TakeBound(KindRange, token, "book-a"); err == nil {
				winners.Add(1)
			} else if !errors.Is(err, ErrExpired) {
				t.Error(err)
			}
		}()
	}
	wait.Wait()
	if winners.Load() != 1 {
		t.Fatal("duplicate consumption", winners.Load())
	}
}

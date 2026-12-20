package youtube_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"noraegaori/internal/youtube"
)

func newTestPool(workerCount int, checkFn func(string) (bool, bool, error)) *youtube.AvailabilityPool {
	pool := youtube.HookNewAvailabilityPool(workerCount)
	*pool.HookCheckFn() = checkFn
	*pool.HookRetryDelay() = 5 * time.Millisecond
	*pool.HookMaxRetryDelay() = 20 * time.Millisecond
	pool.HookStart()
	return pool
}

func testJobs(urls ...string) []youtube.BatchJob {
	jobs := make([]youtube.BatchJob, 0, len(urls))
	for i, url := range urls {
		jobs = append(jobs, youtube.BatchJob{URL: url, Index: i})
	}
	return jobs
}

func alwaysAvailable(string) (bool, bool, error) {
	return true, false, nil
}

func TestCheckBatchOrdersByIndex(t *testing.T) {
	urls := []string{"a", "b", "c", "d", "e"}

	pool := newTestPool(4, func(url string) (bool, bool, error) {
		if url == "a" {
			time.Sleep(40 * time.Millisecond)
		}
		return true, false, nil
	})
	defer pool.Close()

	results := pool.CheckBatch(testJobs(urls...))

	if len(results) != len(urls) {
		t.Fatalf("got %d results, want %d", len(results), len(urls))
	}
	for i, url := range urls {
		if results[i].URL != url {
			t.Errorf("index %d: got %q, want %q", i, results[i].URL, url)
		}
		if results[i].Available == false {
			t.Errorf("index %d: got unavailable, want available", i)
		}
	}
}

func TestCheckBatchKeepsRestriction(t *testing.T) {
	pool := newTestPool(1, func(string) (bool, bool, error) {
		return false, false, &youtube.VideoError{Restriction: youtube.RestrictionMembersOnly}
	})
	defer pool.Close()

	results := pool.CheckBatch(testJobs("a"))

	if len(results) != 1 {
		t.Fatalf("got %d results, want %d", len(results), 1)
	}
	if results[0].Restriction != youtube.RestrictionMembersOnly {
		t.Errorf("Restriction = %v, want %v", results[0].Restriction, youtube.RestrictionMembersOnly)
	}
}

func TestCheckBatchEmpty(t *testing.T) {
	pool := newTestPool(2, alwaysAvailable)
	defer pool.Close()

	results := pool.CheckBatch(nil)
	if len(results) != 0 {
		t.Errorf("got %d results, want 0", len(results))
	}
}

func TestRetryRecoversFromRateLimit(t *testing.T) {
	var mu sync.Mutex
	calls := 0

	pool := newTestPool(2, func(url string) (bool, bool, error) {
		mu.Lock()
		calls++
		attempt := calls
		mu.Unlock()

		if attempt < 3 {
			return false, false, fmt.Errorf("HTTP Error 429: Too Many Requests")
		}
		return true, false, nil
	})
	defer pool.Close()

	results := pool.CheckBatch(testJobs("x"))

	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if results[0].Available == false {
		t.Errorf("got %+v, want available after retries", results[0])
	}

	mu.Lock()
	defer mu.Unlock()
	if calls != 3 {
		t.Errorf("got %d attempts, want 3", calls)
	}
}

func TestRetryExhausted(t *testing.T) {
	var mu sync.Mutex
	calls := 0

	pool := newTestPool(2, func(url string) (bool, bool, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		return false, false, fmt.Errorf("connection reset by peer")
	})
	defer pool.Close()

	finished := make(chan []youtube.BatchResult, 1)
	go func() {
		finished <- pool.CheckBatch(testJobs("x"))
	}()

	select {
	case results := <-finished:
		if results[0].Available == true {
			t.Errorf("got available, want unavailable")
		}
		if results[0].Error == "" {
			t.Errorf("got empty error, want the underlying failure recorded")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CheckBatch did not return after retries were exhausted")
	}

	mu.Lock()
	defer mu.Unlock()
	if calls != *pool.HookMaxRetries()+1 {
		t.Errorf("got %d attempts, want %d", calls, *pool.HookMaxRetries()+1)
	}
}

func TestRetryDelayExponential(t *testing.T) {
	pool := youtube.HookNewAvailabilityPool(1)
	*pool.HookRetryDelay() = 1 * time.Second
	*pool.HookMaxRetryDelay() = 10 * time.Second

	want := []time.Duration{1, 2, 4, 8, 10, 10}
	for retryCount, seconds := range want {
		got := pool.HookBackoffDelay(retryCount)
		if got != seconds*time.Second {
			t.Errorf("retry %d: got %v, want %v", retryCount, got, seconds*time.Second)
		}
	}
}

func TestCloseRetriesInFlight(t *testing.T) {
	pool := youtube.HookNewAvailabilityPool(4)
	*pool.HookCheckFn() = func(string) (bool, bool, error) {
		return false, false, fmt.Errorf("HTTP Error 429: Too Many Requests")
	}
	*pool.HookRetryDelay() = 500 * time.Millisecond
	*pool.HookMaxRetryDelay() = 500 * time.Millisecond
	pool.HookStart()

	batchResults := make(chan youtube.BatchResult, 8)
	pool.HookSubmit(testJobs("a", "b", "c", "d", "e", "f", "g", "h"), batchResults)

	time.Sleep(100 * time.Millisecond)

	closed := make(chan struct{})
	go func() {
		pool.Close()
		close(closed)
	}()

	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return while retries were sleeping")
	}
}

func TestCloseIsIdempotent(t *testing.T) {
	pool := newTestPool(2, alwaysAvailable)
	pool.Close()
	pool.Close()
}

func TestCheckBatchPoolCloses(t *testing.T) {
	blocked := make(chan struct{})

	pool := newTestPool(1, func(string) (bool, bool, error) {
		<-blocked
		return true, false, nil
	})

	finished := make(chan []youtube.BatchResult, 1)
	go func() {
		finished <- pool.CheckBatch(testJobs("a", "b"))
	}()

	time.Sleep(100 * time.Millisecond)
	go pool.Close()

	select {
	case results := <-finished:
		if len(results) != 2 {
			t.Errorf("got %d result slots, want 2", len(results))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("CheckBatch blocked after the pool was closed")
	}

	close(blocked)
}

func TestCheckBatchImmediateOnce(t *testing.T) {
	pool := newTestPool(3, alwaysAvailable)
	defer pool.Close()

	jobs := testJobs("a", "b", "c", "d", "e", "f")
	seen := make(map[int]int)

	pool.CheckBatchImmediate(jobs, func(result youtube.BatchResult) {
		seen[result.Index]++
	})

	if len(seen) != len(jobs) {
		t.Fatalf("got %d distinct callbacks, want %d", len(seen), len(jobs))
	}
	for index, count := range seen {
		if count != 1 {
			t.Errorf("index %d: called %d times, want 1", index, count)
		}
	}
}

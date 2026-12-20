package youtube

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"noraegaori/internal/logger"
)

var batchIDCounter uint64

type BatchJob struct {
	URL         string
	Index       int
	RetryCount  int
	Priority    bool
	BatchID     uint64
	ResultsChan chan BatchResult
}

type BatchResult struct {
	URL         string
	Index       int
	Available   bool
	IsLive      bool
	Error       string
	Restriction Restriction
	ShouldRetry bool
	BatchID     uint64
}

type AvailabilityPool struct {
	workerCount   int
	jobs          chan BatchJob
	retryJobs     chan BatchJob
	results       chan BatchResult
	wg            sync.WaitGroup
	retryWg       sync.WaitGroup
	retryMu       sync.Mutex
	done          chan struct{}
	closeOnce     sync.Once
	maxRetries    int
	retryDelay    time.Duration
	maxRetryDelay time.Duration
	checkFn       func(string) (bool, bool, error)
}

func newAvailabilityPool(workerCount int) *AvailabilityPool {
	return &AvailabilityPool{
		workerCount:   workerCount,
		jobs:          make(chan BatchJob, workerCount*2),
		retryJobs:     make(chan BatchJob, workerCount*2),
		results:       make(chan BatchResult, workerCount*2),
		done:          make(chan struct{}),
		maxRetries:    5,
		retryDelay:    1 * time.Second,
		maxRetryDelay: 30 * time.Second,
		checkFn:       CheckAvailability,
	}
}

func (p *AvailabilityPool) start() {
	for i := 0; i < p.workerCount; i++ {
		p.wg.Add(1)
		go p.worker(i)
	}
}

func NewAvailabilityPool(workerCount int) *AvailabilityPool {
	pool := newAvailabilityPool(workerCount)
	pool.start()
	return pool
}

func (p *AvailabilityPool) nextJob() (BatchJob, bool) {
	select {
	case <-p.done:
		return BatchJob{}, false
	case job := <-p.retryJobs:
		return job, true
	default:
	}

	select {
	case <-p.done:
		return BatchJob{}, false
	case job := <-p.retryJobs:
		return job, true
	case job := <-p.jobs:
		return job, true
	}
}

func (p *AvailabilityPool) worker(id int) {
	defer p.wg.Done()

	scope := logger.Scopef("Worker %d", id)

	for {
		job, ok := p.nextJob()
		if ok == false {
			return
		}

		scope.Debugf("Checking availability: %s (index: %d, retry: %d, batch: %d)",
			job.URL, job.Index, job.RetryCount, job.BatchID)

		available, isLive, err := p.checkFn(job.URL)

		result := BatchResult{
			URL:         job.URL,
			Index:       job.Index,
			Available:   available,
			IsLive:      isLive,
			ShouldRetry: false,
			BatchID:     job.BatchID,
		}
		var videoErr *VideoError
		if errors.As(err, &videoErr) == true {
			result.Restriction = videoErr.Restriction
		}

		if err != nil && p.retryIfNeeded(scope, &job, err, &result) == true {
			continue
		}

		if p.deliver(&job, &result) == false {
			return
		}
	}
}

func (p *AvailabilityPool) retryIfNeeded(scope *logger.Scoped, job *BatchJob, err error, result *BatchResult) bool {
	result.Error = err.Error()

	shouldRetry := false
	if strings.Contains(err.Error(), "429") == true ||
		strings.Contains(err.Error(), "Too Many Requests") == true ||
		strings.Contains(err.Error(), "rate limit") == true {
		shouldRetry = true
		scope.Warnf("Rate limit detected for: %s (retry: %d/%d)",
			job.URL, job.RetryCount, p.maxRetries)
	} else if strings.Contains(err.Error(), "timeout") == true ||
		strings.Contains(err.Error(), "connection") == true {
		shouldRetry = true
		scope.Warnf("Network error for: %s (retry: %d/%d)",
			job.URL, job.RetryCount, p.maxRetries)
	}

	if shouldRetry == true && job.RetryCount < p.maxRetries {
		result.ShouldRetry = true

		delay := p.backoffDelay(job.RetryCount)

		scope.Debugf("Scheduling retry for %s in %v (attempt %d/%d)",
			job.URL, delay, job.RetryCount+1, p.maxRetries)

		p.scheduleRetry(&BatchJob{
			URL:         job.URL,
			Index:       job.Index,
			RetryCount:  job.RetryCount + 1,
			Priority:    true,
			BatchID:     job.BatchID,
			ResultsChan: job.ResultsChan,
		}, delay)

		return true
	} else if job.RetryCount >= p.maxRetries {
		scope.Errorf("Max retries exceeded for: %s", job.URL)
	}
	return false
}

func (p *AvailabilityPool) deliver(job *BatchJob, result *BatchResult) bool {
	target := p.results
	if job.ResultsChan != nil {
		target = job.ResultsChan
	}

	select {
	case target <- *result:
		return true
	case <-p.done:
		return false
	}
}

func (p *AvailabilityPool) backoffDelay(retryCount int) time.Duration {
	return retryDelay(retryCount, p.retryDelay, p.maxRetryDelay)
}

func (p *AvailabilityPool) scheduleRetry(job *BatchJob, delay time.Duration) {
	p.retryMu.Lock()
	select {
	case <-p.done:
		p.retryMu.Unlock()
		return
	default:
	}
	p.retryWg.Add(1)
	p.retryMu.Unlock()

	go p.awaitRetry(job, delay)
}

func (p *AvailabilityPool) awaitRetry(job *BatchJob, delay time.Duration) {
	defer p.retryWg.Done()

	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-p.done:
		return
	case <-timer.C:
	}

	select {
	case <-p.done:
	case p.retryJobs <- *job:
	}
}

func (p *AvailabilityPool) submit(jobs []BatchJob, batchResults chan BatchResult) int {
	batchID := atomic.AddUint64(&batchIDCounter, 1)

	submitted := 0
	for i := range jobs {
		jobs[i].BatchID = batchID
		jobs[i].ResultsChan = batchResults

		select {
		case p.jobs <- jobs[i]:
			submitted++
		case <-p.done:
			return submitted
		}
	}

	return submitted
}

func (p *AvailabilityPool) CheckBatch(jobs []BatchJob) []BatchResult {
	if len(jobs) == 0 {
		return []BatchResult{}
	}

	batchResults := make(chan BatchResult, len(jobs))
	submitted := p.submit(jobs, batchResults)

	sortedResults := make([]BatchResult, len(jobs))
	for i := 0; i < submitted; i++ {
		select {
		case result := <-batchResults:
			if result.Index >= 0 && result.Index < len(sortedResults) {
				sortedResults[result.Index] = result
			}
		case <-p.done:
			return sortedResults
		}
	}

	return sortedResults
}

func (p *AvailabilityPool) CheckBatchImmediate(jobs []BatchJob, callback func(BatchResult)) {
	if len(jobs) == 0 {
		return
	}

	batchResults := make(chan BatchResult, len(jobs))
	submitted := p.submit(jobs, batchResults)

	for i := 0; i < submitted; i++ {
		select {
		case result := <-batchResults:
			callback(result)
		case <-p.done:
			return
		}
	}
}

func (p *AvailabilityPool) Close() {
	p.closeOnce.Do(func() {
		p.retryMu.Lock()
		close(p.done)
		p.retryMu.Unlock()

		p.retryWg.Wait()
		p.wg.Wait()
		logger.Infof("Shut down successfully")
	})
}

var (
	globalPool   *AvailabilityPool
	globalPoolMu sync.Mutex
)

func GetAvailabilityPool() *AvailabilityPool {
	globalPoolMu.Lock()
	defer globalPoolMu.Unlock()

	if globalPool == nil {

		globalPool = NewAvailabilityPool(10)
		logger.Debugf("Created global worker pool with 10 workers")
	}

	return globalPool
}

func ClosePool() {
	globalPoolMu.Lock()
	pool := globalPool
	globalPool = nil
	globalPoolMu.Unlock()

	if pool != nil {
		pool.Close()
	} else {
		logger.Debug("No global worker pool to close")
	}
}

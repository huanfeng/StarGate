package httpapi

import (
	"context"
	"sync"
	"time"
)

// Job is a long-running background task (node tests, downloads) whose
// progress the UI polls.
type Job struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Running  bool   `json:"running"`
	Done     int    `json:"done"`
	Total    int    `json:"total"`
	Bytes    int64  `json:"bytes,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Stage    string `json:"stage,omitempty"`
	Msg      string `json:"message,omitempty"`
	Err      string `json:"error,omitempty"`
	Started  int64  `json:"started"`
	Finished int64  `json:"finished,omitempty"`

	cancel context.CancelFunc
}

type jobs struct {
	mu sync.Mutex
	m  map[string]*Job
}

// start runs fn in the background unless a job with the same key is running.
// fn returns a final message or an error.
func (j *jobs) start(key, label string, total int, timeout time.Duration, fn func(ctx context.Context, p *progress) (string, error)) (Job, error) {
	j.mu.Lock()
	if j.m == nil {
		j.m = map[string]*Job{}
	}
	if cur := j.m[key]; cur != nil && cur.Running {
		c := *cur
		j.mu.Unlock()
		return c, conflict("「" + cur.Label + "」正在进行中")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	job := &Job{Key: key, Label: label, Running: true, Total: total, Started: time.Now().Unix(), cancel: cancel}
	j.m[key] = job
	snap := *job
	j.mu.Unlock()
	go func() {
		defer cancel()
		msg, err := fn(ctx, &progress{j: j, job: job})
		j.mu.Lock()
		defer j.mu.Unlock()
		job.Running, job.Finished, job.Msg = false, time.Now().Unix(), msg
		if err != nil {
			job.Err = err.Error()
			if ctx.Err() == context.Canceled {
				job.Err = "已取消"
			}
		}
	}()
	return snap, nil
}

func (j *jobs) get(key string) *Job {
	j.mu.Lock()
	defer j.mu.Unlock()
	if x := j.m[key]; x != nil {
		c := *x
		return &c
	}
	return nil
}

func (j *jobs) cancel(key string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if x := j.m[key]; x != nil && x.Running {
		x.cancel()
		return true
	}
	return false
}

// progress lets a job report its state.
type progress struct {
	j   *jobs
	job *Job
}

func (p *progress) set(fn func(*Job)) {
	p.j.mu.Lock()
	fn(p.job)
	p.j.mu.Unlock()
}

func (p *progress) step()             { p.set(func(j *Job) { j.Done++ }) }
func (p *progress) stage(s string)    { p.set(func(j *Job) { j.Stage, j.Bytes, j.Size = s, 0, 0 }) }
func (p *progress) bytes(n, of int64) { p.set(func(j *Job) { j.Bytes, j.Size = n, of }) }

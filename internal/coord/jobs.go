package coord

// The record of a spawned analysis: what it is, what it cost, and reading it
// back. Starting one is in analyse.go.

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/tripledownab/deck/internal/agent"
)

// JobState is how far a spawned analysis has got.
type JobState int

const (
	JobRunning JobState = iota
	JobDone
	JobFailed
)

func (s JobState) String() string {
	switch s {
	case JobDone:
		return "done"
	case JobFailed:
		return "failed"
	default:
		return "running"
	}
}

// maxJobs bounds a session's analyses, the way maxInbox bounds its mail and
// maxNotes bounds the log. Each record holds a full review, so a session that
// keeps asking would otherwise grow without limit. Dropping the oldest is
// safe: Spend is a running total kept separately, so a discarded record costs
// the reader an old answer, never the bill.
const maxJobs = 50

// Job is one spawned analysis and what it cost.
type Job struct {
	ID      string
	From    string // session id that asked
	Subject string // session name analysed
	State   JobState
	Started time.Time

	// Elapsed is how long the caller has waited while running, and what the
	// turn itself took once finished. One field, because a reader wants "how
	// long" in both cases and two clocks for one quantity invite a silent
	// change of meaning.
	Elapsed time.Duration

	Answer string
	Cost   float64
	Tokens agent.Tokens
	Err    string

	// Unpriced means the reviewer's CLI reports no cost, so Cost says nothing.
	Unpriced bool

	// seq is the number the ID was made from, and orders a session's jobs for
	// trimJobs. Started cannot: two jobs started back to back can read the
	// same clock value.
	seq int
}

// Analysis returns a job the caller started. Jobs are private to the session
// that asked: a review is work someone paid for, and the answer is theirs.
func (c *Coordinator) Analysis(sessionID, jobID string) (*Job, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	job, ok := c.jobs[jobID]
	if !ok || job.From != sessionID {
		return nil, fmt.Errorf("no analysis %q started by this session", jobID)
	}
	copied := *job
	// Elapsed is written when a run finishes, so a job still in flight would
	// otherwise report zero — the one case where the caller most wants to know
	// how long it has been waiting.
	if copied.State == JobRunning {
		copied.Elapsed = time.Since(copied.Started)
	}
	return &copied, nil
}

// Spend is what a session's spawned analyses have cost it so far.
//
// Per session rather than per project, and never written to disk. A per-run
// figure alone is hard to read — the same short turn measured at $0.012 and
// $0.237 depending on whether its context was read from cache or written to
// it — so the running total is what makes a pattern visible.
func (c *Coordinator) Spend(sessionID string) float64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.spend[sessionID]
}

// trimJobs drops a session's oldest analyses past maxJobs. Caller holds the
// lock.
func (c *Coordinator) trimJobs(sessionID string) {
	mine := make([]*Job, 0, len(c.jobs))
	for _, j := range c.jobs {
		if j.From == sessionID {
			mine = append(mine, j)
		}
	}
	if len(mine) <= maxJobs {
		return
	}
	sort.Slice(mine, func(i, j int) bool { return mine[i].seq < mine[j].seq })
	for _, j := range mine[:len(mine)-maxJobs] {
		delete(c.jobs, j.ID)
	}
}

// jobSeq numbers analyses. Sequential rather than random: an agent reads an id
// back to us, and a short one it can retype is worth more than an unguessable
// one for something scoped to a single session anyway. The number also orders
// a session's jobs (Job.seq).
var jobSeq struct {
	sync.Mutex
	n int
}

func newJobID() (id string, seq int) {
	jobSeq.Lock()
	defer jobSeq.Unlock()
	jobSeq.n++
	return fmt.Sprintf("a%d", jobSeq.n), jobSeq.n
}

// Badge is what the sidebar needs to draw a session's analyses.
//
// Figures rather than the records themselves: the sidebar has room for a glyph
// and a number or two, and returning fifty full reviews so the caller can count
// them would hand a renderer the whole answer text on every frame.
type Badge struct {
	// Running is how many analyses are in flight, and Output the tokens they
	// have produced between them. Output is the only figure that moves during a
	// run — a turn's input and cache counts are final at its first event, and
	// its cost is not reported until its last.
	Running int
	Output  int

	// Spent is the session's running total, which only completed runs add to.
	Spent float64

	// Unpriced is the output of completed runs whose CLI reports no cost, so
	// that they do not vanish from the badge as though they were free.
	Unpriced int
}

// Analyses is a session's badge.
func (c *Coordinator) Analyses(sessionID string) Badge {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := Badge{Spent: c.spend[sessionID], Unpriced: c.unpriced[sessionID]}
	for _, j := range c.jobs {
		if j.From == sessionID && j.State == JobRunning {
			b.Running++
			b.Output += j.Tokens.Output
		}
	}
	return b
}

package coord

// Starting a spawned analysis: what the reviewer is told, and how its run is
// bounded. The record it produces is in jobs.go.
//
// The caller does not wait. A review of a real diff outlasts the tool timeout
// of whatever asked for it, and that timeout belongs to the calling agent
// rather than to us, so a synchronous answer would be spent money nobody
// receives. Analyse returns a handle and Analysis collects it later.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/tripledownab/deck/internal/agent"
)

// jobTimeout bounds a spawned run. Long enough for a review of a substantial
// diff, short enough that a wedged process is not still billing an hour later.
const jobTimeout = 10 * time.Minute

// reviewPrompt is what the spawned agent is given. It receives the diff in the
// prompt and no tools at all, so everything it needs to answer has to be here.
const reviewPrompt = `You are reviewing work done by another agent.
You cannot run anything or read any file: the change is reproduced in full below.

Session: %s — %s%s
Measured from: %s

Files changed:
%s

Patch:
%s

%s`

// defaultQuestion is used when the caller asks for a review without saying
// what it wants to know.
const defaultQuestion = "What is wrong, risky or incomplete in this change? " +
	"Be specific and cite the lines you mean. If it looks sound, say so briefly."

// Analyse spawns an agent to review a sibling's work and returns immediately
// with a handle.
//
// The reviewer is handed the diff and given no coordination tools: it has
// nothing to ask anyone, so wiring it to this server would be surface with no
// caller. It runs in a mode that answers a question but cannot act, so a review
// cannot become an edit.
func (c *Coordinator) Analyse(sessionID, target, question string) (*Job, error) {
	found, w, elsewhere, err := c.workOf(sessionID, target)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(question) == "" {
		question = defaultQuestion
	}
	// The reviewer runs in the target's own directory, so for a connected
	// session that is a different repository from the one the caller is in.
	// Saying so is not decoration: without it the reviewer reads the change as
	// belonging to whatever project it happens to have been asked about.
	var from string
	if elsewhere {
		from = "\nProject: " + found.Project
	}
	prompt := fmt.Sprintf(reviewPrompt,
		found.Name, found.Title, from, w.Base, w.Stat, w.Patch, question)

	id, seq := newJobID()
	job := &Job{
		ID: id, From: sessionID, Subject: found.Name,
		State: JobRunning, Started: time.Now(), seq: seq,
	}
	c.mu.Lock()
	c.jobs[job.ID] = job
	c.trimJobs(sessionID)
	dir, review := found.Dir, c.spawn
	if review == nil {
		review = reviewerFor(c.sessions[sessionID].Agent)
	}
	c.mu.Unlock()

	go c.runAnalysis(job, review, dir, prompt)

	// A copy, not the live record. The mutex guards the coordinator's own
	// access to a job, not the caller's: handing back the pointer lets the
	// caller read fields the spawned goroutine is still writing.
	c.mu.Lock()
	copied := *job
	c.mu.Unlock()
	return &copied, nil
}

// reviewerFor is who reviews for a session: the CLI the session itself runs, so
// a person who has only codex can still have work reviewed. Everything that is
// not codex gets claude, which is also what cathode runs by default.
func reviewerFor(program string) Reviewer {
	if filepath.Base(program) == "codex" {
		return func(ctx context.Context, _, prompt string, _ func(agent.Tokens)) (agent.HeadlessRun, error) {
			return agent.RunCodexReview(ctx, prompt)
		}
	}
	return func(ctx context.Context, dir, prompt string, onUsage func(agent.Tokens)) (agent.HeadlessRun, error) {
		return agent.RunClaude(ctx, dir, prompt, onUsage, "--permission-mode", "plan")
	}
}

// runAnalysis performs the spawned turn and records what it cost.
//
// A turn that ran and refused is a result carrying its own cost, so the total
// counts it. An error here means the opposite: no envelope came back, so there
// is no accounting to add and the job records why rather than inventing a
// figure.
func (c *Coordinator) runAnalysis(job *Job, review Reviewer, dir, prompt string) {
	// Derived from the coordinator's life, so Close stops this run. The
	// timeout then bounds a run within that lifetime rather than standing in
	// for one.
	ctx, cancel := context.WithTimeout(c.life, jobTimeout)
	defer cancel()

	// Tokens land on the job as they accumulate, so a caller polling Analysis
	// sees the run using context rather than only a spinner. Cost is not here:
	// the CLI reports it once, in the result, so a job in flight can say what
	// it is using and not what it will cost.
	run, err := review(ctx, dir, prompt, func(t agent.Tokens) {
		c.mu.Lock()
		job.Tokens = t
		c.mu.Unlock()
	})

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		// No envelope came back, so the CLI reported no duration either; our
		// own measurement is all there is.
		job.Elapsed = time.Since(job.Started)
		job.State, job.Err = JobFailed, err.Error()
		return
	}
	job.Elapsed = run.Took
	job.Cost, job.Tokens, job.Unpriced = run.CostUSD, run.Tokens, run.Unpriced
	c.spend[job.From] += run.CostUSD
	if run.Unpriced {
		c.unpriced[job.From] += run.Tokens.Output
	}
	if run.Failed() {
		job.State, job.Err = JobFailed, run.Failure
		return
	}
	job.State, job.Answer = JobDone, run.Text
}

# Architecture

How Deck is put together, and why the parts that look strange are the way they
are. Most of it was learned by getting it wrong once, so each section states
the trap as well as the rule. `README.md` is the user-facing guide.

## This tree is public

Everything committed here is read by strangers: code, comments, these docs,
test fixtures and commit messages. A push cannot be recalled. An object stays
fetchable by its hash after a force-push, and a clone or a fork keeps it
whatever the branch later says, so the only reliable moment to catch something
is before it is pushed.

Write for a reader who knows nothing about any other project. That rules out
other repositories' names, local paths, and commercial or organisational
reasoning. It also rules out describing an unfixed weakness, which is the worst
of the set: a comment saying where the validation is missing is a map to it,
and that holds when the code is your own. State the rule without the hole, and
put the hole somewhere private.

**Test fixtures are the usual leak, not the obvious secrets.** A test needs
names, so give it invented ones chosen to preserve the property under test —
if the assertion is about column width, keep the lengths. A list borrowed
from the machine you wrote it on publishes every name on that machine. The
same rule covers `assets/`: the screenshots are taken against the throwaway
workspace `make demo` builds, because a capture of a real store shows the
name of every project in it.

## Overview

Deck is a Bubble Tea TUI that manages projects and sessions and hosts one
agent process per session inside a pseudo-terminal. It speaks **no agent
protocol**. It allocates a PTY, starts the configured command in the session's
directory, feeds the bytes to a terminal emulator, and paints that emulator's
screen into a pane. The agent keeps its own UI; Deck owns only the frame.

That split is why the agent is a **choice, not a build-time decision**:
`claude`, `cathode`, `codex`, `gemini`, or anything else that talks to a
terminal works unchanged.

Each session records the program it starts (`store.Session.Agent`). The
new-session form picks it, and the session's edit form and the list `↵` opens on
an exited agent change it. It is read when the agent starts, never from the
model's default, which is what keeps one session's program independent of the
next form's choice. What is in the pane is labelled from the runner
(`Runner.Command`), not from the record: a switch made while an agent runs waits
for the next start, and until then the record names the next program and the
runner names the current one. `settings.Agent` remembers the last choice as the
default for the next form; `-agent` overrides it for one run and is the way to
name a program the form does not list. A session recorded before the field
existed is filled in once by `store.Load`, so no reader has to guess.

The list in `ui.agentChoices` is a menu, not a capability boundary. What
differs between entries is how much Deck can say: only claude and codex report
turn status through hooks, so everything else shows the activity heuristic, and
only claude, cathode and codex are wired to the coordination server
(`ui.coordArgs`), so everything else cannot see its siblings.

```
main.go            flags, state load, cwd registration, teardown after Run
internal/naming    scheming-hawk-jhgk names, branch names, slugs
internal/gitx      repo root, branch, ignore rules, worktree add and remove
internal/termquery answers terminal queries for harnesses with no terminal
internal/store     projects + sessions, atomic JSON persistence:
                     store.go      the document, load and save
                     paths.go      every path under the state dir
                     query.go      reading and mutating the document
                     settings.go   persisted preferences
internal/agent     PTY + vt emulator per session  <- the subtle package
                     agent.go      Runner, Start, Stop
                     pty.go        the two pumps, writes, resize, teardown
                     render.go     the cell walk
                     mouse.go      the agent's mouse modes, and the wheel
                     status.go     working / idle / exited, and how quiet
                     env.go        what a hosted agent must not inherit
                     headless.go   one turn with no pane, and what it cost
internal/coord     cross-session coordination, exposed to agents over MCP:
                     coord.go      types + session lifecycle
                     claims.go     soft locks and who holds what
                     messages.go   the inter-agent mailbox
                     delivery.go   handing mail over through hook replies
                     notes.go      the shared log and its compaction
                     status.go     turn state reported by hooks
                     mcp.go        the listener and the hook endpoint
                     rpc.go        JSON-RPC envelopes and framing
                     tools.go      the tool schemas; dispatch.go answers a call
                     work.go       reading a sibling's changes
                     analyse.go    starting a spawned review; jobs.go records it
                     results.go    tool results and the unread-mail hint
internal/ui        the Bubble Tea program, split by job:
                     model.go      the model and its builders
                     app.go        Update, View — the shell
                     input.go      who receives a keystroke
                     mouse.go      where a click or a wheel notch lands;
                                   hittest.go records what each cell stands for,
                                   dashmouse.go acts on the dashboard
                     keyroutes.go  where a key goes once modals decline it
                     keys.go       the binding table; ptykeys.go encodes to bytes
                     selection.go  the sidebar's cursor
                     dashcursor.go the dashboard's cursor
                     window.go     which lines of a list a column shows
                     actions.go    forms; sessions.go and projects.go do the work
                     closing.go    ending a session: close keeps the worktree,
                                   delete removes it and the branch
                     quitting.go   leaving Deck: quit stops every agent,
                                   detaching tmux keeps them running
                     projectfiles.go  what a worktree does not get from git
                     runner.go     agent lifecycle; agentargs.go builds its argv
                     dashboard.go  + projectlist.go / projectdetail.go / help.go
                     session.go    + chrome.go / sidebar.go / card.go /
                                   status.go / pane.go
                     form.go       the modal widget; formsession.go and
                                   formproject.go build the forms,
                                   formfields.go the pieces, forminput.go keys
                     browser.go    the directory explorer; dirlist.go lists it
                     picker.go     the list modal; pickerctl.go opens and drives it
                     theme.go      + palette.go / styles.go
internal/gittest   throwaway git repositories for tests, in one place because
                   four packages had grown their own and they had drifted
probe/             debug harness: renders frames without a human present
```

`gitx` holds only what something calls. It briefly carried `IsDirty`,
`AheadBehind`, `HeadSubject`, `RemoveWorktree` and `DeleteBranch` because a git
wrapper "should" have them; all five had tests and no caller, which is how dead
code passes review. If a feature needs one, add it back with the feature.

`RemoveWorktree` and `DeleteBranch` came back that way, with the `x` modal that
calls them. The other three are still absent, and having a test is still not
having a caller.

### Relationship to cathode

`cathode` (https://github.com/tripledownab/cathode) is a single-session
harness for the same CLI. It drives `claude` over
bidirectional **stream-json** (`claude -p --input-format stream-json
--output-format stream-json --verbose`) and renders the transcript itself,
which is what gives it exact turn status, inline diffs, and the approvals pane.

Deck deliberately does not do that. A multi-session manager that also owned
the protocol would have to re-implement all of cathode inside itself. Instead
cathode is *one of the agents Deck can host* (`deck -agent cathode`).

Exact per-session status does **not** require copying that channel. Claude Code
hooks give real turn boundaries in an interactive session
(`coord.HooksConfigJSON`). An earlier version of this paragraph said a
stream-json side channel was the answer; it is the expensive one.

Which events, though, is the whole problem. One turn-end event is a trap: a
turn boundary is not always a single event, and some transitions are visible
only through a later event rather than one of their own, so too small a set
reports states that never clear. Check the current event table in Claude Code's
own hooks documentation before changing the set — it is more current than any
summary here.

`codex` posts to the same endpoint (`coord.CodexHookArgs`). It has no http hook,
so each one is a `curl` command, and it runs none the user has not reviewed. It
remembers the review by a hash of the hook, so the command never varies and the
session's address travels in the environment (`agent.Config.Env`). Do not pass
`--dangerously-bypass-hook-trust` to skip the question: that flag also runs the
hooks a repository brings with it. `codex` reports nothing before its first
prompt and may animate its pane until then, so `ui.start` reports it idle. With
the hooks refused, that report is never replaced.
It has `Interrupt`, which claude does not, and nothing like `StopFailure`: a
turn that dies on an API error is cleared by the silent pane, below.

Two codex states are approximate. `PermissionRequest` comes before codex's own
approval reviewer, so a session set to use it can read "Needs you" while nobody
is asked. And no hook is registered for a question codex asks in plan mode, so
that reads as working.

**Not every turn-end is observable**, so one case cannot be fixed by
registering the right hook. `ui.staleWorkingReport` is the answer: a pane
silent for ten seconds overrides a "working" report, because only "working"
needs a later event to clear it. Do not tighten that towards
`agent.activityWindow` — it is a staleness bound on the report, not a second
opinion on the heuristic, and a short one would reinstate the guessing the
hooks were added to remove.

Verifying any of this needs an interactive session, not `-p`: a `-p` run raises
no permission dialog and has no keyboard to interrupt. `live_claude_test.go`
drives the real thing under a PTY, and encodes two traps — a fresh directory
raises a trust dialog that swallows the first thing typed, and writing
`text\r` in one go is read as a paste and never submits.

### What a hosted agent must not inherit (`agent.dropFromEnv`)

`agent.ScrubbedEnv` is the one place that decides the environment a spawned
agent runs with. Three variables are removed and each has its own reason.

`ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` are the billing constraint,
carried over from cathode: `claude` treats either as a bearer token, so one
present makes it silently bill the API instead of the logged-in plan. Do not
remove this to fix an auth problem; that is a deliberate design change.

`CLAUDE_CODE_CHILD_SESSION` is set inside a running Claude Code session and
marks its children as subsessions, which **turns transcript saving off**.
Deck is a plausible thing to launch from inside such a session, and every
agent it then hosted wrote no transcript — so `dirHasHistory` found nothing,
`--continue` never applied, and reopening an isolated session started fresh
without saying so. The sessions Deck hosts are top-level ones.

Match the whole variable name. This was a substring test against the dropped
names concatenated together, which silently ate any variable whose name was a
tail of one of them: a plain `TOKEN` or `KEY` never reached the agent.

Pinned by `TestScrubbedEnvDropsWhatAnAgentMustNotInherit`, which asserts both
halves — what goes and what stays.

### The reply pump is mandatory (`internal/agent`)

A terminal is bidirectional. Programs ask it questions — cursor position (DSR),
device attributes (DA), background colour (OSC 11) — and **block on the
answer**. `vt` queues its replies on an `io.Pipe`, and an `io.Pipe` write blocks
until something reads it. That write happens inside the parser, under the
emulator lock.

So `Runner.respond` is not a nicety: without it the first query an agent sends
deadlocks the session outright, holding the lock that every `Render` needs. It
also fixes a slow path — `termenv` waits **five seconds** for an OSC 11 reply
before falling back to `$COLORFGBG`, so an unanswered query costs that long
before any lipgloss-based agent draws its first frame.

`respond` keeps draining after the PTY closes rather than returning, for the
same reason: a pump that stopped reading would block the parser mid-write.

Anything that runs a terminal program under an emulator needs both halves of
this loop. Tests that drive `deck` itself (`smoke_test.go`, `probe/`) answer
these queries too — that is what `answerQueries` is for.

### Two locks in `internal/agent`, for two different hazards

`termMu` guards the emulator's cell buffer; `ptyMu` guards the raw file
descriptor. They are not interchangeable and both are load-bearing.

**`ptyMu`.** `os.File` is safe for concurrent `Read`, `Write` and `Close`, but
`Fd()` is not — it reads the descriptor while `Close` destroys it. `pty.Setsize`
needs `Fd`, and `pump` closes the PTY the instant the child exits, so a resize
landing on an agent that just quit races the teardown and the ioctl can end up
aimed at a recycled descriptor. On a 50ms UI tick that collision is routine.
Every close goes through `closePTY`, which is idempotent and sets `ptyGone`;
`Resize` skips the ioctl once it is set.

### SafeEmulator's mutex is not sufficient (`agent.termMu`)

`SafeEmulator.CellAt` takes the emulator lock, returns a `*uv.Cell` **pointing
into the live buffer**, and releases the lock. Reading `Content` and `Style`
off that pointer therefore happens unlocked, while the parser goroutine may be
writing the same cell — a data race that shows up as a garbled pane, not a
crash, so it will not announce itself.

`Runner.termMu` serialises everything that touches the cell buffer: `pump`'s
`Write`, the whole of `Render`'s cell walk, `Resize`, `Size`, and `release`.
Nesting is safe because every path takes `termMu` before the emulator's own
lock, never the reverse.

Any new method that walks cells must hold `termMu` for the whole walk, not just
the `CellAt` call. The detector only catches this intermittently — it took ten
runs to reproduce — so `make race` on a loop is the check, not a single pass.

### Emulator teardown is not Close (`agent.release`)

`Emulator.Close` writes the emulator's `closed` flag, and unlike every other
mutating method it is promoted straight from the embedded `Emulator` rather
than wrapped by `SafeEmulator`'s mutex. Calling it while the parser runs is a
data race the detector catches.

So `release` shrinks the screen and drops the scrollback instead. The cost is
one parked goroutine per stopped session; the scrollback was the actual weight.
Revisit if `SafeEmulator` grows a guarded `Close`.

### KeySpace is not 32 (`ui.ptySequences`)

Bubble Tea numbers the control keys by byte value — `KeyCtrlA` is 1, `KeyTab`
9, `KeyEnter` 13, `KeyBackspace` 127 — so `keyToBytes` ends with a fallback
that emits `byte(k.Type)` for the 0..127 range. **`KeySpace` is not in that
range.** It sits in the negative "Other keys" block next to the arrows, so the
fallback never saw it and every space typed into an agent was dropped:
`echo hello world` arrived as `echohelloworld`.

Nothing caught it for a while because forms use `bubbles/textinput`, which
handles `KeySpace` itself — so a form that accepted spaces proved nothing about
the PTY path. `TestEveryTypableKeyEncodes` now asserts that no key a user can
press encodes to nothing, and `smoke_test.go` types a spaced command into a
live agent. Extend the first when adding a binding; never infer a key's numeric
value from its name.

### Never dispatch on `msg.String()` where text is typed

Bubble Tea batches the runes of one read into a single `KeyRunes` message whose
`String()` is the typed text. So the word "up" is indistinguishable from the up
arrow. This bit twice:

1. Our own form dispatch — fixed by switching on `msg.Type`.
2. **`bubbles/textinput` itself**, which matches its `PrevSuggestion` binding
   with `key.Matches`. Typing a title containing "up" made the whole batch
   disappear. `form.typeInto` fixes the class by feeding text fields one rune
   at a time: a one-rune message stringifies to that character, and no binding
   is a bare printable character.

`TestFormKeepsWordsThatNameKeys` covers "up", "down", "end", "delete", "home",
"tab", and "space". Add to it rather than disabling individual bindings.

### Agent coordination (`internal/coord`)

Sessions are isolated by construction — separate worktrees, separate claude
transcripts — so two agents will happily refactor the same interface in
parallel and find out at merge time. `internal/coord` is the one channel
through that isolation: an in-process MCP server exposing `sessions`, `claim`,
`release`, `note`, `notes`, `message`, `inbox`, `work`, `analyse` and
`analysis`.

It is modelled on cathode's `approvals.go` (hand-rolled JSON-RPC over
Streamable HTTP, honouring the client's `Accept` header for SSE framing) with
two differences:

- **One listener for every session.** The session id is the last path segment
  of the URL, so a call identifies its caller by the config it was handed. An
  agent cannot present itself as another session without being given that URL.
- **No TUI round-trip.** Cathode's approve tool blocks on the update loop.
  These tools answer from shared state under a mutex, so there is no path
  where an HTTP handler waits on Bubble Tea.

Three rules the design rests on:

1. **Claims are normalised to repo-relative** (`relativeTo`). Each session
   works in its own worktree, so the same file has a different absolute path
   in each. Compare absolutes and two agents editing one file never collide —
   the whole mechanism becomes decorative. `TestClaimsCollideAcrossWorktrees`
   pins it.
2. **Claims live in memory and die with the session.** A claim held by a
   process that has exited is worse than no claim, because the next agent
   believes someone is working there. The deliberate paths call
   `releaseCoord`, but an agent can also leave on its own — `/exit`, a crash,
   a kill — and nothing calls back into the UI when it does. `sweepExited`,
   polled from the frame tick, reconciles `coord.Registered()` against the
   live runners and is what actually closes that hole. This shipped broken
   once: unregistering was wired only to the two deliberate paths, so a
   self-exited agent held its claims forever.

   The lesson generalises. `coord.TestUnregisterReleasesClaims` passed the
   whole time, because it calls `Unregister` directly — it proves the
   coordinator releases *when told*, not that anything tells it. A test for a
   mechanism is not a test for its wiring; `ui.TestSweepReleasesSelfExitedSession`
   drives `Update` for exactly that reason.
3. **Notes are append-only, capped on read, and trimmed on disk.** Several
   agents write concurrently, so a read-modify-write would silently drop
   entries. `maxNotes` bounds what a reader gets (an uncapped log is re-read
   and re-billed by every agent that asks); `compactAbove`/`keepNotes` bound
   the file, because append-only with no trimming grows for the life of the
   project. `AppendNote` holds the mutex across the write *and* the
   compaction — that is what stops the rewrite losing a line that landed
   between counting and renaming.
4. **Messages are a mailbox, not a keystroke injection.** Deck can write
   into any session's PTY, and using that for delivery is tempting and wrong:
   it corrupts the input of an agent mid-turn, and submitting on its behalf
   puts one agent's text into another's prompt as if a person had typed it.

   A `claude` session is handed its mail through the hooks Deck already
   registers for status (`deliver`). `UserPromptSubmit`, `PostToolBatch` and
   `Stop` each answer with the waiting messages as `additionalContext`, plus
   a `systemMessage` naming the senders. Neither field is a decision, so the
   reply cannot erase a prompt or stop a tool loop. On `Stop` the context does
   continue the turn, so the agent acts on mail that arrived while it worked,
   and the state stays Working. `TestLiveClaudeReadsMailWithoutAsking` is the
   only test that proves claude accepts the reply.

   A `codex` session is told that mail waits and is never handed it
   (`announce`). codex gives hook context the role of its developer, and `Stop`
   continues a turn only through a block, whose reason arrives as a prompt from
   the user. Another agent's text is owed neither, so a notice holds a count and
   no message or sender, and the agent reads them with `inbox`. Leaving the mail
   in the box also means none is lost to `/review`, which runs the session's
   hooks in a conversation of its own without saying so.

   This gives up something the pull design had. The agent no longer chooses
   to read another agent's text: it arrives in context, and the context
   itself shows in no chat line. The `systemMessage` is what keeps the person
   watching the pane informed. The text is framed as where it came from
   rather than as an instruction, because Claude Code's hook docs warn that
   text styled as a system command can trip the model's prompt-injection
   defences. The messages go out as JSON, as `inbox` returns them, so a
   message body cannot pass itself off as a second message from someone else.

   Mail is held back rather than risked in three cases, and stays in the box
   for the next event or for `inbox`. Inside a subagent, where hooks also
   fire with `agent_id` set, because the subagent may never pass it on. On a
   `Stop` already continuing from a stop hook, because Claude Code ends a
   turn after eight continuations in a row whatever the hook replies. And
   past `mailBudget`, because context over Claude Code's 10,000-character cap
   becomes a file the agent is not asked to read.

   Gaps remain. An idle session fires no hook, so it reads its mail when its
   next turn starts. Any agent but `claude` and `codex` collects with `inbox`.
   Both are covered by the unread count on every other tool result (`withHint`) and
   `✉ n` in the sidebar. A reply lost on the way is not covered: the mail was
   taken from the box before the reply was written, and nothing confirms
   claude read it.

Wiring the agent is where Deck knows most about the program it hosts
(`ui.coordArgs`): `claude` takes `--mcp-config`, `cathode` forwards a
second config with `-mcp`, and `codex` takes the server's URL and its hooks as
`-c` overrides, so Deck never writes to the user's own `config.toml`. The URL
adds to a server of the same name rather than replacing it, so codex refuses to
start if that file defines a `deck` server that runs a command. Any other agent
gets nothing.

Resuming differs the same way (`ui.resumeArgs`): `claude --continue`, and
`codex resume` with a conversation's id. Both choose by directory, so only an
isolated session resumes, and each agent's own records say whether there is
anything to resume. The id and not `--last`, because that also considers
conversations other programs held through codex. `claude` has a transcript folder per directory. `codex`
files transcripts by day and names the directory inside each, so
`codexConversation` reads them, newest first and no older than the session. The
pane asks on every frame, so each file is opened once and its origin kept
(`codexOrigins`).
The `TestLiveCodex` tests prove wiring, resume, status and mail against the real
CLI: `DECK_LIVE=1 go test -run TestLiveCodex ./internal/ui/`.

Starting one also names what ran (`ui/agentinfo.go`). The footer gives the file
the agent ran, `Runner.Path`, which is `exec.Cmd`'s own answer rather than a
second lookup: the PATH hit for a bare name, or a path as given — absolute, or
relative to the directory it ran in. Working the path out again was tried and
named the wrong file: a lexical join takes `..` differently from the kernel
inside a symlinked directory. `checkCommandFile` refuses a path that is missing
or a directory with that reason, and hands the path to the kernel as written
for the same reason. For `claude`, and for `cathode`, whose default backend
starts `claude` by name from the PATH it inherits, the footer adds the `claude`
that PATH finds and its `--version`, run in the session's directory so a
relative path finds the same file.

That check runs as a command off the UI's goroutine, bounded by
`versionTimeout`, plus `WaitDelay` for a wrapper's child that still holds the
output pipe. A process that printed and exited 0 has answered (`answered`),
even when the read ends in an error: that child's open pipe, or a timeout that
fires as the process exits, before it is collected. The timeout kills the
process it started, not that process's own children. A failure is shown with
the first line `claude` wrote to stderr, and a
timeout says so rather than reading as a crash. The answer replaces the notice
only if that notice is still the one from the same start, counted by
`Model.starts`, because two starts in one directory set identical notices. It
exists because a second install is easy to have and invisible otherwise: a tmux
server started without nvm loaded found a stale system-wide `claude` that the
user's own shell never reached, and every session failed with a model the API
no longer serves while the same command typed by hand worked.

`TestLiveClaudeSeesSiblings` drives a real `claude` against the server and is
the only test that proves config shape, transport, and tool naming actually
work together. It is opt-in because it spends a subscription turn:
`DECK_LIVE=1 go test -run TestLiveClaude ./internal/coord/`. Two traps it
encodes: plan mode blocks MCP tool calls outright, and the prompt must go over
stdin — with stdin closed, claude reports "input must be provided" and ignores
a positional prompt.

### Reading a sibling's work (`coord.Work`, `gitx.Diff`)

The `work` tool answers "what has that session changed" by reading its
worktree, not by asking its agent. That needs no cooperation, no delivery and
no attention from the other session, so it works while that agent is mid-turn
and interrupts nothing.

It stops working when that agent exits. `sweepExited` unregisters a session
whose process has gone and `Work` reads the live registry, so a finished
session's work is unreachable even though its worktree is still on disk.
Reaching it means reading the store instead, which is a decision about what a
session means after its agent stops — not a detail of this tool.

Three decisions the implementation turns on:

1. **Measured from the merge base, not from the branch it left.** The parent
   branch moves on. Diffing against its tip credits this session with every
   commit that landed there since it started.
2. **Untracked files count.** A plain `git diff` ignores them, so a session
   whose work is mostly new files read as having done nothing — worse than an
   incomplete answer, because it looks like a definite one. `Diff` stages into
   a throwaway index via `GIT_INDEX_FILE`, which leaves the session's own index
   and working tree untouched; the only trace is unreferenced blobs in
   `.git/objects`, which a later `git add` would have written anyway.
   `TestDiffLeavesTheWorktreeAlone` pins that.
3. **The summary is never truncated.** The patch is capped at
   `gitx.diffBudget`, because the reader is a context window rather than a
   terminal. A capped patch that also hid which files changed would leave the
   reader unable to tell what they had not seen, so `--stat` is produced
   separately and always in full.

A session running in the **project directory is refused**, not answered
approximately. It has no branch of its own, so a diff there would credit it
with anything else lying around in the tree.

`Session.BaseRef` is recorded when the worktree is created rather than derived
later, for the reason in (1): by the time anyone asks, the branch it came from
has moved.

### Connections widen a project, never narrow one (`coord.sees`)

Everything above scopes to a project, because that is where sessions share a
repository. A **connection** is the one exception, and it goes outward: it
joins two sessions on *different* projects so each can see the other's work.
The case it exists for is an API changing in one repository while its consumer
changes in another, which project scope excludes by construction.

It is a pair — `store.Connection{A, B}` — rather than a named set. Sessions on
one project already see each other, so the motivating case is exactly two
sessions, and a set would need a name, a member editor and a rule for the last
member leaving. Connecting A to B and A to C lets A see both without making B
and C visible to each other. The pair lives on `State`, not on `Session`, so
there is no two-way link to keep consistent.

Three things follow, and the first is the one a later reader is most likely to
"fix":

1. **Claiming does not go through `sees`.** A claim is a repo-relative path, so
   two sessions in different repositories both claiming
   `internal/api/client.go` would be told they collide over a file they do not
   share. One false conflict is enough to teach an agent to ignore the
   mechanism. A connection widens what a session can read; it must never widen
   the soft lock.
2. **The shared log widens on read only.** A note still goes to the writer's
   own project log. A reader gets that merged with what connected sessions
   wrote in theirs, filtered to those sessions — a connection joins two
   sessions, so handing over the far project's whole log would publish the
   notes of every session there.
3. **The coordinator is given the whole set, never a delta.** `SetConnections`
   replaces. The store owns the document and the coordinator holds a copy of
   it; a copy maintained by deltas drifts the first time an update is missed,
   and nothing observes the drift.

A result that crosses the boundary says so. `work` and the `sessions` rows
carry a `project` only when the far session is on another one, so a row without
it is on yours and its paths resolve against the tree you are looking at.

### An agent names its own session (`coord.SetOwnTitle`, `ui.applyAgentTitles`)

A session's title is what tells cards apart, and a title typed when the
session opened goes stale as soon as the agent moves to its next task. The
`title` tool lets the agent keep it current. It renames only the caller's own
session: the caller is identified by its URL, as for every tool, and the tool
takes no session argument.

The coordinator does not write the store. The store belongs to the UI's
goroutine, and a tool call arrives on the server's, so a write from there would
race every frame that reads it. `SetOwnTitle` updates the coordinator's own
copy at once, so siblings see the new title, and queues it. The frame tick
takes the queue and saves through `setTitle`, the same path the rename form
uses. A title queued for a session ended before the next frame is dropped:
it has nowhere to go, and nothing failed.

Both ways in share one rule. `store.TitleLimit` caps the form's input and the
tool's argument alike, and the tool folds whitespace to single spaces because
the card has one line.

### A spawned review (`coord.Analyse`, `coord.reviewerFor`)

`analyse` starts a **separate agent** to review a sibling's work. These
decisions shape it, and each was reached by measuring rather than by argument.

**Asynchronous, because the timeout is not ours.** A synchronous tool call
blocks the *caller's* tool timeout, which belongs to the calling agent rather
than to Deck — `mcp.go` sets only a `ReadHeaderTimeout` on request headers, so
nothing here would cut a long review off. A review that outruns the caller
returns nothing and has already spent the money. `Analyse` hands back a handle
and `Analysis` collects it.

**The reviewer is handed its evidence and given nothing else.** It receives the
diff in its prompt and no coordination config, because it has nothing to ask
anyone; wiring it to this server would be surface with no caller. It runs under
a permission mode that answers a question but refuses to act, so a review
cannot become an edit. codex has no such mode, so `codexReviewArgs` takes its
tools away one by one, over a read-only sandbox with approvals off, and leaves
out the user's config because an MCP server in it acts outside the sandbox. It
runs in an empty directory, so the repository under review cannot instruct its
reviewer through an `AGENTS.md`.
`TestLiveCodexReviewCannotAct` is the proof, and the thing to run when codex
gains a tool. Everything it needs must therefore be in the prompt,
which is what `TestTheQuestionReachesTheReviewer` pins.

**The session's own CLI reviews.** A `codex` session gets codex and any other
gets claude, so nobody needs a second subscription to have work reviewed.

**A failed turn is a result, not an error.** `agent.HeadlessRun` carries
`Failure` as a field rather than returning a Go error, because a turn that ran
and refused still spent money and Go's convention tells a caller to discard the
value alongside an error. That would put the bill out of reach in the one case
where it is surprising. An `error` from `RunClaude` means the opposite: no
envelope came back, so there is no accounting to add and inventing a figure
would be worse than the gap. Do not "tidy" this into a plain error return.

**Cost is per session, and never written to disk.** A per-run figure alone is
hard to read — the same short turn was measured at $0.012 and $0.237 depending
on whether its context was read from cache or written to it — so the running
total is what makes a pattern visible. It is dropped with the session, like
claims and the inbox, because a review belongs to the session that paid for it.

**A run in flight reports tokens, not dollars.** The CLI is read as
line-delimited events (`--output-format stream-json` with
`--include-partial-messages`), and `RunClaude` takes a callback that fires on
every event carrying usage. Two facts about that stream decide what the UI can
show. Only the **output** count moves: the first event of a turn already
carries the final input, cache-read and cache-write figures — one measured run
knew 15,888 read and 7,954 written before generating a word. And **cost appears
only in the result event**, so a running badge showing dollars would sit at
zero for the whole review and read as free. codex gives usage only when the turn
ends and no cost at all, so its run is marked `Unpriced` and its tokens are
kept apart from the dollars rather than added to them as zero. The sidebar therefore shows tokens
while a review runs and the total once it lands.

Reading stdout to the end before waiting on the process is what makes the
paragraph above about failed turns actually true. It used to be `cmd.Output`,
which turns any non-zero exit into a Go error and takes the result envelope
down with it — the exact case the design says must keep its accounting.

Jobs are bounded like the inbox and the log. Dropping the oldest is safe:
`Spend` is a running total kept separately, so a discarded record costs the
reader an old answer and never the bill.

`Close` cancels every run the coordinator started. Without that, quitting Deck
mid-review left an agent running and billing with no surface left to show it
on, which is the opposite of what the cost reporting exists for. It kills the
process group, because a CLI installed through npm is a wrapper, and killing only
that leaves the turn running.

### The store is global, not per-directory (`main.registerCwd`)

One `state.json` holds every project and session, so all of them are reachable
from wherever `deck` runs. A session's agent runs in that session's own `Dir`,
which is independent of the launch directory — `deck` in project B can attach a
session belonging to project A, and its agent still runs in A's worktree.

**A project need not be a repository.** `ui.resolveProject` is the single place
that decides what path to store: inside a repository it collapses to the root,
so one repo cannot be registered twice through two of its subdirectories;
anything else is kept, because a directory that merely collects repositories is
a project too. Both the explorer (`browserKey`) and the typed path
(`addProject`) go through it — they used to duplicate the rule, and only one of
them enforced the repo requirement in the first place.

A collector has no root to branch from, so `gitx.AddWorktree` rejects it
explicitly. Without that check the unborn-HEAD branch below it reports "no
commits yet", which is true of a non-repository and explains nothing.
`newSessionForm` takes `canWorktree` and defaults to the project directory when
false; both choices stay on offer because the project field can change without
rebuilding the form.

`registerCwd` adds the launch repository if it is not already known and returns
its root so `ui.FocusProject` can select it. It also seeds a **collector** —
`gitx.HoldsRepos`, one level only, hidden directories skipped, and the home
directory refused outright. That last is a separate check, not a consequence of
the depth limit: a single checkout sitting directly in `$HOME` makes it a
one-level collector, so `deck` run from home would have registered it. The
comment here used to claim depth covered that case — it did not, and
`TestHoldsReposRefusesHome` now holds the line. Anything else is left alone; seeding every directory anyone ran
`deck` in would fill the dashboard with Downloads folders. It used to be gated on an empty
store, which meant cd-ing into a new repository showed every project except
that one. Do not reintroduce that gate; it reads as the store being
per-directory when it is not. `TestStoreIsGlobalNotPerDirectory` covers both
halves.

### The directory explorer lists directories only (`ui.browser`, `ui.dirlist`)

`a` opens an explorer that shows **directories, and symlinks that resolve to
directories** — nothing else. A project is a directory, so a file is a row
that can be neither entered nor chosen.

It used to wrap `bubbles/filepicker` in directory mode. That library lists
every entry and sorts on `os.DirEntry.IsDir`, which reports on the link rather
than its target and is therefore false for every symlink. A linked checkout
sank below every real directory and read as missing. Neither the filter nor
the sort is reachable from outside the library — `readDirMsg` and the `files`
slice it carries are unexported — so the listing is ours now.

Two consequences worth keeping:

1. **A symlink is resolved with `os.Stat`, not `os.Lstat`.** The question is
   what the link points at. A link to a file, and a link to nothing, are both
   dropped: neither can be entered and neither can be registered. Descending
   into a link lands in the target, so the path shown is where the files are.
2. **`esc` is not handled by the explorer at all.** It closes the modal, which
   is the caller's business; binding it to "up one directory" as well would
   leave the modal with no way out. `TestBrowserEscIsNotHandled` pins that.

`gitx.HoldsRepos` had the same `IsDir` defect and the same fix: a directory
whose children are symlinks to checkouts is a collector, and testing `IsDir`
alone hid it.

The read is synchronous. A listing is one `ReadDir`, plus a `Stat` and an
`EvalSymlinks` for each symlink, and doing it inline keeps the explorer free
of the message round-trip an async read would need.

The listing is re-read while the explorer is open. The frame tick calls
`dirList.refresh`, which re-reads once the rows are older than `dirRefresh`
and keeps the cursor on the same name. Without it, a directory made in
another pane stayed invisible until the explorer was closed and reopened.
`TestBrowserShowsADirectoryMadeWhileOpen` pins both halves. The cost of the
synchronous read now recurs: a directory on a slow mount stalls the UI on
every re-read while the explorer shows it, not only when it is opened.

Validation lives in `browserKey`, not the form: the explorer is still on
screen and one keystroke from the right directory, so an error belongs there.
A pick that survives opens the project form with the path prefilled and focus
on the description.

### One list widget, four jobs (`ui/picker.go`)

`picker` is a modal list with a `pickerKind`. It serves the theme list, any form
field marked `pickable` — currently the project field — the connect list, and
the question `x` asks about a worktree. The kinds behave differently on purpose.
The theme picker previews by applying and persists on commit. A field picker
floats over the open form, previews nothing, and only writes the chosen value
back into the field. Connecting and ending both act on commit alone, because a
link is a change to the store and ending a session is not reversible, so
previewing either as the cursor moves would do the thing being asked about.

`pickerSubject` holds the session an open picker is about, captured when it
opens rather than read back on the commit key. The modal outlives the keystroke
that opened it, and the dashboard and the session view resolve "the selected
session" by different rules.

The form's own choice field renders options as a row of chips and falls back to
a one-at-a-time cycler when they overflow. That is right for two working-copy
options and wrong for a project list, which grows with the user's machine —
stepping through fifty entries with ←/→ is not navigation. `pickable` is the
opt-out, and Enter over such a field opens the list instead of advancing.

Two things that were wrong here and are worth not repeating: the cycler
indented a three-line bordered chip with a `"  "` string prefix, which shifts
only the first line and leaves the border ragged (use a style's `PaddingLeft`);
and `form.update` grew a fourth return value for the pick signal, so every
caller and test had to be updated — check `f.update(` call sites when it
changes again.

### Themes and the picker (`ui/theme.go`, `ui/picker.go`)

Twelve themes, sharing cathode's ids, labels and source colours so a name means
the same thing in both tools — but **not** a shared file. The role vocabularies
differ (cathode needs diff-gutter and "you"-label colours; Deck's SelectBg
is a dark tint where cathode's equivalent is a bright fill), so a common schema
would have to satisfy both forever to save an edit made twice a year. If that
changes, `docs/` is the place to record the decision, not a silent refactor.

Each theme states five source colours; the twelve palette roles are derived
from them (`PaletteFor`). Deriving rather than hand-picking twelve values for
each of the twelve themes is what keeps the three dim levels — `Border`,
`Faint`, `Muted` — equally separated in every theme; `TestDerivedDimLevelsAreOrdered` fails if a
blend ever inverts them.

`Palette` holds concrete colours, not `lipgloss.AdaptiveColor`. Every theme is
dark, and an AdaptiveColor with identical light and dark values claims an
adaptation it does not perform. A light theme is the reason to revisit that,
not a reason to work around it.

**The picker previews by applying**, so the frame behind the modal restyles as
the cursor moves. That means `m.theme` is overwritten on every keypress, so the
id to restore on cancel is captured on the picker when it opens
(`picker.restore`) — reading it off the model at cancel time returns the last
preview, which is a bug this shipped with once.

### Focus has to be visible (`ui.columnStyle`, `ui.cursorMarker`)

`tab` moves dashboard focus between the project list and the session list. It
first shipped changing nothing but the colour of the PROJECTS heading, which
read as a bug: the Overview tab passed `false` for every row's selection so it
never drew a cursor, and the unfocused column's cursor was hidden entirely, so
there was nothing to see move.

Three rules now hold, and a change that breaks any of them reintroduces the
same complaint:

1. The focused column draws its top border in the accent colour
   (`columnStyle`). This replaced the full-width rule under the header, so it
   costs no rows. A whole-column background was the alternative and loses: it
   has to be re-asserted on every padded cell and fights the terminal's theme.
2. Both columns keep a cursor at all times (`cursorMarker`) — accent `▸` when
   focused, dimmed `·` when not. Never render the unfocused cursor as blank.
3. `toggleColumn` refuses to focus an empty session list and says why. Focusing
   a list with no rows gives the arrows nothing to move and shows no cursor.
   Adding a project lands with the projects list focused for the same reason:
   the new project has no sessions.

The footer names what `↑`/`↓` will move rather than saying "tab column".
Covered by `TestToggleColumnRefusesEmptyList`,
`TestCursorMarkerKeepsUnfocusedPosition` and
`TestAddProjectLandsWithTheProjectsListFocused`.

### The agent pane is framed by a rule, not a box

`Styles.Pane` / `PaneActive` draw a **left border only**, accent when attached
and subtle when detached. A box cost two rows and two columns of an area that
belongs to the agent, and its top edge competed with whatever header the agent
drew. The rule costs `paneChromeCols` (2) horizontally — one for the rule, one
for padding — and **nothing vertically**, which is why `paneSize` returns the
full `bodyH`.

`Styles.Modal` is the boxed style, used by the help screen and the form. Those
float over the frame and need a closed outline to read as a separate surface.
Do not reuse `Pane` for a modal or it loses three of its sides.

If the frame ever gains or loses a row or column here, change
`paneChromeCols` / `sessionChromeRows` with it — the emulator is sized from
`paneSize`, so a mismatch shifts the whole pane.

### Layout arithmetic

Every pane row must be an exact cell count or the emulator and the drawn frame
disagree and the border drifts. `ui.Model.layout` and `ui.Model.paneSize` are
the single source of those numbers for the session view, and
`ui.Model.dashboardLayout` for the dashboard — call them, don't recompute. `truncate`
and `clip` are ANSI-aware and enforce exact widths and heights; `ansi.Truncate`
counts its ellipsis inside the budget, which is what the layout needs.

Any harness that drives a program through a PTY must answer the terminal
queries it sends — `internal/termquery.Answer`, used by both `smoke_test.go`
and `probe/`. A silent harness looks like a hang: termenv waits five seconds
for an OSC 11 reply before giving up. Do not re-implement it locally; the two
copies that existed before it was extracted had already drifted by one query
(DA), so the two harnesses tolerated different programs.

Verify a layout change by rendering a real frame rather than reasoning about
it. `probe/` exists for that:

```bash
go build -o /tmp/probe ./probe
XDG_STATE_HOME=/tmp/st /tmp/probe -dir /repo -wait 6s \
  -keys 'n|a session title|\x13' -- ./deck -agent bash
```

Multi-byte glyphs make raw dumps look misaligned when they are not — measure
the border column in runes before believing a drift.

### A click resolves against what was drawn (`ui/hittest.go`, `ui/mouse.go`)

The dashboard's columns are built as `drawnLine`s: the text of each line, and
the spans of it that stand for a project, a session or a tab. The renderers
draw from those builders and `dashboardHit` resolves a click against the same
builders, so the row a click selects is the row drawn there by construction.
For the same reason a scrolling column is laid out by `windowed` and drawn by
`fill`, and the mouse reads the same layout. The project list scrolls, and a click resolved from the row number alone selects the wrong
project whenever the list has scrolled.

The project list does not move while its cursor is on a shown line, and when
the cursor leaves, the list moves only as far as it takes to bring it back.
It used to re-centre on every cursor move, so after a first press the list
moved under the pointer, and the second press of a double-click selected
whichever project had scrolled there. `Model.projectTop` carries the start
from one frame to the next, and `Update` records it after every message,
because `View` cannot hand a model back. The first frame has no start to keep,
so it centres the list on the cursor, as launch always has.

That holds only while one line is one row. `truncate` turns a newline or a tab
into a space, because every one of its callers fills a one-row slot. A tab is
the subtle one: the cell count that decides where to cut reads it as no cells,
and lipgloss draws it as several. The detail column cuts each line whole, the
project list each name, and the empty-store placeholder each of its lines and
its height. A line wider than its column used to wrap — a running session's
`Active · 1 running` was enough at 80 columns, and a two-line error message in
the footer did the same — and a frame taller than the terminal loses its top
rows, because Bubble Tea keeps the bottom of it. Every row was then drawn one line higher than a click resolved
it. `TestDashboardFitsTheTerminal` pins the frame to the terminal's height.

`bubblezone` was the planned route (backlog 9). It was not needed: the builders
already know what every line stands for, so recording it costs no dependency,
and no region sentinel has to travel through the rendered frame.

A click on a project or a session puts the cursor and the focus there. A second
press in a row on that same row, with no key between, opens it, as `↵` does.
Having the cursor is not enough on its own: at launch the first project already
has it, and opening on a first click would start an agent from a click meant to
select. No double-click timing is involved. Presses act, and a press cancels an
armed `^g`. Motion and a release act only to carry a drag that a press on a
session row started — see **Sessions keep the order they are given** — so they
never count as clicks. A modal takes no mouse input at all, because it replaces
the frame, and a click would act on rows the user cannot see.

The session sidebar is built the same way (`sidebarLines`, `hitRow`) and
follows the same rules. `Model.sidebarTop` keeps it still between frames, as
`projectTop` keeps the project list. A card is several lines, so the window
brings the selected card's last line into view and then its first, and a card
that fits is shown whole. A click selects through `landOn`, as `^g j` does, so
a click from one live agent to another stays attached. The wheel over the
sidebar moves its cursor, and over the pane it still goes to the agent.

The wheel reaches the agent in the form the agent asked for (`Runner.Wheel`).
The emulator reports each mode change through a callback, so the runner knows
when the agent has set a mouse-tracking mode. An agent that has set one gets
a wheel report at the pane cell under the pointer: SGR if the agent also set
mode 1006, X10 if not, including when it asked for another encoding. Any
other agent gets `↑` or `↓`. Sending the key to an agent that tracks the
mouse is wrong: cathode with mouse capture on reads `↑` as its previous
prompt, so the wheel recalled history instead of scrolling until `/mouse`
turned capture off.

`Runner.Wheel` encodes the report itself and writes it to the PTY as a key is
written. The emulator's `SendMouse` would be shorter and is not safe here. It
writes to the reply pipe while holding the emulator lock, so an agent that
stopped reading its input would block it, then the read pump, then every
render. Its X10 encoder also writes a coordinate of 95 or more as two UTF-8
bytes.

The session view is held to the terminal's height for the same reason the
dashboard is. The agent's terminal never drops under five rows (`paneSize`),
and the pane used to be drawn at that height, so a terminal shorter than eight
rows got a frame taller than itself and every card was drawn a row above where
a click resolved it. The pane is now drawn at the body's height.

The tests aim at the rendered frame: `cellOf` finds a label in the frame as the
terminal shows it and clicks that cell. A click placed with the hit map's own
arithmetic would test the hit map against itself.

### Sessions keep the order they are given (`store.MoveSession`, `ui/reorder.go`)

Each session holds an `Order`, lowest first. A new one takes its negated
creation time (`orderFor`), which is below the value of every session created
before it by the clock, so it lands at the top as newest-first always did. A
move only reassigns the values a project's sessions already hold, in their new
sequence, so a later session still sorts above all of them. A clock set back
breaks that: the new session then sorts below the ones it is older than by the
clock. A file written before `Order` existed is filled in from the same rule on
`Load`, which opens it in the order it was shown in. A Deck binary older than
`Order` drops the field when it saves, and the arrangement with it.

The keys and the drag both go through `moveSession`, which saves and puts both
cursors back on the sessions they were on rather than on the row index they
held: the session under an index changes when the order does. A drag starts on
a press over a session row, follows motion with the left button held, and is
saved at every step rather than at the release, because a button let go
outside the window may send no release. Any press or key ends it. Once the
session has moved, the starting press stops counting toward a double click,
because the row it was recorded against now holds another session. A drop lands
only on a session of the same project.

### Failures are reported, never absorbed

A failed worktree is never quietly downgraded to running in the project
directory: that would put an agent to work in a tree the user believed was
untouched. A corrupt `state.json` fails the launch rather than starting empty,
because starting empty invites duplicate worktrees over sessions we cannot see.
Closing a session leaves its worktree on disk and says where. `model.fault`
holds errors the user must see. Time never clears it; the next key Deck
handles itself does, because the footer was in view when it was pressed. A key
sent to an attached agent does not, and a fault that stayed for the whole run
hid every notice after it. Every write into an agent pane goes through
`toAgent`, so no keystroke, literal `^g` or wheel notch can drop a failed
write.

Reporting is not the same as abandoning. `ui.formProblem` puts a failure *into*
the open form instead of dismissing it, so the user keeps what they typed and
can correct the choice that failed. An unborn HEAD is the worked example: a
freshly `git init`-ed repository has no commit for a worktree to check out, so
`gitx.AddWorktree` returns `ErrNoCommits` with the way out in the message, and
switching to the project directory is one `tab` away. Check `gitx.HasCommits`
before anything else that assumes a resolvable HEAD — git's own "fatal: invalid
reference: HEAD" is accurate and useless.

### A worktree does not get what git does not track (`ui/projectfiles.go`)

`git worktree add` checks out tracked files only. A project's agent
instructions are commonly gitignored — this repository's own `CLAUDE.md` is —
so an isolated session started with none of them and behaved differently from
one run in the project directory, for a reason nothing on screen explained.

`linkProjectFiles` symlinks `CLAUDE.md`, `AGENTS.md` and `.claude` into each new
worktree. A link and not a copy, so the project keeps one copy of each: an edit
made in any session is the edit every sibling reads, and a copy would be one
more thing to drift. The target is absolute, because a worktree lives under the
state directory and arbitrarily far from the project.

**Only a name the project ignores is linked**, and this is the part to keep. The
target is an absolute path on this machine, so a link git can see is a machine
path one `git add -A` away from a public commit — and the thing running in that
worktree is an agent. Being ignored also keeps the tree removable: git refuses
to remove a worktree holding untracked files, and an ignored symlink does not
count. `newSession` unwinds the worktree when linking fails, and that unwind
only works because of it. `TestIgnoredLinksDoNotBlockRemoval` keeps the
measurement honest.

Top-level names only. A `.claude` that is partly tracked arrives as a real
directory holding the tracked half, and the ignored files inside it still do not
travel.

This does not merge the agent's own memory. Claude Code partitions transcripts
and memory by absolute directory (`ui.claudeSlug` mirrors the rule), so each
worktree is a separate project to it. Giving sessions a shared directory is
giving up the isolation that is the point of one, so the split stands.
`internal/coord` is what crosses sessions: notes, messages and claims are keyed
by session rather than by path.

### Ending a session is two outcomes (`ui/closing.go`)

`x` opens a modal rather than acting. **Close** forgets the record and leaves
the worktree on disk. **Delete** removes the worktree and the branch. Close is
the row the cursor starts on, because it is the reversible one and a modal that
opens on the destructive row turns a confirmation into a trap.

The Delete row carries what the session changed — "3 files changed, 41
insertions(+)" — measured by `gitx.Diff` against `Session.BaseRef`. A
confirmation that states a fact can be answered. One that states a warning can
only be believed or dismissed. A failed measurement says so in place of the
figure, because a row reading "no files changed" because git errored would state
a fact it does not have.

**Nothing is forced.** `git worktree remove` refuses a tree holding modified or
untracked files and `git branch -d` refuses unmerged commits, and both refusals
are the answer rather than an obstacle. Untracked counts, which is the case that
surprises: an agent that wrote a file and never added it leaves the tree dirty
with nothing in `git diff` to show for it. The session stays, so the way out is
to open it again, commit the work, and delete it after.

**The worktree is the gate, the branch is best effort.** A clean tree whose
branch holds unmerged commits removes fine, and `branch -d` then refuses. The
session goes and the work stays, which is the right outcome, so the notice names
the branch that was kept.

**A session that ran in the project directory has nothing to delete.** Its `Dir`
is the project's own checkout, so it skips the modal and closes outright.
`deleteSession` guards that itself rather than trusting its caller, because the
cost of reaching it with one is git aimed at the user's own tree.

**In the session view, `x` stops before it ends.** A live agent is stopped, and
`x` on a session with nothing running ends it as the dashboard's `x` does.
Stopping was once all it did, which left the sidebar no way to remove a row. A
session whose worktree was deleted by hand can never start, so it was stuck
there.

**A worktree deleted by hand gets a third row, Recreate** (`ui/missingdir.go`).
The branch still holds every commit, so checking it out again at the same path
continues the session, and the cursor starts there because it loses nothing.
The row needs the local branch to exist. Given a name with no branch, `worktree
add` falls back to a remote branch or a tag of that name and succeeds at
something that is not the session's work. The project's ignored instruction
files are linked back in, for the reason newSession links them.

git keeps a record of the missing tree and refuses to add over it, so
`gitx.RestoreWorktree` clears that record with `worktree remove`, which touches
the one path. It does not use `worktree prune`, which clears every missing tree
in the repository, or `add --force`, which would also check out a branch that
another tree already has. It retries only while the path is still empty,
because anything at that path now belongs to someone.

`worktree remove` on a missing tree drops the record and exits 0, and the
record's HEAD goes with it. That is harmless on a branch. On a detached HEAD
the record can be the only reference to a commit, so `gitx.RemoveWorktree`
refuses when no ref contains it. Delete goes through the same check. A missing
tree with no record at all — `git worktree prune` already ran — has nothing to
remove, so it succeeds rather than stranding the session.

The disk work comes first and `forget` comes last, so a worktree that refused to
go still has a row naming it. `forget` is not itself atomic: `RemoveSession`
runs before `Save`, so a failed save leaves the session gone from memory and
still in `state.json`, where it returns at the next launch. Putting it back is
not possible from there, because `RemoveSession` also drops the links the
session held. Making the pair atomic belongs in `store`.

### Quitting asks only when it can lose something (`ui/quitting.go`)

The agents are Deck's children, so quitting Deck stops every one of them.
Every quit key goes through `requestQuit`. It quits at once when no agent is
running, and otherwise opens a modal whose cursor starts on the row that loses
nothing. `q` followed by a reflexive `↵` is the slip it exists to catch.

Inside tmux (`$TMUX` is set) that row is **Detach tmux**, which runs
`tmux detach-client`. Deck and its agents keep running, and `tmux attach`
resumes them. Making an agent outlive Deck itself would mean moving the PTYs
out of this process, and tmux already provides that. Outside tmux the row is
**Stay**. The word is not "Detach" alone, because `^g esc` already detaches
the keyboard from the pane.

### An exited agent is a restart, not a dead end

`landOn` drops the attachment when the cursor moves to a session with no
process. `dropDeadAttachment` covers the other direction, where the cursor
stays put and the process leaves — `/exit`, a crash, or a key sequence the
agent treats as quit. It runs on the frame tick beside `sweepExited`, which
already reads `Status`.

Without it the model stayed attached, so every key was written to a dead PTY.
The first one was refused and surfaced `send to agent: process has exited`,
which reads as a fault in Deck rather than as the agent having quit — and
every later key went to the agent, which never clears the fault line, so it
stayed on screen.

The pane says what to do next, because the banner only said what had happened.
`↵` runs `attach`, which on an exited runner opens the agent list
(`openAgentPicker`) on the agent that exited rather than refusing: `↵` again
restarts it, and another choice starts that one and becomes the session's
agent. Quitting an agent is often the step before trying a different one, and
restarting the same one unasked made that a trip through the edit form. A
session that has not run this time starts straight away, as it always did;
its `e` form switches the agent ahead of a start. The list's rows are the
Agent field's own choices (`agentField`), so the form and the list cannot
offer different programs. The hint promises a resumed conversation only when one is coming:
`willResume` and `agentArgsFor` both read `resumeArgs`, so the sentence and the
argv cannot disagree.

`resumeArgs` is agent-aware for the same reason `coordArgs` is. Each agent has
its own flag and its own transcripts, so a worktree one agent used would
otherwise have the pane promise the next one a resume that cannot happen.

Deck does **not** restart the process by itself. An agent that exited on
purpose should stay exited, and one that is crashing would be respawned twenty
times a second by the same tick that noticed.

### A switch hands the conversation over (`ui/handoff.go`)

`Session.SwitchAgent` records the agent that ran last in `SwitchedFrom`, and
that is saved, so a switch made in the `e` form of a session with a worktree
still hands over after Deck restarts. `launch` is the one way to a session's start from a key. With nothing
to hand over it goes straight to `land`, which starts the agent and settles the
switch. Otherwise the note is written off the UI's goroutine, and `handoffReady`
lands when it arrives, without taking the screen from whoever has moved on.
Until then the switch is only in `Model.handoffs`: any save writes the whole
state, and would otherwise keep a switch that is then cancelled.

The note comes from a fork of the old conversation (`agent.RunClaudeFork`,
`agent.RunCodexFork`), so the original is what it was if the person switches
back. `codex exec resume` would not do: it writes to the conversation even with
`--ephemeral`. claude gets no tools. codex gets the reviewer's arguments except
`--no-subagents`, which it refuses for a fork, so the read-only sandbox is what
keeps that run from changing anything. `TestLiveForkAnswersAndCannotAct` is the
proof for both.

`conversationOf` decides whose conversation it is, by the rule `resumeArgs`
follows: a worktree belongs to one session and a project directory does not. In
the second it takes a conversation only when it is the single one that changed
since the agent started (`ranSince`), and none when another of Deck's sessions
ran in that directory too. A `claude` or `codex` run by hand there, in a session
whose own agent said nothing, still passes for the session's. The new agent
says what it understood before it acts, which is where that would show.

Deck's own headless claude runs are not recorded (`streamArgs`). A review runs in
the directory of the session it reviews, and a recorded one would be the newest
conversation there, for a handoff and for `claude --continue` alike.

`TestLiveHandoff` moves one session between the real CLIs and back, and
`TestLiveHandoffThroughCathode` takes one through cathode.

### Teardown ordering

`Model.Close` stops every agent and runs in `main` **after** `tea.Program.Run`
returns, never from the update loop — `Stop` waits on the child, and waiting
inside the loop stalls the loop that keeps its output draining. Cathode
documents the same constraint for `Engine.Close`.

## Keys

`ctrl+g` is the command prefix and the only key taken from the agent
(`ui.PrefixKey`). It is not `ctrl+a` or `ctrl+b` — readline line-motions
`claude` uses — and not `ctrl+]`, which needs AltGr on a Nordic layout.
`^g ^g` sends a literal `ctrl+g` through. Bindings live in `ui/keys.go` and the
help screen is generated from that table, so a rebind cannot drift from its own
documentation.

The jump numbers (`ui/jump.go`) carry some rules worth keeping. A number is
complete when no session number could start with it, or on `↵`, so nothing is
timed: a timer would be a delay to tune and a digit lost when it ran out.
Digits that arrive in one message are one number, because Bubble Tea batches
the runes of a read, so a fast `14` can arrive as one message. A number counts
**sessions, not rows**: `Model.rows` interleaves project headers, so the fourth
row and the fourth session are different things, and `jumpToSession` skips the
headers the same way `moveRow` does. And the digits appear in the sidebar only
while the prefix is armed, for the same reason `commandHint` does: a card
numbered all the time spends columns of title on something you are not doing.
Every cursor landing goes through `landOn`, which is what keeps the attachment
honest when the target has no live process.

## Backlog

`docs/backlog.md` holds work that is decided but not done, with the reasoning
for each. `docs/phone-monitoring.md` is a design note for work that is *not* in
the backlog and has nothing built — a read-only LAN dashboard, then answering
and steering. It records why the monitor must take a value rather than a
`*agent.Runner`, and why pane contents are opt-in.

The section below is the opposite list: things deliberately not built. Do not
move an item from there into the backlog without a reason the note does not
already answer.

## Not built yet

- Dashboard tabs beyond Overview and Sessions. The reference portal shows Wiki,
  Tasks, Catalog, PRs, and more; those are views onto a service catalog a local
  tool cannot fill, so they are left out rather than drawn empty.
- Resuming for non-isolated sessions. See `agentArgsFor`: a shared project
  directory may have been last used by another tool, and resuming someone
  else's conversation silently is worse than starting fresh.
- **Pushing work to a session that already exists.** Deck writes to a pane only
  for the keys a person types. Delivering to an agent instead would be small to
  build — `Runner.Write` exists, the hooks report when a session is idle, and
  the trick of sending the text and the newline as separate writes is already
  in `live_claude_test.go` — but it works dependably only for the one agent
  that reports turn boundaries, and it spends a property stated deliberately in
  `README.md`: Deck never writes into a terminal. It is listed here because the
  case for it evaporated rather than because it is hard: `analyse` spawns a
  **new** agent, so nothing has to be pushed into an existing one. Mail now reaches a busy `claude` session through
  its hook replies (see invariant 4), which needs no pane write. What is left
  unbuilt is waking an idle one, and that is this item. Revisit only if
  waiting for the next turn proves insufficient in practice.

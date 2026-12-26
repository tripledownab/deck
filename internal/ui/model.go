package ui

// The application model and the builders that configure it before the program
// starts.

import (
	"github.com/tripledownab/deck/internal/agent"
	"github.com/tripledownab/deck/internal/coord"
	"github.com/tripledownab/deck/internal/store"
)

// Model is the whole application state.
type Model struct {
	styles styleSet
	theme  string // the active theme id, persisted in settings
	keys   keyMap
	state  *store.State

	// settings is held whole so that saving one preference cannot drop
	// another. It used to be written as store.Settings{Theme: id}, which was
	// only correct while there was exactly one field.
	settings  store.Settings
	agentCmd  string
	agentArgs []string

	// coord is the cross-session coordination server. Nil when it failed to
	// start: sessions still run, they just cannot see each other, and the
	// failure is reported rather than hidden.
	coord *coord.Coordinator

	screen screen
	width  int
	height int

	// Dashboard.
	focus     column
	projectIx int
	tabIx     int
	listIx    int
	// projectTop is the first line of the project list the last frame showed,
	// or -1 before the first. The next frame starts from it, so the list moves
	// only when the cursor leaves the rows it shows. Update records it after
	// every message.
	projectTop int
	// lastPress is what the previous mouse press landed on, cleared by any key.
	// A click opens a row only when the press before it landed on that row.
	lastPress target
	// starts counts agent starts, so a late version check can tell whether the
	// notice it would complete still belongs to its start. See agentVersionMsg.
	starts int
	// dragging is the id of the session a held left button is moving, or ""
	// when no drag is in progress. See dragMouse.
	dragging string

	// Session view.
	rows     []sidebarRow
	rowIx    int
	attached bool
	// sidebarTop is the first line of the sidebar the last frame showed, or -1
	// before the first. It keeps the sidebar still under a double click, as
	// projectTop keeps the project list.
	sidebarTop int
	// armed is true between the prefix key and the command key that follows.
	armed bool
	// jumpDigits is a session number typed after the prefix that could still
	// grow, or 0 for none. The prefix stays armed while it is pending.
	jumpDigits int

	// runners holds the live agent process per session id. A session with no
	// entry here has never been opened, or has been closed; that is a normal
	// state, not an error.
	runners map[string]*agent.Runner

	// handoffs holds the notes being written, per session id. A session in it
	// starts when its note arrives. See handoff.go.
	handoffs map[string]*handoff
	// ranSince is where and when each session last started an agent, by session
	// id. It outlives the runner, which stopping an agent removes, and the
	// session, whose conversation stays on record. See conversationOf.
	ranSince map[string]agentRun

	form     *form
	browser  *browser
	picker   *picker
	showHelp bool

	// pickerSubject is the session the open picker is about: the one a connect
	// is linking from, or the one the end-session modal will close or delete.
	//
	// Captured when the picker opens rather than resolved on the commit key,
	// for the same reason picker.restore is: the modal outlives the keystroke
	// that opened it, and the dashboard and the session view resolve "the
	// selected session" by different rules. Re-reading it would act on
	// whichever session the other screen happens to be pointing at.
	pickerSubject string

	// notice is a one-line message in the footer; fault is a failure the user
	// must see, and it outranks the notice.
	//
	// Neither is cleared by time. A fault stays until a key Deck handles itself
	// acknowledges it (handleKey): a failure the user has not seen must not
	// scroll away, and one that stayed for the whole run hid every notice
	// after it. A key sent to an attached agent does not count.
	//
	// A notice lingering until the next one replaces it is a weaker choice than
	// it looks: the footer keeps saying "stopped wily-crane-bbbb" long after
	// that stopped being news, and the keys hint it displaces is more useful by then. Clearing it
	// on the next keystroke would fix that, and would touch every screen, so
	// it is not a thing to change while passing through.
	notice string
	fault  error
}

// WithTheme applies a persisted theme id. An unknown id falls back to the
// default inside paletteFor, so a hand-edited settings file cannot leave the
// app unstyled.
func (m Model) WithTheme(id string) Model {
	m.theme = id
	m.styles = newStyles(paletteFor(id))
	return m
}

// WithSettings applies the persisted preferences.
//
// An -agent given on the command line wins for this run: it is an explicit
// instruction about this launch, where the setting is a memory of the last
// choice. Passing no flag leaves agentCmd empty and the setting decides.
func (m Model) WithSettings(s store.Settings) Model {
	m.settings = s
	if m.agentCmd == "" {
		m.agentCmd = s.Agent
	}
	return m.WithTheme(s.Theme)
}

// WithCoordinator attaches the cross-session coordination server.
//
// The persisted connections go over immediately. A link survives the app, so
// the coordinator starting without them would leave every restored session
// blind to its far end until something happened to re-send the set.
func (m Model) WithCoordinator(c *coord.Coordinator) Model {
	m.coord = c
	m.syncConnections()
	return m
}

// New builds the program model.
func New(state *store.State, agentCmd string, agentArgs []string) Model {
	m := Model{
		styles:    newStyles(paletteFor(defaultThemeID)),
		theme:     defaultThemeID,
		keys:      defaultKeys(),
		state:     state,
		settings:  store.DefaultSettings(),
		agentCmd:  agentCmd,
		agentArgs: agentArgs,
		runners:   map[string]*agent.Runner{},
		handoffs:  map[string]*handoff{},
		ranSince:  map[string]agentRun{},
		// No frame yet, so the first one centres the project list on the cursor.
		projectTop: -1,
		sidebarTop: -1,
	}
	m.rebuildRows()
	return m
}

// FocusProject puts the dashboard cursor on the project registered at path.
// An empty or unknown path leaves the selection alone, so launching outside a
// repository is not an error.
func (m Model) FocusProject(path string) Model {
	if path == "" {
		return m
	}
	for i := range m.state.Projects {
		if m.state.Projects[i].Path == path {
			m.projectIx = i
			break
		}
	}
	return m
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

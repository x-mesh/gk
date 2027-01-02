package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	ghapi "github.com/x-mesh/gk/internal/github"
	"github.com/x-mesh/gk/internal/ui"
)

// Auto-refresh period. One refresh sends two GraphQL queries at the same time,
// which cost 3 points in a repository and for an org or account, so 15 s is
// at most 720 points an hour of the 5000 a token has. The screen of an org
// asks for changes in between (dash_live.go) and then reads in full only every
// dashLiveInterval, unless --interval is given. The PR lists that come
// from a search follow the search index, which lags behind GitHub; the open and
// merged lists of a repository read the pull requests directly. The slow
// reads (dashSlowParts) cost 1 point each for the activity counts and 13 for
// the org unreleased summary, and an auto-refresh repeats them only every
// dashSlowMaxAge: at most 180 points an hour.
const (
	dashMinInterval     = 15 * time.Second
	dashDefaultInterval = dashMinInterval
)

type dashResultMsg struct {
	seq  int
	snap dashSnapshot
	in   *dashInputs // what built snap; nil when the read does not return it
	err  error
}

// dashPartMsg is the end of the read of the slow part at index part.
type dashPartMsg struct {
	part  int
	write func(*dashSnapshot)
	err   error
}

// dashTickMsg asks for an auto-refresh. gen is the watch generation it was
// scheduled under: w and r bump the generation, so a tick from before is
// dropped instead of adding a second refresh loop.
type dashTickMsg struct{ gen int }

type dashClockMsg struct{}

// dashLocalMsg is the end of a read of the local repository alone. seq is the
// full read whose GitHub data it used.
type dashLocalMsg struct {
	seq int
	in  dashInputs
}

type dashTUI struct {
	ctx    context.Context
	cancel context.CancelFunc
	fetch  func(context.Context) (dashSnapshot, error)
	// read is fetch that also returns the inputs of the snapshot. A live
	// screen needs them to change rows between two reads. It gets the inputs
	// on the screen, for the lists that it fails to read.
	read     func(context.Context, *dashInputs) (dashSnapshot, *dashInputs, error)
	now      func() time.Time
	interval time.Duration
	// intervalSet says that --interval was given: the full read then keeps
	// that period while the probe works too.
	intervalSet bool

	watch     bool
	gen       int
	scheduled bool      // a tick of the current generation is pending
	nextAt    time.Time // when that tick fires
	inFlight  bool
	seq       int
	lastFetch time.Time // when the last read finished
	fetchFrom time.Time // when the last read started

	// live asks GitHub for changes between two full reads; nil without it.
	live       *dashLive
	probeEvery time.Duration
	probeGen   int
	probing    bool
	probeFails int   // failed probes in a row
	probeErr   error // of the last probe
	// probeLimitUntil is the rate limit that a direct read of the probe hit:
	// it is the limit of the full read too. It is kept apart from limitUntil
	// for the reason slowLimitUntil is.
	probeLimitUntil time.Time
	// probePausedUntil is the rate limit that the conditional requests of the
	// probe hit. Only the probe waits for it: the full read uses another
	// limit, and goes on at its plain interval.
	probePausedUntil time.Time
	in               *dashInputs  // of the snapshot on the screen; nil when it cannot be rebuilt
	recent           []dashRecent // direct reads that a full read may not show yet
	refetch          bool         // a change needs a full read after the one in flight

	// reread reads the local repository again for the inputs on the screen. The
	// full read of a live repository screen runs every minute, and this keeps
	// the branches, the worktrees, and the forecast at the plain interval. It
	// is nil on a screen with no local part.
	reread        func(context.Context, dashInputs) dashInputs
	localInFlight bool
	localAgain    bool // a pull request changed during the local read in flight
	localAt       time.Time

	// The slow reads run apart from the main read, so the screen shows the
	// PRs and issues first and fills each block when its read ends.
	parts []*dashPart
	// slowLimitUntil is the rate limit a slow read hit. It is kept apart from
	// limitUntil because the main read, started with the slow reads, can
	// succeed after one of them and clears only its own limit.
	slowLimitUntil time.Time

	snap *dashSnapshot
	// saved is on while snap is the snapshot of an earlier run.
	saved bool
	// savedIn has the lists of that snapshot, with the changes that the probe
	// saw since. They stand in for m.in until the first read ends.
	savedIn    *dashInputs
	cache      *dashCache
	memo       *dashMemo // nil when the reads keep no answers
	lastOK     time.Time
	err        error
	limitUntil time.Time

	vp       viewport.Model
	width    int
	sections []int // content lines that start a section, for tab
}

func newDashTUI(ctx context.Context, fetch func(context.Context) (dashSnapshot, error), interval time.Duration, watch bool) *dashTUI {
	ctx, cancel := context.WithCancel(ctx)
	return &dashTUI{ctx: ctx, cancel: cancel, fetch: fetch, now: time.Now, interval: interval, watch: watch, vp: viewport.New(80, 20), width: 80}
}

func (m *dashTUI) Init() tea.Cmd {
	return tea.Batch(m.startFetch(), m.startParts(true), dashClock(), m.startProbes())
}

// startParts starts the slow reads that are due: every one with force, and
// otherwise one that has not been read, whose last read is older than
// dashSlowMaxAge, or whose last read was on another day, because the
// activity counts are by day. A read in flight is not started again, and none
// starts during a rate limit.
func (m *dashTUI) startParts(force bool) tea.Cmd {
	if m.limited() {
		return nil
	}
	var cmds []tea.Cmd
	for i, p := range m.parts {
		fresh := !p.at.IsZero() && m.now().Sub(p.at) < dashSlowMaxAge && p.at.YearDay() == m.now().YearDay()
		if p.inFlight || (!force && fresh) {
			continue
		}
		p.inFlight = true
		ctx := m.ctx
		cmds = append(cmds, func() tea.Msg {
			write, err := p.fetchWithin(ctx)
			return dashPartMsg{part: i, write: write, err: err}
		})
	}
	return tea.Batch(cmds...)
}

func (m *dashTUI) partInFlight() bool {
	for _, p := range m.parts {
		if p.inFlight {
			return true
		}
	}
	return false
}

func dashClock() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return dashClockMsg{} })
}

// startFetch starts one read. Callers have checked that none is in flight.
func (m *dashTUI) startFetch() tea.Cmd {
	m.seq++
	m.inFlight = true
	m.fetchFrom = m.now()
	seq, ctx, fetch, read, shown := m.seq, m.ctx, m.fetch, m.read, m.shownInputs()
	return func() tea.Msg {
		if read != nil {
			snap, in, err := read(ctx, shown)
			return dashResultMsg{seq: seq, snap: snap, in: in, err: err}
		}
		snap, err := fetch(ctx)
		return dashResultMsg{seq: seq, snap: snap, err: err}
	}
}

// schedule arms one tick of the current generation after d, or at the end of
// a rate limit when that is later.
func (m *dashTUI) schedule(d time.Duration) tea.Cmd {
	at := m.now().Add(d)
	if end := m.limitEnd(); end.After(at) {
		at = end
	}
	m.scheduled, m.nextAt = true, at
	gen := m.gen
	return tea.Tick(at.Sub(m.now()), func(time.Time) tea.Msg { return dashTickMsg{gen: gen} })
}

// openSaved shows the snapshot of an earlier run until the first read ends.
func (m *dashTUI) openSaved(cache *dashCache, scope string) {
	m.cache = cache
	if f, ok := cache.load(scope, m.now()); ok {
		m.snap, m.saved, m.lastOK, m.savedIn = &f.Snapshot, true, f.Snapshot.FetchedAt, f.inputs()
		m.render()
	}
}

// shownInputs returns the lists on the screen: of this run, or else of the
// saved snapshot. It is nil with neither.
func (m *dashTUI) shownInputs() *dashInputs {
	if m.in != nil {
		return m.in
	}
	return m.savedIn
}

// save keeps the snapshot for the next start once every block is in it. The
// slow reads write into the snapshot, so it is encoded here and only the file
// is written apart.
func (m *dashTUI) save() tea.Cmd {
	if m.cache == nil || m.snap == nil || m.saved || m.err != nil || m.inFlight || m.partInFlight() {
		return nil
	}
	var lists *ghapi.DashResult
	if m.in != nil {
		lists = m.in.Res
	}
	cache, entry := m.cache, m.cache.encode(*m.snap, lists)
	return func() tea.Msg {
		cache.store(entry)
		return nil
	}
}

func (m *dashTUI) limited() bool { return m.now().Before(m.limitEnd()) }

// limitEnd is the latest end of the rate limits of the main read, the slow
// reads, and the probe.
func (m *dashTUI) limitEnd() time.Time {
	end := m.limitUntil
	for _, t := range []time.Time{m.slowLimitUntil, m.probeLimitUntil} {
		if t.After(end) {
			end = t
		}
	}
	return end
}

func (m *dashTUI) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case dashResultMsg:
		if msg.seq != m.seq {
			return m, nil
		}
		m.inFlight = false
		m.lastFetch = m.now()
		var local tea.Cmd
		if msg.err != nil {
			// Keep the last snapshot; the header says what failed.
			m.err = msg.err
			var rl *ghapi.RateLimitError
			if errors.As(msg.err, &rl) {
				m.limitUntil = rl.Reset
			}
		} else {
			shown := m.shownInputs()
			m.in, m.localAt = msg.in, m.now()
			if msg.in != nil {
				in := *msg.in
				// The kept lists are those on the screen now: a direct read can
				// have changed them since this read started.
				kept := in.keepUnread(shown)
				in, changed := m.withRecent(in)
				if kept || changed {
					m.in, msg.snap = &in, buildDashSnapshot(in)
				}
				if changed {
					// The read has the local state for the pull requests as they
					// were before these direct reads.
					local = m.startLocal()
				}
			}
			for _, p := range m.parts {
				p.apply(&msg.snap)
			}
			m.snap, m.lastOK, m.err, m.limitUntil = &msg.snap, m.now(), nil, time.Time{}
			m.saved = false
			m.render()
		}
		save := m.save()
		if m.watch && !m.scheduled {
			// A failed read is tried again at the plain interval, and so is one
			// that a change came during: the change is not in it for sure.
			next := m.fullInterval()
			if m.refetch || msg.err != nil {
				next = m.interval
			}
			m.refetch = false
			return m, tea.Batch(m.schedule(next), save, local)
		}
		return m, tea.Batch(save, local)

	case dashProbeTickMsg:
		if msg.gen != m.probeGen || !m.watch || m.live == nil {
			return m, nil
		}
		next := tea.Tick(m.probeEvery, func(time.Time) tea.Msg { return dashProbeTickMsg{gen: msg.gen} })
		if m.probing || m.limited() || m.probePaused() {
			return m, next
		}
		return m, tea.Batch(next, m.startProbe())

	case dashProbeMsg:
		return m, m.probed(msg)

	case dashPartMsg:
		p := m.parts[msg.part]
		p.inFlight = false
		p.at = m.now()
		p.done(msg.write, msg.err)
		// The limit ends at its reset, not when a slow read succeeds: the
		// slow reads start together, so one that ends after the limited one
		// was sent before the limit and does not show that it is over.
		var rl *ghapi.RateLimitError
		if errors.As(msg.err, &rl) {
			m.slowLimitUntil = rl.Reset
		}
		// A saved snapshot stays as it was saved. The first read applies every
		// part that has ended by then.
		if m.snap != nil && !m.saved {
			p.apply(m.snap)
			m.render()
		}
		return m, m.save()

	case dashTickMsg:
		if msg.gen != m.gen || !m.watch {
			return m, nil
		}
		m.scheduled = false
		if m.inFlight {
			return m, nil
		}
		if m.limited() {
			return m, m.schedule(0)
		}
		return m, tea.Batch(m.startFetch(), m.startParts(false))

	case dashClockMsg:
		if m.watch && m.live != nil && !m.localInFlight && m.now().Sub(m.localAt) >= m.interval {
			return m, tea.Batch(dashClock(), m.startLocal())
		}
		return m, dashClock()

	case dashLocalMsg:
		m.localInFlight = false
		again := m.localAgain
		m.localAgain = false
		// A full read that started in between reads the local repository too.
		if msg.seq != m.seq || m.in == nil || m.ctx.Err() != nil {
			if again {
				return m, m.startLocal()
			}
			return m, nil
		}
		m.localAt = m.now()
		in := *m.in
		in.Local, in.Forecast, in.Unreleased, in.Commits, in.LocalNotes = msg.in.Local, msg.in.Forecast, msg.in.Unreleased, msg.in.Commits, msg.in.LocalNotes
		cmd := m.show(in)
		if again {
			return m, tea.Batch(cmd, m.startLocal())
		}
		return m, cmd

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.vp.Width, m.vp.Height = msg.Width, max(msg.Height-2, 1)
		m.render()
		return m, nil

	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c", "esc":
			m.cancel()
			return m, tea.Quit
		case "w":
			return m, m.toggleWatch()
		case "r":
			if m.inFlight || m.limited() {
				return m, nil
			}
			m.refetch = false
			// The result schedules the next tick, so drop the pending one.
			m.gen++
			m.scheduled = false
			if m.memo != nil {
				m.memo.drop()
			}
			return m, tea.Batch(m.startFetch(), m.startParts(true))
		case "tab":
			m.jumpSection(1)
			return m, nil
		case "shift+tab":
			m.jumpSection(-1)
			return m, nil
		}
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	}
	return m, nil
}

// toggleWatch turns auto-refresh on or off. Turning it on reads at once when
// the last read is older than the interval, else waits for the rest of it.
func (m *dashTUI) toggleWatch() tea.Cmd {
	m.watch = !m.watch
	m.gen++
	m.scheduled = false
	if !m.watch {
		m.probeGen++
		return nil
	}
	probes := m.startProbes()
	if m.inFlight {
		return probes
	}
	elapsed := m.now().Sub(m.lastFetch)
	if elapsed >= m.fullInterval() && !m.limited() {
		return tea.Batch(m.startFetch(), m.startParts(false), probes)
	}
	return tea.Batch(m.schedule(m.fullInterval()-elapsed), probes)
}

func (m *dashTUI) render() {
	if m.snap == nil {
		return
	}
	var buf bytes.Buffer
	renderDash(&buf, *m.snap, m.width)
	content := strings.TrimRight(buf.String(), "\n")
	m.sections = m.sections[:0]
	for i, line := range strings.Split(content, "\n") {
		plain := ui.StripANSI(line)
		if strings.HasPrefix(plain, "PRs") || strings.HasPrefix(plain, "Issues") || strings.HasPrefix(plain, "Forecast") || strings.HasPrefix(plain, "Unreleased") {
			m.sections = append(m.sections, i)
		}
	}
	m.vp.SetContent(content)
}

func (m *dashTUI) jumpSection(dir int) {
	if len(m.sections) == 0 {
		return
	}
	cur := m.vp.YOffset
	target := m.sections[0]
	if dir > 0 {
		for _, s := range m.sections {
			if s > cur {
				target = s
				break
			}
		}
	} else {
		target = m.sections[len(m.sections)-1]
		for i := len(m.sections) - 1; i >= 0; i-- {
			if m.sections[i] < cur {
				target = m.sections[i]
				break
			}
		}
	}
	m.vp.SetYOffset(target)
}

func (m *dashTUI) status() string {
	var watch string
	next := max(int(m.nextAt.Sub(m.now()).Round(time.Second)/time.Second), 0)
	switch {
	case !m.watch:
		watch = cellFaint("○ auto-refresh off (w)")
	case m.liveWorks() && m.scheduled:
		watch = cellGreen("●") + fmt.Sprintf(" live · checks every %s · full refresh in %ds", m.probeEvery, next)
	case m.liveWorks():
		watch = cellGreen("●") + fmt.Sprintf(" live · checks every %s", m.probeEvery)
	case m.scheduled:
		watch = cellGreen("●") + fmt.Sprintf(" auto-refresh on · next in %ds", next)
	default:
		watch = cellGreen("●") + " auto-refresh on"
	}
	var state string
	switch {
	case m.inFlight || m.partInFlight():
		state = cellYellow("⟳ refreshing…")
	case m.limited():
		state = cellYellow("⏸ rate limited · retry at " + m.limitEnd().Local().Format("15:04:05"))
	case m.err != nil:
		state = cellRed("⚠ refresh failed: "+strings.ReplaceAll(m.err.Error(), "\n", "; ")) + cellFaint(" · last success "+dashClockTime(m.lastOK))
	case m.watch && m.live != nil && m.probePaused():
		state = cellYellow("⏸ live paused · rate limited until " + m.probePausedUntil.Local().Format("15:04:05"))
	case m.watch && m.live != nil && m.probeErr != nil:
		state = cellYellow("⚠ live check failed: " + m.probeErr.Error())
	}
	if state != "" {
		watch += "  " + state
	}
	if m.saved {
		watch += cellYellow("  saved " + m.snap.FetchedAt.Local().Format("Jan 2 15:04"))
	}
	return watch
}

func dashClockTime(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Local().Format("15:04:05")
}

func (m *dashTUI) View() string {
	body := cellFaint("loading…")
	if m.snap != nil {
		body = m.vp.View()
	}
	footer := cellFaint("w auto-refresh  r refresh  tab section  ↑↓ scroll  q quit")
	return m.status() + "\n" + body + "\n" + footer
}

// newDashScreen is the screen for env. Its main read leaves the slow reads
// out, and the screen sends them apart.
func newDashScreen(ctx context.Context, env dashEnv, interval time.Duration, watch bool) *dashTUI {
	env.deferSlow = true
	m := newDashTUI(ctx, func(ctx context.Context) (dashSnapshot, error) { return collectDash(ctx, env) }, interval, watch)
	m.read = func(ctx context.Context, shown *dashInputs) (dashSnapshot, *dashInputs, error) {
		return collectDashRead(ctx, env, shown)
	}
	m.memo = env.memo
	m.parts = dashSlowParts(env, func() time.Time { return m.now() })
	return m
}

// dashScreenOpts is how the screen refreshes. probe 0 turns the probe off.
type dashScreenOpts struct {
	interval    time.Duration
	intervalSet bool
	probe       time.Duration
	watch       bool
}

func runDashTUI(ctx context.Context, env dashEnv, opts dashScreenOpts) error {
	m := newDashScreen(ctx, env, opts.interval, opts.watch)
	m.intervalSet = opts.intervalSet
	m.goLive(env, opts.probe)
	m.openSaved(openDashCache(ctx, env), env.prefix)
	defer m.cancel()
	_, err := tea.NewProgram(m, tea.WithAltScreen()).Run()
	return err
}

// goLive turns the probe on for an org or a repository. An account has no
// issue feed to ask, and keeps the plain auto-refresh.
func (m *dashTUI) goLive(env dashEnv, every time.Duration) {
	org, isOrg := strings.CutPrefix(env.prefix, "org:")
	repo, isRepo := strings.CutPrefix(env.prefix, "repo:")
	if (!isOrg && !isRepo) || every <= 0 {
		return
	}
	feed := &ghapi.IssueFeed{Client: env.client, Org: org}
	if isRepo {
		feed = &ghapi.IssueFeed{Client: env.client, Repo: repo}
		m.reread = func(ctx context.Context, in dashInputs) dashInputs { return rereadDashLocal(ctx, env, in) }
	}
	m.probeEvery = every
	m.live = &dashLive{
		client: env.client, feed: feed,
		reviewContext: env.reviewContext, now: func() time.Time { return m.now() },
	}
}

// liveWorks says that the probe shows the changes now.
func (m *dashTUI) liveWorks() bool {
	return m.live != nil && m.probeFails < dashProbeFailLimit && !m.probePaused()
}

// probePaused says that GitHub rate-limited the probe's own requests and the
// reset has not come.
func (m *dashTUI) probePaused() bool { return m.now().Before(m.probePausedUntil) }

// fullInterval is the period of the full read: the plain interval, or the
// longer live one while the probe shows the changes in between.
func (m *dashTUI) fullInterval() time.Duration {
	if m.intervalSet || !m.liveWorks() || !m.headsCovered() || m.partFailed() {
		return m.interval
	}
	return max(m.interval, dashLiveInterval)
}

// partFailed says that the last full read got the pull requests or the issues,
// and not both.
func (m *dashTUI) partFailed() bool {
	return m.in != nil && (m.in.Res.PRErr != nil || m.in.Res.IssueErr != nil)
}

// headsCovered says that the probe asks about the checks of each pull request
// on the screen at least once in an interval, as the plain auto-refresh reads
// them. It does not while some pull requests have checks in progress and
// others do not, because the probe asks about those in progress first, or
// with more pull requests than an interval has probes for.
func (m *dashTUI) headsCovered() bool {
	if m.in == nil {
		return true
	}
	heads := dashWatchOf(m.in.Res, m.now()).heads
	active := 0
	for _, h := range heads {
		if h.active {
			active++
		}
	}
	if active > 0 && active < len(heads) {
		return false
	}
	return time.Duration(2*len(heads))*m.probeEvery <= m.interval
}

// startProbes starts the probe loop of the current watch generation with a
// first probe.
func (m *dashTUI) startProbes() tea.Cmd {
	if m.live == nil || !m.watch {
		return nil
	}
	m.probeGen++
	gen := m.probeGen
	tick := tea.Tick(m.probeEvery, func(time.Time) tea.Msg { return dashProbeTickMsg{gen: gen} })
	if m.probing || m.limited() || m.probePaused() {
		return tick
	}
	return tea.Batch(tick, m.startProbe())
}

// startProbe starts one probe. Callers have checked that none is in flight.
func (m *dashTUI) startProbe() tea.Cmd {
	m.probing = true
	ctx, live, w := m.ctx, m.live, m.probeWatch()
	return func() tea.Msg { return live.probe(ctx, w) }
}

// probeWatch lists what the next probe watches.
func (m *dashTUI) probeWatch() dashWatch {
	in := m.shownInputs()
	if in == nil {
		return dashWatch{}
	}
	w := dashWatchOf(in.Res, m.now())
	if m.in == nil {
		// The first read is on its way and has the checks of the heads.
		w.heads = nil
	}
	return w
}

// probed takes the end of a probe: it shows the items that changed and asks
// for a full read when they do not show the whole change.
func (m *dashTUI) probed(msg dashProbeMsg) tea.Cmd {
	m.probing = false
	if m.live == nil {
		return nil
	}
	var cmds []tea.Cmd
	m.probeErr = msg.err
	var rl *ghapi.RateLimitError
	switch {
	case msg.err == nil:
		m.probeFails = 0
	case errors.Is(msg.err, ghapi.ErrNoIssueFeed):
		// Not an org after all, no access, or a repository with issues turned
		// off: the plain auto-refresh stays.
		m.live, m.probeErr = nil, nil
		cmds = append(cmds, m.fullWithin(m.interval))
	case errors.As(msg.err, &rl) && msg.slow:
		// Ask half as often from now on: the limit is GitHub's answer to the
		// pace of the probe's requests.
		m.probePausedUntil = rl.Reset
		m.probeEvery = min(m.probeEvery*2, dashProbeMax)
		cmds = append(cmds, m.fullWithin(0))
	case errors.As(msg.err, &rl):
		m.probeLimitUntil = rl.Reset
	default:
		m.probeFails++
		if m.probeFails == dashProbeFailLimit {
			cmds = append(cmds, m.fullWithin(m.interval))
		}
	}
	needFull := msg.needFull
	if msg.items != nil {
		m.recent = append(m.recent, dashRecent{at: msg.at, items: msg.items})
		if m.in != nil {
			in, known := applyDashItems(*m.in, msg.items, true)
			in.Now = m.now()
			needFull = needFull || !known
			cmds = append(cmds, m.show(in))
			// A push or a merge changes the forecast, the branches of a row, and
			// the unreleased pull requests.
			if len(msg.items.PRs) > 0 {
				cmds = append(cmds, m.startLocal())
			}
			if !m.headsCovered() {
				cmds = append(cmds, m.fullWithin(0))
			}
		} else if m.savedIn != nil {
			in, _ := applyDashItems(*m.savedIn, msg.items, true)
			m.savedIn = &in
		}
	}
	if needFull {
		cmds = append(cmds, m.fullWithin(dashReconcileDelay))
	}
	return tea.Batch(cmds...)
}

// show puts the snapshot of in on the screen.
func (m *dashTUI) show(in dashInputs) tea.Cmd {
	snap := buildDashSnapshot(in)
	for _, p := range m.parts {
		p.apply(&snap)
	}
	m.in, m.snap = &in, &snap
	m.render()
	return m.save()
}

// startLocal starts a read of the local repository, or asks for one more when
// one is in flight. A full read in flight does the same work.
func (m *dashTUI) startLocal() tea.Cmd {
	if m.reread == nil || m.in == nil || !m.in.Res.HasRepo || m.inFlight {
		return nil
	}
	if m.localInFlight {
		m.localAgain = true
		return nil
	}
	m.localInFlight = true
	seq, ctx, reread, in := m.seq, m.ctx, m.reread, *m.in
	return func() tea.Msg { return dashLocalMsg{seq: seq, in: reread(ctx, in)} }
}

// fullWithin pulls the next full read forward to d from now, but no closer to
// the last one than the plain interval: a busy org then costs what the plain
// auto-refresh does.
func (m *dashTUI) fullWithin(d time.Duration) tea.Cmd {
	if !m.watch {
		return nil
	}
	if m.inFlight {
		m.refetch = true
		return nil
	}
	at := m.now().Add(d)
	if earliest := m.lastFetch.Add(m.interval); earliest.After(at) {
		at = earliest
	}
	if m.scheduled && !m.nextAt.After(at) {
		return nil
	}
	m.gen++
	return m.schedule(at.Sub(m.now()))
}

// withRecent applies the direct reads of the last dashRecentAge to the inputs
// of a full read. A direct read from after the start of the full read is newer
// than it. An older one only corrects where its items are listed.
func (m *dashTUI) withRecent(in dashInputs) (dashInputs, bool) {
	keep := m.recent[:0]
	for _, r := range m.recent {
		if m.now().Sub(r.at) < dashRecentAge {
			keep = append(keep, r)
		}
	}
	m.recent = keep
	for _, r := range m.recent {
		in, _ = applyDashItems(in, r.items, r.at.After(m.fetchFrom))
	}
	return in, len(m.recent) > 0
}

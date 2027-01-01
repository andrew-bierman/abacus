package core

import (
	"cmp"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/andrew-bierman/abacus/internal/brand"
)

// The home screen answers three questions: what needs you, what is being worked on now, and what was
// done today. BuildHome is the whole of its judgement: a pure function over what the other views read.

// PullRef names one GitHub pull request, and the commit a reviewer approved when that is known.
type PullRef struct {
	Owner, Repo string
	Number      int
	SHA         string // may be abbreviated
}

// Slug is owner/repo.
func (p PullRef) Slug() string { return p.Owner + "/" + p.Repo }

// URL is the pull request's page.
func (p PullRef) URL() string {
	return fmt.Sprintf("https://github.com/%s/%s/pull/%d", p.Owner, p.Repo, p.Number)
}

// MergedPull is one pull request merged today.
type MergedPull struct {
	PullRef
	Title   string
	At      time.Time
	Factory bool // the factory's own branch
}

// PullState is what GitHub says about an open request for a merge.
type PullState struct {
	Merged, Closed bool
	Head           string
}

// HomeAct is what the key beside an item does.
type HomeAct string

const (
	HomeMerge HomeAct = "merge" // merge the approved commit
	HomeSplit HomeAct = "split" // hand the task back to the factory, which files its parts
	HomeRetry HomeAct = "retry" // hand the task back to the factory
	HomeOpen  HomeAct = "open"  // open its page
	HomeNone  HomeAct = ""
)

// HomeNeed is one thing that waits for a person.
type HomeNeed struct {
	Key    string // stable for one occurrence, so a dismissed one stays away and a new one shows
	ID     string
	Title  string
	Repo   string
	Why    string
	Detail string
	Act    HomeAct
	URL    string
	Pull   *PullRef
	Parts  []string // the smaller tasks a split would file
	Blocks int      // queued tasks that wait for this one
	Origin
	rank int
}

// HomeWork is one session, run or background agent.
type HomeWork struct {
	ID, Title, Repo, Who, Step string
	For                        string // how long it has run, or "" when unknown
	Seen                       string // how long ago it last did something
	URL                        string
	Path                       string
	Child                      bool // a background agent of the row above
}

// Home is the screen's content, in the order it is shown.
type Home struct {
	Needs       []HomeNeed
	Aside       []HomeNeed // what the person dismissed
	Working     []HomeWork
	Idle        []HomeWork
	Done        []MergedPull
	DoneTotal   int
	DoneProblem string   // why today's merges could not be read
	Queued      int      // factory tasks ready to start
	Notes       []string // parts of the screen that are incomplete, and why
}

// HomeInput is everything BuildHome judges.
type HomeInput struct {
	Factory     FactoryInput // the Queues provider's read, and the local agents
	Sources     []FactorySourceRead
	Merged      []MergedPull
	MergedTotal int
	MergedErr   error
	Pulls       map[string]PullState // by PullRef.URL
	Dismissed   map[string]bool      // by HomeNeed.Key
	HomeDir     string
	Now         time.Time
}

// ApprovedPrefix starts the line a review gate writes when it leaves a pull request for a person to merge.
const ApprovedPrefix = "approved, ready to merge: "

var approvedRE = regexp.MustCompile(ApprovedPrefix + `https://github\.com/([\w.-]+)/([\w.-]+)/pull/(\d{1,9}) at ([0-9a-f]{7,40})\b`)

// ApprovedPull reads the pull request a review gate left for a person to merge.
func ApprovedPull(texts ...string) *PullRef {
	for _, t := range texts {
		if m := approvedRE.FindStringSubmatch(t); m != nil {
			p := &PullRef{Owner: m[1], Repo: m[2], SHA: m[4]}
			_, _ = fmt.Sscan(m[3], &p.Number)
			return p
		}
	}
	return nil
}

// SplitParts is the list a triage step wrote when it parked a task as too big: one part a line, after
// the line with its verdict.
func SplitParts(reason string) []string {
	if !strings.HasPrefix(reason, "split this") {
		return nil
	}
	_, rest, _ := strings.Cut(reason, "\n")
	var out []string
	for l := range strings.Lines(rest) {
		if l = strings.TrimSpace(Sanitize(l)); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// PlainTitle is a title without the emoji some repositories start theirs with.
func PlainTitle(s string) string {
	s = strings.TrimSpace(Sanitize(s))
	if i := strings.IndexFunc(s, func(r rune) bool { return r < 0x2000 && !unicode.IsSpace(r) }); i > 0 {
		return s[i:]
	}
	return s
}

// BuildHome sorts everything that was read into the three lists.
func BuildHome(in HomeInput) Home {
	h := Home{Done: slices.Clone(in.Merged), DoneTotal: max(in.MergedTotal, len(in.Merged))}
	if in.MergedErr != nil {
		h.DoneProblem = Sanitize(in.MergedErr.Error())
	}
	slices.SortStableFunc(h.Done, func(a, b MergedPull) int { return b.At.Compare(a.At) })
	h.needs(in)
	h.working(in)
	for _, q := range in.Factory.Queues.Queue {
		if !q.Blocked {
			h.Queued++
		}
	}
	if q := in.Factory.Queues; q.Reason != "" && q.State != NotConnected { // no factory here is not a fault
		h.Notes = append(h.Notes, Sanitize(q.Reason))
	}
	for _, host := range in.Factory.Queues.OfflineHosts {
		h.Notes = append(h.Notes, Sanitize(host)+" could not be reached")
	}
	return h
}

const (
	rankPrompt = iota // something running has stopped to ask
	rankUnread        // abacus cannot see part of the picture
	rankMerge
	rankOther
	rankSplit
	rankFailed
)

func (h *Home) needs(in HomeInput) {
	blocks := map[string]int{}
	for _, ids := range in.Factory.QueueBlockers {
		for _, id := range ids {
			blocks[id]++
		}
	}
	merged := map[string]bool{}
	for _, m := range in.Merged {
		merged[m.URL()] = true
	}
	add := func(n HomeNeed) {
		if in.Dismissed[n.Key] && n.rank != rankUnread { // an unreadable source is never put aside
			h.Aside = append(h.Aside, n)
			return
		}
		h.Needs = append(h.Needs, n)
	}
	for _, r := range in.Sources {
		if r.Err != nil {
			title, why := brand.Name+" cannot read "+SourceTitle(r.Name), "Its work is missing here"
			if r.Partial {
				title, why = brand.Name+" cannot read all of "+SourceTitle(r.Name), "Some work is missing here"
			}
			add(HomeNeed{Key: "unread:" + r.Name, ID: r.Name, Title: title, Repo: brand.Name,
				Why: why, Detail: Sanitize(r.Err.Error()), rank: rankUnread})
			continue
		}
		for _, a := range r.Attention {
			n := HomeNeed{Key: strings.Join([]string{a.Kind, a.ID, a.Since}, ":"), ID: a.ID, Title: PlainTitle(a.Label()), Repo: pathRepo(sourcePath(r, a.ID), in.HomeDir),
				Why: sentence(a.Reason), Detail: a.Detail, Act: HomeOpen, URL: a.URL, rank: rankPrompt}
			if a.Kind == "failed" {
				n.Why, n.rank = "Session "+a.Reason, rankFailed
			}
			if a.URL == "" {
				n.Act = HomeNone
			}
			add(n)
		}
	}
	h.promptNeeds(in, add)
	for _, a := range in.Factory.Queues.Attention {
		n := HomeNeed{Key: strings.Join([]string{"task", a.Issue, in.Factory.AttentionSince[a.Issue]}, ":"), ID: a.Issue, Title: PlainTitle(cmp.Or(a.Title, a.Issue)),
			Repo: a.Repo, Detail: a.Detail, Parts: a.Parts, Blocks: blocks[a.Issue], Origin: a.Origin, Act: HomeRetry, rank: rankOther}
		switch pull := ApprovedPull(a.Detail, a.Reason); {
		case pull != nil:
			st := in.Pulls[pull.URL()]
			if merged[pull.URL()] || st.Merged || st.Closed {
				continue // done, or given up: nothing waits for a person
			}
			n.Pull, n.URL, n.Repo, n.Act, n.rank = pull, pull.URL(), pull.Repo, HomeMerge, rankMerge
			n.Why = fmt.Sprintf("Approved. Merge #%d", pull.Number)
			if st.Head != "" && !strings.HasPrefix(st.Head, pull.SHA) {
				n.Why, n.Act = fmt.Sprintf("Changed after approval: #%d", pull.Number), HomeOpen
			}
		case strings.HasPrefix(a.Reason, "split this"):
			n.Act, n.rank, n.Why = HomeSplit, rankSplit, "Too big for one pull request"
			if k := len(a.Parts); k > 1 {
				n.Why = fmt.Sprintf("Too big. Split into %d tasks?", k)
			}
		case strings.HasPrefix(a.Reason, "attempt cap"):
			n.Why = "Gave up: checks still fail"
		case strings.HasPrefix(a.Reason, "needs a stronger model"):
			n.Why = "Needs a stronger model"
		default:
			n.Why = sentence(cmp.Or(a.Reason, "Stopped without a reason"))
		}
		if a.ReadOnly != "" && n.Act != HomeMerge && n.Act != HomeOpen {
			n.Act = HomeNone
		}
		add(n)
	}
	for _, r := range in.Factory.Queues.Runs {
		if !r.Stalled {
			continue
		}
		why := "Stuck"
		if age := in.Factory.RunAge[r.Issue]; age != "" {
			why = "Stuck: nothing for " + age
		}
		add(HomeNeed{Key: "stalled:" + r.Issue, ID: r.Issue, Title: PlainTitle(cmp.Or(r.Title, r.Issue)), Repo: r.Repo, Why: why, Act: HomeOpen, Detail: r.Phase, Origin: r.Origin, Blocks: blocks[r.Issue], rank: rankPrompt})
	}
	// What holds up the most comes first: tasks that wait for it, then the kind, then how many parts a
	// split would set free.
	slices.SortStableFunc(h.Needs, func(a, b HomeNeed) int {
		return cmp.Or(cmp.Compare(b.Blocks, a.Blocks), cmp.Compare(a.rank, b.rank), cmp.Compare(len(b.Parts), len(a.Parts)), strings.Compare(a.Title, b.Title))
	})
}

// promptNeeds are the sessions of this machine that say they wait for an answer. One whose source asks
// for it already is not asked twice.
func (h *Home) promptNeeds(in HomeInput, add func(HomeNeed)) {
	asked, pages := map[string]bool{}, map[string]string{}
	for _, r := range in.Sources {
		for _, a := range r.Attention {
			asked[a.ID] = true
		}
		for _, l := range r.Lanes {
			for _, it := range l.Items {
				pages[it.ID] = it.URL
			}
		}
	}
	for _, a := range in.Factory.Agents.Agents {
		if !a.asks() || a.OuterSession != "" && asked[a.OuterSession] {
			continue
		}
		n := HomeNeed{Key: strings.Join([]string{"prompt", a.ID, a.LastActivity}, ":"), ID: a.ID, Title: a.homeTitle(), Repo: a.homeRepo(in.HomeDir),
			Why: "Asks you something", Act: HomeNone, rank: rankPrompt}
		if strings.Contains(a.WaitingFor, "permission") {
			n.Why = "Asks for your permission"
		}
		if a.Term != nil && a.Term.Command != "" {
			n.Detail = "To get to it: " + a.Term.Command
		}
		if u := pages[a.OuterSession]; a.OuterSession != "" && u != "" {
			n.URL, n.Act = u, HomeOpen
		}
		add(n)
	}
}

// asks is whether the agent itself says it waits for a person. A state read from its transcript does not:
// a tool call without an answer is as often one that runs.
func (a Agent) asks() bool { return a.State == AgentWaiting && a.WaitingFor != "" }

func (a Agent) homeTitle() string { return PlainTitle(cmp.Or(a.Name, a.Task, "Untitled session")) }

func (a Agent) homeRepo(home string) string { return cmp.Or(a.Repo, pathRepo(a.Cwd, home)) }

func (h *Home) working(in HomeInput) {
	// The factory gives each task a folder named after it: an agent in that folder is the run, not more work.
	inFolder, ofRun := map[string]Agent{}, map[string]bool{}
	for _, a := range in.Factory.Agents.Agents {
		if a.State != AgentStopped && a.Cwd != "" {
			inFolder[filepath.Base(a.Cwd)] = a
		}
	}
	for _, r := range in.Factory.Queues.Runs {
		if r.State != RunRunning || r.Stalled {
			continue
		}
		ofRun[r.Issue] = true
		// A run does not always know its task's title; what its agent was asked starts with it.
		asked := inFolder[r.Issue].Task
		if s, ok := strings.CutPrefix(asked, `Task: "`); ok {
			asked, _, _ = strings.Cut(s, `"`)
		}
		h.Working = append(h.Working, HomeWork{ID: r.Issue, Title: PlainTitle(cmp.Or(r.Title, asked, r.Issue)), Repo: r.Repo, Who: "Factory", Step: cmp.Or(r.Phase, r.Workflow, "working"), Seen: in.Factory.RunAge[r.Issue]})
	}
	// An agent of this machine that is a source's session is shown as that session, which has the title and
	// the page; what it runs in the background is known only here.
	local, shown := map[string]Agent{}, map[string]bool{}
	for _, a := range in.Factory.Agents.Agents {
		if a.OuterSession != "" && a.State != AgentStopped {
			local[a.OuterSession] = a
		}
	}
	for _, src := range in.Sources {
		asks := map[string]bool{} // it has stopped to ask: that is not work going on
		for _, x := range src.Attention {
			asks[x.ID] = true
		}
		for _, l := range src.Lanes {
			for _, it := range l.Items {
				if asks[it.ID] || local[it.ID].asks() && len(local[it.ID].Background) == 0 {
					shown[it.ID] = true
					continue
				}
				w := HomeWork{ID: it.ID, Title: PlainTitle(it.Label()), Repo: pathRepo(it.Detail, in.HomeDir), Who: it.Actor, Step: it.State, Seen: it.Duration, URL: it.URL, Path: it.Detail}
				if l.Host != localHost {
					w.Who += " on " + l.Host
				}
				agent := local[it.ID]
				switch {
				case len(agent.Background) > 0:
					h.Working = append(h.Working, withBackground(w, agent, in)...)
				case it.State == "running" || it.Tone == ToneOK:
					w.Step = "working"
					h.Working = append(h.Working, w)
				case it.Step == "archived", it.State == "failed":
					continue
				default:
					h.Idle = append(h.Idle, w)
				}
				shown[it.ID] = true
			}
		}
	}
	for _, a := range in.Factory.Agents.Agents {
		if a.State == AgentStopped || shown[a.OuterSession] || ofRun[filepath.Base(a.Cwd)] {
			continue
		}
		w := HomeWork{ID: a.ID, Title: a.homeTitle(), Repo: a.homeRepo(in.HomeDir), Who: a.Title(), Step: "idle", Seen: a.Age(in.Now), Path: a.Cwd}
		switch {
		case len(a.Background) > 0:
			h.Working = append(h.Working, withBackground(w, a, in)...)
			continue
		case a.asks(): // listed where the person is asked
			continue
		case a.State == AgentRunning:
			w.Step = "working"
		case a.State == AgentWaiting && a.Source == EvidenceTranscript:
			// A tool call without an answer yet: it runs, or it asks for permission. Only the agent knows.
			w.Step = HomeMayWait
		default:
			h.Idle = append(h.Idle, w)
			continue
		}
		h.Working = append(h.Working, w)
	}
}

// HomeMayWait is the step of a session that is either running a tool or waiting for a person.
const HomeMayWait = "may be waiting"

// withBackground is a session's row, and one below it for each agent it runs in the background.
func withBackground(w HomeWork, a Agent, in HomeInput) []HomeWork {
	w.Step = fmt.Sprintf("%d agents running", len(a.Background))
	if len(a.Background) == 1 {
		w.Step = "1 agent running"
	}
	rows := []HomeWork{w}
	for _, s := range a.Background {
		sub := Agent{LastActivity: s.LastActivity}
		began := Agent{LastActivity: s.Started}
		rows = append(rows, HomeWork{ID: w.ID, Title: PlainTitle(s.Name), Repo: w.Repo, Who: "Agent", Step: "working", For: began.Age(in.Now), Seen: sub.Age(in.Now), Path: a.Cwd, Child: true})
	}
	return rows
}

// WorkingCount is how many things are really being worked on: a session that only waits for its agents
// is counted as them.
func (h Home) WorkingCount() int {
	n := 0
	for i, w := range h.Working {
		if i+1 < len(h.Working) && !w.Child && h.Working[i+1].Child {
			continue
		}
		n++
	}
	return n
}

// Dismissible is whether the person may put this aside: not that part of the picture is missing.
func (n HomeNeed) Dismissible() bool { return n.rank != rankUnread }

// SourceTitle is a source's name as its makers write it.
func SourceTitle(name string) string {
	switch name {
	case "omnigent":
		return "Omnigent"
	case "lambe":
		return "the factory"
	}
	return name
}

func sourcePath(r FactorySourceRead, id string) string {
	for _, l := range r.Lanes {
		for _, it := range l.Items {
			if it.ID == id {
				return it.Detail
			}
		}
	}
	return ""
}

// pathRepo names a folder the way a person would.
func pathRepo(dir, home string) string {
	switch dir = filepath.Clean(strings.TrimSpace(dir)); {
	case dir == "." || dir == "/":
		return "-"
	case dir == home:
		return "home folder"
	}
	return Sanitize(filepath.Base(dir))
}

// sentence starts a reason with a capital.
func sentence(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(Sanitize(s), "_", " ")) // "gate_failed" is a code, not a word
	for i, r := range s {
		return string(unicode.ToUpper(r)) + s[i+len(string(r)):]
	}
	return s
}

package lambe

// Other machines, read through lambe's own transport: `lambe global --json --all-hosts` runs each
// configured host's lambe over SSH or Rex. The configured host name is what an action is sent back to;
// it is not the machine name, which can differ.

import (
	"errors"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

const (
	hostsTTL         = 15 * time.Second
	hostsHostTimeout = "8s"
	hostsExecTimeout = 20 * time.Second

	// ReadOnlyPeer is why an item seen only through an HTTP peer cannot be acted on.
	ReadOnlyPeer = "seen only through an HTTP peer, which is read-only: add that machine to lambe's hosts to act on it"
)

// hostQueue is one instance's work on another machine, as `lambe global --json` prints it.
type hostQueue struct {
	Host     string `json:"host"`
	StateDir string `json:"state_dir"`
	Instance string `json:"instance"`
	Machine  string `json:"machine"`
	Rows     []struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		Reason  string `json:"reason"`
		Blocked bool   `json:"blocked"`
	} `json:"rows"`
	Runs []struct {
		ID       string `json:"id"`
		Phase    string `json:"phase"`
		Workflow string `json:"workflow"`
	} `json:"runs"`
	NeedsHuman []struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
		Since  string `json:"since"`
	} `json:"needs_human"`
	Error     string `json:"error"`
	ErrorKind string `json:"error_kind"`
}

// remote reports an entry read over the transport: not this machine's, and not an HTTP peer's (which
// lambe lists under the peer's URL).
func (q hostQueue) remote() bool {
	return q.Host != "" && !strings.HasPrefix(q.StateDir, "http://") && !strings.HasPrefix(q.StateDir, "https://")
}

func hostsArgv(config string) []string {
	argv := []string{"global", "--json", "--all-hosts", "--timeout", hostsHostTimeout}
	if config != "" {
		argv = append(argv, "--config", config)
	}
	return argv
}

func isHostsArgv(a []string) bool {
	if len(a) != 5 && len(a) != 7 {
		return false
	}
	if a[0] != "global" || a[1] != "--json" || a[2] != "--all-hosts" || a[3] != "--timeout" || a[4] != hostsHostTimeout {
		return false
	}
	return len(a) == 5 || (a[5] == "--config" && a[6] != "")
}

// readHosts asks for every configured host, at most once per hostsTTL. No hosts, or a lambe without
// them, is simply nothing.
func (m *Module) readHosts(ctx context.Context) []hostQueue {
	bin := m.Bin()
	if m.o.Demo || bin == "" {
		return nil
	}
	cfg, _ := m.config()
	m.hostsMu.Lock() // one probe at a time; a second caller waits and shares the answer
	defer m.hostsMu.Unlock()
	stale := m.hostsStale.Swap(false)
	if !stale && !m.hostsAt.IsZero() && m.now().Sub(m.hostsAt) < hostsTTL {
		return m.hosts
	}
	out, exit, err := m.o.Runner.Run(core.WithExecTimeout(ctx, hostsExecTimeout), bin, hostsArgv(cfg)...)
	if unsettled(ctx, err) && ctx.Err() != nil {
		if stale { // the post-apply re-read has not happened yet
			m.hostsStale.Store(true)
		}
		return m.hosts
	}
	var all, got []hostQueue
	if err != nil || exit != 0 || json.Unmarshal(out, &all) != nil {
		// Hosts that answered before have not gone: say they were not read, not that they have no work.
		for _, q := range m.hosts {
			if !slices.ContainsFunc(got, func(g hostQueue) bool { return g.Host == q.Host }) {
				got = append(got, hostQueue{Host: q.Host, Error: "could not be read", ErrorKind: "read"})
			}
		}
	} else {
		for _, q := range all {
			if q.remote() {
				got = append(got, q)
			}
		}
	}
	m.hosts, m.hostsAt = got, m.now()
	return got
}

type hostMatchEntry struct {
	machine  string
	instance string
	sshHost  string
}

func matchesHostEntry(entries []hostMatchEntry, q *hostQueue) bool {
	for _, e := range entries {
		if strings.EqualFold(e.machine, q.Machine) &&
			(e.instance == "" || q.Instance == "" || e.instance == q.Instance) &&
			(e.sshHost == "" || e.sshHost == q.Host) {
			return true
		}
	}
	return false
}

// mergeHosts folds what the hosts reported into the view of local daemons and HTTP peers: one item per
// machine, instance and issue. An item of this machine stays local; a peer's item on a configured host
// becomes actionable through that host.
func mergeHosts(v *View, qs []hostQueue) {
	type at struct{ host, instance string }
	machines := make(map[string][]at, len(qs))
	var addRuns, addRows, addNeedsHuman int
	for i := range qs {
		q := &qs[i]
		if q.Error != "" {
			cleanHost := core.Sanitize(q.Host)
			v.Notes = append(v.Notes, "host "+cleanHost+": "+core.Sanitize(q.Error))
			if q.ErrorKind != "" && !slices.Contains(v.Offline, cleanHost) {
				v.Offline = append(v.Offline, cleanHost)
			}
			continue
		}
		if q.Machine != "" {
			k := strings.ToLower(q.Machine)
			machines[k] = append(machines[k], at{q.Host, q.Instance})
		}
		addRuns += len(q.Runs)
		addRows += len(q.Rows)
		addNeedsHuman += len(q.NeedsHuman)
	}
	// A peer's items on a configured host are sent through that host.
	claim := func(machine string, o *core.Origin) {
		if o.ReadOnly == "" {
			return
		}
		if m := machines[strings.ToLower(machine)]; len(m) > 0 {
			o.SSHHost, o.ReadOnly = m[0].host, ""
			if len(m) == 1 {
				o.Instance = m[0].instance
			}
		}
	}
	for i := range v.Snapshot.Runs {
		claim(v.Snapshot.Runs[i].Machine, &v.Snapshot.Runs[i].Origin)
	}
	for i := range v.Snapshot.NeedsHuman {
		claim(v.Snapshot.NeedsHuman[i].Machine, &v.Snapshot.NeedsHuman[i].Origin)
	}
	for i := range v.Queue.Rows {
		claim(v.Queue.Rows[i].Machine, &v.Queue.Rows[i].Origin)
	}

	var runIdx, rowIdx, nhIdx map[string][]hostMatchEntry
	if addRuns > 0 {
		runIdx = make(map[string][]hostMatchEntry, len(v.Snapshot.Runs)+addRuns)
		for i := range v.Snapshot.Runs {
			x := &v.Snapshot.Runs[i]
			runIdx[x.Issue] = append(runIdx[x.Issue], hostMatchEntry{x.Machine, x.Instance, x.Origin.SSHHost})
		}
	}
	if addRows > 0 {
		rowIdx = make(map[string][]hostMatchEntry, len(v.Queue.Rows)+addRows)
		for i := range v.Queue.Rows {
			x := &v.Queue.Rows[i]
			rowIdx[x.ID] = append(rowIdx[x.ID], hostMatchEntry{x.Machine, x.Instance, x.Origin.SSHHost})
		}
	}
	if addNeedsHuman > 0 {
		nhIdx = make(map[string][]hostMatchEntry, len(v.Snapshot.NeedsHuman)+addNeedsHuman)
		for i := range v.Snapshot.NeedsHuman {
			x := &v.Snapshot.NeedsHuman[i]
			nhIdx[x.Issue] = append(nhIdx[x.Issue], hostMatchEntry{x.Machine, x.Instance, x.Origin.SSHHost})
		}
	}

	for i := range qs {
		q := &qs[i]
		if q.Error != "" {
			continue
		}
		machine := q.Machine
		if machine == "" {
			machine = q.Host
		}
		origin := core.Origin{Instance: q.Instance, SSHHost: q.Host}
		for _, r := range q.Runs {
			if !matchesHostEntry(runIdx[r.ID], q) {
				v.Snapshot.Runs = append(v.Snapshot.Runs, Run{Issue: r.ID, State: string(core.RunRunning), Phase: r.Phase, Workflow: r.Workflow, Machine: machine, Origin: origin})
				runIdx[r.ID] = append(runIdx[r.ID], hostMatchEntry{machine, origin.Instance, origin.SSHHost})
			}
		}
		for _, r := range q.Rows {
			if !matchesHostEntry(rowIdx[r.ID], q) {
				v.Queue.Rows = append(v.Queue.Rows, QueueRow{ID: r.ID, Title: r.Title, Reason: r.Reason, Blocked: r.Blocked, Machine: machine, Origin: origin})
				rowIdx[r.ID] = append(rowIdx[r.ID], hostMatchEntry{machine, origin.Instance, origin.SSHHost})
			}
		}
		for _, n := range q.NeedsHuman {
			if !matchesHostEntry(nhIdx[n.ID], q) {
				v.Snapshot.NeedsHuman = append(v.Snapshot.NeedsHuman, NeedsHuman{Issue: n.ID, Reason: n.Reason, Since: n.Since, Machine: machine, Origin: origin})
				nhIdx[n.ID] = append(nhIdx[n.ID], hostMatchEntry{machine, origin.Instance, origin.SSHHost})
			}
		}
	}
	sanitizeView(v)
}

// ReadFleet is Read plus the configured hosts. With no daemon here, what the hosts report is the view.
func (m *Module) ReadFleet(ctx context.Context) (View, error) {
	var hosts []hostQueue
	done := make(chan struct{})
	go func() { defer close(done); hosts = m.readHosts(ctx) }()
	v, err := m.Read(ctx)
	<-done
	if len(hosts) == 0 {
		return v, err
	}
	if err != nil {
		v = View{}
		why := err
		if errors.Is(err, ErrNoDaemon) {
			why = m.trackerFailed(ctx)
		}
		if why != nil {
			v.Skipped, v.SkippedErr = 1, core.Sanitize(why.Error())
		} else {
			v.Notes = []string{core.Sanitize(err.Error())}
		}
	}
	mergeHosts(&v, hosts)
	return v, nil
}

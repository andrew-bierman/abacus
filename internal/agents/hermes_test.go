package agents

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Everything here is invented, in the shape of Hermes Agent's sessions table (see hermes.go).

func makeHermesDB(t *testing.T, ddl string, inserts ...string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "state.db")
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range append([]string{ddl}, inserts...) {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err, q)
		}
	}
	return p
}

const hermesDDL = `CREATE TABLE sessions (id TEXT PRIMARY KEY, source TEXT NOT NULL, model TEXT, parent_session_id TEXT,
	started_at REAL NOT NULL, ended_at REAL, input_tokens INTEGER DEFAULT 0, output_tokens INTEGER DEFAULT 0,
	cache_write_tokens INTEGER DEFAULT 0, cwd TEXT, git_branch TEXT, estimated_cost_usd REAL, actual_cost_usd REAL,
	title TEXT, last_activity_at REAL)`

func secs(d time.Duration) string { return strconv.FormatInt(now.Add(-d).Unix(), 10) }

func TestHermesReaderReadsAnImmutableDatabaseAndWritesNothing(t *testing.T) {
	p := makeHermesDB(t, hermesDDL,
		`INSERT INTO sessions VALUES ('a','cli','hermes-demo-1','',`+secs(time.Hour)+`,NULL,100,20,7,'/work/pear','feat/pears',0.5,0.25,'Tally the pears',`+secs(10*time.Second)+`)`,
		`INSERT INTO sessions (id, source, started_at, cwd) VALUES ('b','cli',`+secs(30*time.Minute)+`,'/work/barn')`,
		`INSERT INTO sessions (id, source, started_at, cwd) VALUES ('chat','telegram',`+secs(time.Minute)+`,NULL)`,
		`INSERT INTO sessions (id, source, started_at, cwd) VALUES ('empty','cli',`+secs(time.Minute)+`,'')`,
		`INSERT INTO sessions (id, source, started_at, cwd) VALUES ('old','cli',1000,'/work/attic')`,
	)
	before, _ := os.Stat(p)
	rows, err := readHermesDB(context.Background(), p, now.Add(-2*time.Hour), 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].ID != "a" || rows[1].ID != "b" {
		t.Fatalf("a window, only sessions with a directory, newest activity first: %+v", rows)
	}
	a := rows[0]
	if a.Model != "hermes-demo-1" || a.Title != "Tally the pears" || a.Input != 100 || a.CacheWrite != 7 || a.Branch != "feat/pears" || a.Cost == nil || *a.Cost != 0.25 || a.Ended || !a.Updated.Equal(now.Add(-10*time.Second)) {
		t.Fatalf("%+v", a)
	}
	if b := rows[1]; b.Cost != nil || b.Title != "" || b.Input != 0 || !b.Updated.Equal(now.Add(-30*time.Minute)) {
		t.Fatalf("nulls are unknown or empty, and a session with no activity stamp is dated by its start: %+v", b)
	}
	if after, _ := os.Stat(p); !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Fatal("the database changed")
	}
	if ents, _ := os.ReadDir(filepath.Dir(p)); len(ents) != 1 {
		t.Fatalf("reading created files next to the database: %v", ents)
	}
	if got, _ := readHermesDB(context.Background(), p, now.Add(-2*time.Hour), 1); len(got) != 1 {
		t.Fatal("the limit is honored")
	}
}

func TestHermesReaderToleratesMissingColumnsAndRefusesOtherFiles(t *testing.T) {
	p := makeHermesDB(t, `CREATE TABLE sessions (id TEXT, cwd TEXT, started_at REAL)`, `INSERT INTO sessions VALUES ('a','/work/x',`+secs(time.Minute)+`)`)
	rows, err := readHermesDB(context.Background(), p, now.Add(-time.Hour), 5)
	if err != nil || len(rows) != 1 || rows[0].Dir != "/work/x" || rows[0].Cost != nil {
		t.Fatalf("a layout with fewer columns costs fields, not the read: %v %+v", err, rows)
	}
	for name, ddl := range map[string]string{
		"no table":      `CREATE TABLE other (x INTEGER)`,
		"missing a key": `CREATE TABLE sessions (id TEXT, started_at REAL)`,
		"directory-ish": `CREATE TABLE sessions (id TEXT, dir TEXT, started_at REAL)`,
	} {
		if _, err := readHermesDB(context.Background(), makeHermesDB(t, ddl), now.Add(-time.Hour), 5); !errors.Is(err, errNoHermesSessions) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHermesTextColumnsAreBounded(t *testing.T) {
	big := strings.Repeat("x", 5000)
	p := makeHermesDB(t, hermesDDL, `INSERT INTO sessions (id, source, started_at, cwd, title, model) VALUES ('a','cli',`+secs(time.Minute)+`,'/w/`+big+`','`+big+`','`+big+`')`)
	rows, err := readHermesDB(context.Background(), p, now.Add(-time.Hour), 5)
	if err != nil || len(rows) != 1 {
		t.Fatal(err, rows)
	}
	if len(rows[0].Title) != 400 || len(rows[0].Model) != 400 || len(rows[0].Dir) != 1024 {
		t.Fatalf("title %d model %d dir %d", len(rows[0].Title), len(rows[0].Model), len(rows[0].Dir))
	}
}

func hermesLocal(rows func(path string) []hermesSession, fsys fstest.MapFS, procs []Proc) (*Local, *[]string) {
	var asked []string
	l := newLocal(fsys, procs, nil, nil)
	l.o.Hermes = func(_ context.Context, p string, _ time.Time, _ int) ([]hermesSession, error) {
		asked = append(asked, p)
		return rows(p), nil
	}
	return l, &asked
}

func TestLocalMatchesHermesSessionsAndSkipsHelpers(t *testing.T) {
	rows := func(p string) []hermesSession {
		if strings.Contains(p, "profiles") {
			return []hermesSession{{ID: "coder", Source: "cli", Dir: "/work/barn", Updated: now.Add(-20 * time.Second)}}
		}
		return []hermesSession{
			{ID: "live", Source: "cli", Title: "Tally", Model: "h-1", Dir: "/work/pear", Input: 100, Output: 20, CacheWrite: 5, Updated: now.Add(-20 * time.Second)},
			{ID: "sub", ParentID: "live", Source: "subagent", Dir: "/work/pear", Updated: now},
			{ID: "cron1", Source: "cron", Dir: "/work/pear", Updated: now},
			{ID: "old", ParentID: "", Source: "cli", Dir: "/work/attic", Updated: now.Add(-5 * time.Minute), Ended: true},
			{ID: "new", ParentID: "old", Source: "cli", Dir: "/work/attic", Updated: now.Add(-2 * time.Minute)},
			{ID: "ancient", Source: "cli", Dir: "/work/cellar", Updated: now.Add(-3 * time.Hour)},
		}
	}
	fsys := fstest.MapFS{
		"home/u/.hermes/state.db":                  file("x", time.Minute),
		"home/u/.hermes/profiles/coder/state.db":   file("x", time.Minute),
		"home/u/.hermes/profiles/nodb/config.yaml": file("x", time.Minute),
	}
	l, asked := hermesLocal(rows, fsys, []Proc{{PID: 5, PPID: 1, Name: "hermes", Cwd: "/work/pear", StartUnix: now.Add(-time.Hour).Unix()}})
	got, _, err := l.Agents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*asked, []string{"/home/u/.hermes/state.db", "/home/u/.hermes/profiles/coder/state.db"}) {
		t.Fatalf("databases asked: %v", *asked)
	}
	a := byPID(got, 5)
	if a.SessionID != "live" || a.State != core.AgentUnknown || a.Source != core.EvidenceTranscript || a.Tokens == nil || *a.Tokens != 125 || a.Task != "Tally" || a.ContextTokens != nil {
		t.Fatalf("%+v", a)
	}
	var rest []string
	for _, g := range got {
		if g.PID == 0 {
			rest = append(rest, g.SessionID+":"+string(g.State))
		}
	}
	slices.Sort(rest)
	// a subagent and a cron run are not agents; a session carried on into a child is the child; nothing past the window
	if !slices.Equal(rest, []string{"coder:stopped", "new:stopped"}) {
		t.Fatalf("%v", rest)
	}
}

func TestLocalHermesDatabaseGuards(t *testing.T) {
	asked := 0
	read := func(string) []hermesSession { asked++; return nil }
	// a directory or a pipe is not a database, and no database means no read at all
	l, _ := hermesLocal(read, fstest.MapFS{"home/u/.hermes/state.db/x": file("x", time.Minute)}, nil)
	if _, _, err := l.Agents(context.Background()); err != nil || asked != 0 {
		t.Fatalf("asked %d %v", asked, err)
	}
	// a read that fails is a note, and a file that is not a Hermes database is silent
	fsys := fstest.MapFS{"home/u/.hermes/state.db": file("x", time.Minute)}
	l = newLocal(fsys, nil, nil, nil)
	l.o.Hermes = func(context.Context, string, time.Time, int) ([]hermesSession, error) {
		return nil, errors.New("database disk image is malformed")
	}
	if _, _, err := l.Agents(context.Background()); err == nil || !strings.Contains(err.Error(), "Hermes session database could not be read") {
		t.Fatalf("%v", err)
	}
	l.o.Hermes = func(context.Context, string, time.Time, int) ([]hermesSession, error) {
		return nil, errNoHermesSessions
	}
	if _, _, err := l.Agents(context.Background()); err != nil {
		t.Fatalf("%v", err)
	}
}

type bigFS struct{ fstest.MapFS }

func (b bigFS) Stat(name string) (fs.FileInfo, error) {
	fi, err := b.MapFS.Stat(name)
	if err != nil || name != "home/u/.hermes/state.db" {
		return fi, err
	}
	return bigInfo{fi}, nil
}

type bigInfo struct{ fs.FileInfo }

func (bigInfo) Size() int64 { return maxHermesDB + 1 }

func TestHermesOversizedDatabaseIsANoteNotARead(t *testing.T) {
	read := false
	l := newLocal(nil, nil, nil, nil)
	l.o.FS = bigFS{fstest.MapFS{"home/u/.hermes/state.db": file("x", time.Minute)}}
	l.o.Hermes = func(context.Context, string, time.Time, int) ([]hermesSession, error) { read = true; return nil, nil }
	if _, _, err := l.Agents(context.Background()); read || err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("read=%v err=%v", read, err)
	}
}

// Without the messages Hermes cannot tell a turn in progress from a finished one (its last-activity stamp
// moves on every reply), so a session that has not ended is never called running.
func TestHermesUnendedSessionIsNeverRunning(t *testing.T) {
	if s := (hermesSession{Ended: true}).asSession(); inferState(s, now) != core.AgentIdle {
		t.Fatal("an ended session is idle")
	}
	for _, age := range []time.Duration{time.Second, 2 * time.Minute, time.Hour} {
		if got := inferState((hermesSession{Updated: now.Add(-age)}).asSession(), now); got != core.AgentUnknown {
			t.Errorf("age %v: %v", age, got)
		}
	}
}

// The helper and child rows are dropped inside SQLite, so they cannot use up the row limit.
func TestHermesLimitIsAppliedAfterHelpersAreDropped(t *testing.T) {
	inserts := []string{`INSERT INTO sessions (id, source, started_at, cwd, last_activity_at) VALUES ('real','cli',` + secs(time.Hour) + `,'/work/pear',` + secs(30*time.Minute) + `)`}
	for i, src := range []string{"cron", "subagent", "kanban", "cron", "subagent", "kanban"} {
		inserts = append(inserts, `INSERT INTO sessions (id, source, started_at, cwd, last_activity_at) VALUES ('h`+strconv.Itoa(i)+`','`+src+`',`+secs(time.Hour)+`,'/work/pear',`+secs(time.Duration(i)*time.Second)+`)`)
	}
	p := makeHermesDB(t, hermesDDL, inserts...)
	rows, err := readHermesDB(context.Background(), p, now.Add(-2*time.Hour), 2)
	if err != nil || len(rows) != 1 || rows[0].ID != "real" {
		t.Fatalf("%v %+v", err, rows)
	}
}

func TestHermesProfileListingIsBounded(t *testing.T) {
	fsys := fstest.MapFS{"home/u/.hermes/state.db": file("x", time.Minute)}
	for i := 0; i < 300; i++ {
		fsys["home/u/.hermes/profiles/p"+strconv.Itoa(1000+i)+"/state.db"] = file("x", time.Minute)
	}
	l, asked := hermesLocal(func(string) []hermesSession { return nil }, fsys, nil)
	if _, _, err := l.Agents(context.Background()); err != nil || len(*asked) > maxHermesProfs+1 {
		t.Fatalf("%d databases opened: %v", len(*asked), err)
	}
}

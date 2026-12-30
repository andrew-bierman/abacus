package agents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// Hermes Agent (NousResearch/hermes-agent) keeps its sessions in a SQLite database, ~/.hermes/state.db, one
// per profile (~/.hermes/profiles/<name>/state.db); the table layout is persistence/sqlite/_schema_ddl.py and
// its developer guide's session-storage page. The gateway is the only writer and the file is in WAL mode, so
// like OpenCode's database it is opened read-only and immutable (nothing is written next to it, at the price
// that rows still in the write-ahead log are not seen until a checkpoint: a live session can lag). Sessions with no directory (a messaging gateway's) are not
// agents of this machine's terminals. A home moved by HERMES_HOME is not looked at.

// hermesSession is one row of a Hermes sessions table, as far as this build reads it.
type hermesSession struct {
	ID, ParentID, Source, Title, Model, Dir, Branch string
	Input, Output, CacheWrite                       int64
	Cost                                            *float64
	Updated                                         time.Time
	Ended                                           bool
}

// hermesReader reads the sessions of one database file updated at or after since, newest first, at most limit.
// It is injected so tests never open a real database.
type hermesReader func(ctx context.Context, dbPath string, since time.Time, limit int) ([]hermesSession, error)

var errNoHermesSessions = errors.New("no sessions table in the Hermes database")

var (
	hermesRequired = []string{"id", "cwd", "started_at"}
	hermesOptional = map[string]string{ // column -> the value used when it is absent or null
		"parent_session_id": "''", "source": "''", "title": "''", "model": "''", "git_branch": "''",
		"input_tokens": "0", "output_tokens": "0", "cache_write_tokens": "0", "last_activity_at": "0", "ended_at": "0",
	}
	hermesText  = map[string]int{"parent_session_id": 200, "source": 60, "title": 400, "model": 400, "git_branch": 200}
	hermesOrder = []string{"parent_session_id", "source", "title", "model", "git_branch", "input_tokens", "output_tokens", "cache_write_tokens", "last_activity_at", "ended_at"}
)

func readHermesDB(ctx context.Context, dbPath string, since time.Time, limit int) ([]hermesSession, error) {
	u := url.URL{Scheme: "file", Path: dbPath, RawQuery: "mode=ro&immutable=1&_pragma=query_only(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	have, err := tableColumns(ctx, db, "sessions")
	if err != nil {
		if errors.Is(err, errNoOpenCodeSessions) {
			return nil, errNoHermesSessions
		}
		return nil, err
	}
	for _, c := range hermesRequired {
		if !have[c] {
			return nil, errNoHermesSessions
		}
	}
	sel := []string{"substr(CAST(id AS TEXT), 1, 200)", "substr(CAST(cwd AS TEXT), 1, 1024)", "CAST(started_at AS REAL)"}
	for _, c := range hermesOrder {
		switch {
		case have[c] && hermesText[c] > 0:
			sel = append(sel, fmt.Sprintf("substr(CAST(COALESCE(%s, %s) AS TEXT), 1, %d)", c, hermesOptional[c], hermesText[c]))
		case have[c]:
			sel = append(sel, "CAST(COALESCE("+c+", "+hermesOptional[c]+") AS REAL)")
		default:
			sel = append(sel, hermesOptional[c])
		}
	}
	cost := "NULL"
	switch {
	case have["actual_cost_usd"] && have["estimated_cost_usd"]:
		cost = "COALESCE(actual_cost_usd, estimated_cost_usd)"
	case have["estimated_cost_usd"]:
		cost = "estimated_cost_usd"
	case have["actual_cost_usd"]:
		cost = "actual_cost_usd"
	}
	activity := "CAST(started_at AS REAL)"
	if have["last_activity_at"] {
		activity = "CAST(COALESCE(NULLIF(last_activity_at, 0), started_at) AS REAL)"
	}
	// Every name interpolated above comes from the fixed lists in this file, never from the database.
	// helper sessions are dropped here, not after the read, so they cannot use up the row limit
	helpers := ""
	if have["source"] {
		helpers = " AND COALESCE(source, '') NOT IN ('subagent', 'cron', 'kanban')"
	}
	q := "SELECT " + strings.Join(sel, ", ") + ", " + cost + " FROM sessions WHERE cwd IS NOT NULL AND cwd <> ''" + helpers + " AND " + activity + " >= ? ORDER BY " + activity + " DESC LIMIT ?"
	rows, err := db.QueryContext(ctx, q, float64(since.Unix()), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []hermesSession
	if limit > 0 {
		out = make([]hermesSession, 0, min(limit, 64))
	}
	for rows.Next() {
		var s hermesSession
		var started, last, ended float64
		var input, output, cacheWrite float64
		var c sql.NullFloat64
		var id, dir sql.NullString
		if err := rows.Scan(&id, &dir, &started, &s.ParentID, &s.Source, &s.Title, &s.Model, &s.Branch, &input, &output, &cacheWrite, &last, &ended, &c); err != nil {
			return nil, err
		}
		s.ID, s.Dir = id.String, dir.String
		s.Input, s.Output, s.CacheWrite = int64(input), int64(output), int64(cacheWrite)
		ts := started
		if last > 0 {
			ts = last
		}
		s.Updated, s.Ended = time.Unix(int64(ts), 0), ended > 0
		if c.Valid {
			v := c.Float64
			s.Cost = &v
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (h hermesSession) asSession() session {
	s := session{ID: h.ID, Cwd: h.Dir, Model: h.Model, Task: h.Title, Branch: h.Branch, ModTime: h.Updated, Cost: h.Cost}
	if t := tok(h.Input) + tok(h.Output) + tok(h.CacheWrite); t > 0 {
		s.Tokens = &t
	}
	// Hermes stamps last_activity on every reply, and no message is read, so a session that has not ended
	// cannot be told from one mid-turn: it stays unknown rather than being called running.
	if h.Ended {
		s.End = endDone
	}
	return s
}

const (
	hermesWindow   = 7 * 24 * time.Hour
	maxHermesDB    = 2 << 30
	maxHermesProfs = 8
)

// hermesDBs are the default profile's database and those of the named profiles under it.
func (l *Local) hermesDBs() []string {
	out := []string{l.hermesDB()}
	profiles := path.Join(path.Dir(l.hermesDB()), "profiles")
	var ents []fs.DirEntry
	if f, err := l.o.FS.Open(profiles); err == nil { // a bounded listing: a folder of thousands is not read whole
		if d, ok := f.(fs.ReadDirFile); ok {
			ents, _ = d.ReadDir(4 * maxHermesProfs)
		}
		f.Close()
	}
	for _, e := range ents {
		if len(out) > maxHermesProfs {
			break
		}
		if e.IsDir() {
			out = append(out, path.Join(profiles, e.Name(), "state.db"))
		}
	}
	return out
}

// hermesSessionsFor reads the Hermes databases that exist: regular files only, bounded to the newest rows. A
// database this build cannot read is a note, not a failure.
func (l *Local) hermesSessionsFor(ctx context.Context, sc *scan, now time.Time) map[string][]session {
	out := map[string][]session{}
	if l.o.FS == nil {
		return out
	}
	var rows []hermesSession
	read := false
	for _, name := range l.hermesDBs() {
		fi, err := fs.Stat(l.o.FS, name)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if fi.Size() > maxHermesDB {
			sc.notes = append(sc.notes, "a Hermes session database is too large to read")
			continue
		}
		read = true
		rs, err := l.o.Hermes(ctx, "/"+name, now.Add(-hermesWindow), 50)
		if err != nil {
			if !errors.Is(err, errNoHermesSessions) {
				sc.notes = append(sc.notes, "a Hermes session database could not be read: "+core.CleanAgentText(err.Error(), 120))
			}
			continue
		}
		rows = append(rows, rs...)
	}
	if read {
		sc.dirs = append(sc.dirs, "Hermes")
	}
	// A subagent, cron or kanban session is not an agent of its own; a session that a compression carried on
	// into a child is the child.
	var parents map[string]bool
	for _, r := range rows {
		if r.ParentID != "" && !hermesHelper(r.Source) {
			if parents == nil {
				parents = make(map[string]bool)
			}
			parents[r.ParentID] = true
		}
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Updated.After(rows[j].Updated) })
	for _, r := range rows {
		if r.Dir == "" || hermesHelper(r.Source) || parents[r.ID] {
			continue
		}
		sc.sessionFiles++
		s := r.asSession()
		out[s.Cwd] = append(out[s.Cwd], s)
	}
	return out
}

func hermesHelper(source string) bool {
	return source == "subagent" || source == "cron" || source == "kanban"
}

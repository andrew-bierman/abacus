package rex

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/andrew-bierman/abacus/internal/core"
)

// TestRealRemoteHost runs the workspace read against a real Rex server on another machine. It is
// skipped unless ABACUS_REX_REAL_HOST (a host rex -S accepts) and ABACUS_REX_REAL_ITEM (the id of a
// task that has a session or tab named for it there) are set; ABACUS_REX_REAL_FROM_REX=1 allows the host
// through the labels Rex keeps instead of the list. It only reads.
func TestRealRemoteHost(t *testing.T) {
	host, id := os.Getenv("ABACUS_REX_REAL_HOST"), os.Getenv("ABACUS_REX_REAL_ITEM")
	if host == "" || id == "" {
		t.Skip("set ABACUS_REX_REAL_HOST and ABACUS_REX_REAL_ITEM to run against a real Rex host")
	}
	o := Options{Hosts: []string{host}, CallTimeout: 10 * time.Second, Hostname: func() string { return "not-this-machine" }}
	if os.Getenv("ABACUS_REX_REAL_FROM_REX") == "1" { // the ABACUS_REX_HOSTS=@rex path: labels Rex keeps
		o.Hosts, o.HostsFromRex = nil, true
	}
	m := New(o)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if d := m.Detect(ctx); d.State != core.Ready {
		t.Fatalf("rex not usable: %+v", d)
	}
	rep, err := m.Workspace(ctx, []core.WorkspaceItem{{Kind: core.WorkspaceTask, ID: id, Host: host}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("state=%s reason=%q placements=%+v", rep.State, rep.Reason, rep.Placements)
	if rep.State != core.Connected || len(rep.Placements) != 1 || rep.Placements[0].Session == "" {
		t.Fatalf("not placed on %s: %+v", host, rep)
	}
}

package acceptance

import (
	"net/http/httptest"
	"os"

	"github.com/Dawil/draiver/internal/store"
	"github.com/Dawil/draiver/internal/web"
)

// The drv-039 ledger-board steps that lived here are gone with the ledger type
// (drv-075). seedLedgerBoard stays: it is the shared "live board over a root you
// build" fixture other features use.

// seedLedgerBoard stands up a real board over a fresh data root carrying the
// tickets build writes (addTypedTicket / cbAppend from steps_codebase.go fit) and
// returns a *board pointing at the live internal/web server. Everything is
// registered for cleanup on the World.
func seedLedgerBoard(w *World, build func(root store.Root, repo string) error) (*board, error) {
	dir, err := os.MkdirTemp("", "acc-cbweb-")
	if err != nil {
		return nil, err
	}
	w.defer_(func() { os.RemoveAll(dir) })
	root := store.Root{Dir: dir}
	if err := build(root, dir); err != nil {
		return nil, err
	}
	srv, err := web.New(root)
	if err != nil {
		return nil, err
	}
	ts := httptest.NewServer(srv.Handler())
	w.defer_(ts.Close)
	return &board{root: root, wd: dir, srv: ts}, nil
}

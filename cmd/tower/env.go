package main

import (
	"os"
	"strconv"
	"time"

	"github.com/AmmarAlGhifary/control-tower/internal/adapter"
	"github.com/AmmarAlGhifary/control-tower/internal/agents"
	"github.com/AmmarAlGhifary/control-tower/internal/deliver"
	"github.com/AmmarAlGhifary/control-tower/internal/identity"
	"github.com/AmmarAlGhifary/control-tower/internal/mailbox"
	"github.com/AmmarAlGhifary/control-tower/internal/proc"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

// Exit codes for send and reply.
const (
	exitQueued  = 2
	exitUnknown = 3
	exitLimited = 4
)

// exitError ends the command with a specific exit code; an empty msg prints nothing.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

// env is a snapshot of tmux, the process table and the state directory for one command.
type env struct {
	tmux   tmux.Server
	panes  []tmux.Pane
	agents []agents.Agent
	store  *mailbox.Store
	me     identity.Sender
}

func loadEnv() (*env, error) {
	srv := tmux.FromEnv()
	panes, err := srv.Panes()
	if err != nil {
		return nil, err
	}
	tbl, err := proc.Snapshot()
	if err != nil {
		return nil, err
	}
	dir, err := mailbox.DefaultDir()
	if err != nil {
		return nil, err
	}
	store, err := mailbox.Open(dir)
	if err != nil {
		return nil, err
	}
	live := make(map[string]int, len(panes))
	for _, p := range panes {
		live[p.ID] = p.PID
	}
	spawned := map[string]agents.Spawned{}
	for pane, m := range store.Agents(live) {
		spawned[pane] = agents.Spawned{Name: m.Name, Kind: m.Kind, SpawnedBy: m.SpawnedBy}
	}
	found := agents.Detect(panes, tbl, proc.Args, spawned)
	e := &env{
		tmux: srv, panes: panes, agents: found, store: store,
		me: identity.Identify(tbl.Ancestors(os.Getpid()), panes, found, identity.HasControllingTTY()),
	}
	filled, err := store.Reconcile(live, e.targets())
	if err != nil {
		return nil, err
	}
	// Messages that waited for an agent by name go out as soon as any tower command sees it.
	for _, pane := range filled {
		for _, a := range found {
			if a.Pane.ID == pane && pane != e.me.Pane.ID {
				_, _ = e.deliverer(a.Kind).Flush(a.Pane)
			}
		}
	}
	return e, nil
}

func (e *env) targets() []mailbox.Target {
	out := make([]mailbox.Target, len(e.agents))
	for i, a := range e.agents {
		out[i] = mailbox.Target{Pane: a.Pane.ID, PID: a.Pane.PID, Name: a.Name}
	}
	return out
}

func (e *env) deliverer(kind string) deliver.Deliverer {
	return newDeliverer(e.tmux, e.store, kind)
}

func newDeliverer(srv tmux.Server, store *mailbox.Store, kind string) deliver.Deliverer {
	ad := adapter.ForKind(kind)
	if ms, err := strconv.Atoi(os.Getenv("TOWER_QUIET_MS")); err == nil && ms > 0 {
		ad.Quiet = time.Duration(ms) * time.Millisecond
	}
	return deliver.Deliverer{Tmux: srv, Store: store, Adapter: ad}
}

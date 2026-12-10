package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/AmmarAlGhifary/control-tower/internal/adapter"
	"github.com/AmmarAlGhifary/control-tower/internal/agents"
	"github.com/AmmarAlGhifary/control-tower/internal/deliver"
	"github.com/AmmarAlGhifary/control-tower/internal/mailbox"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

const (
	courierPoll = 500 * time.Millisecond
	courierLife = 30 * time.Minute
)

func newStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:       "status idle|busy",
		Short:     "Record this agent's turn state (run by its turn hooks)",
		Hidden:    true,
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{mailbox.StateIdle, mailbox.StateBusy},
		RunE: func(_ *cobra.Command, args []string) error {
			if args[0] != mailbox.StateIdle && args[0] != mailbox.StateBusy {
				return fmt.Errorf("want idle or busy, got %q", args[0])
			}
			h, err := openHookPane()
			if err != nil || h == nil {
				return quietHookError(err)
			}
			return quietHookError(h.store.SetStatus(h.pane, h.pid, args[0]))
		},
	}
}

// hookInbox runs at the end of an agent's turn: it marks the agent idle and, when messages wait,
// hands them over as the reason of a block decision so the agent keeps working on them. With an
// empty inbox it prints nothing and the turn ends.
func hookInbox(out io.Writer, kind string) error {
	ad := adapter.ForKind(kind)
	if !ad.HasHooks() {
		return fmt.Errorf("agent kind %s has no turn hooks", kind)
	}
	h, err := openHookPane()
	if err != nil || h == nil {
		return quietHookError(err)
	}
	unlock, err := h.store.LockPane(h.pane)
	if err != nil {
		return quietHookError(err)
	}
	defer unlock()
	if err := h.store.SetStatus(h.pane, h.pid, mailbox.StateIdle); err != nil {
		return quietHookError(err)
	}
	var got []mailbox.Message
	for _, m := range h.store.Unread(h.pane) {
		if h.store.Claim(h.pane, m.ID) {
			got = append(got, m)
		}
	}
	if len(got) == 0 {
		return nil
	}
	text, err := ad.HookOutput(deliver.FormatAll(got))
	if err != nil {
		return err
	}
	_ = h.store.SetStatus(h.pane, h.pid, mailbox.StateBusy)
	fmt.Fprintln(out, text)
	return nil
}

type hookPane struct {
	store *mailbox.Store
	pane  string
	pid   int
}

// openHookPane finds the pane a hook runs in from $TMUX_PANE; nil outside tmux.
func openHookPane() (*hookPane, error) {
	pane := os.Getenv("TMUX_PANE")
	if pane == "" {
		return nil, nil
	}
	dir, err := mailbox.DefaultDir()
	if err != nil {
		return nil, err
	}
	store, err := mailbox.Open(dir)
	if err != nil {
		return nil, err
	}
	pid, err := tmux.FromEnv().PanePID(pane)
	if err != nil {
		return nil, err
	}
	return &hookPane{store: store, pane: pane, pid: pid}, nil
}

// quietHookError reports a hook failure on stderr but exits 0, so a tower problem never blocks
// or breaks the agent's turn.
func quietHookError(err error) error {
	if err != nil {
		fmt.Fprintln(os.Stderr, "tower:", err)
	}
	return nil
}

func newCourierCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "courier <pane> <pid> <kind> <msg-id>",
		Short:  "Deliver a pane's queued messages once it is idle (started by send)",
		Hidden: true,
		Args:   cobra.ExactArgs(4),
		RunE: func(_ *cobra.Command, args []string) error {
			pid, err := strconv.Atoi(args[1])
			if err != nil {
				return err
			}
			return runCourier(tmux.Pane{ID: args[0], PID: pid}, args[2], args[3])
		},
	}
}

// startCourier starts a detached tower courier for target's queued messages.
func startCourier(target agents.Agent, id string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "courier", target.Pane.ID, strconv.Itoa(target.Pane.PID), target.Kind, id)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// runCourier retries delivery to pane every courierPoll until its inbox is empty, the pane is gone,
// or courierLife passes. Only one courier works on a pane; others exit at once.
func runCourier(pane tmux.Pane, kind, id string) error {
	dir, err := mailbox.DefaultDir()
	if err != nil {
		return err
	}
	store, err := mailbox.Open(dir)
	if err != nil {
		return err
	}
	srv := tmux.FromEnv()
	d := newDeliverer(srv, store, kind)
	deadline := time.Now().Add(courierLife)
	for len(store.Unread(pane.ID)) > 0 && time.Now().Before(deadline) {
		release, ok, err := store.CourierLock(pane.ID, id)
		if err != nil || !ok {
			return err
		}
		err = courierLoop(srv, store, d, pane, deadline)
		release()
		if errors.Is(err, errPaneGone) {
			return nil
		}
		if err != nil {
			return err
		}
		// A send that queued while this courier held the lock started no courier of its own.
	}
	return nil
}

func courierLoop(srv tmux.Server, store *mailbox.Store, d deliver.Deliverer, pane tmux.Pane, deadline time.Time) error {
	for ; time.Now().Before(deadline); time.Sleep(courierPoll) {
		if len(store.Unread(pane.ID)) == 0 {
			return nil
		}
		live, err := livePane(srv, pane)
		if err != nil {
			return err
		}
		if _, err := d.Flush(live); err != nil {
			fmt.Fprintln(os.Stderr, "tower courier:", err)
		}
	}
	return nil
}

var errPaneGone = errors.New("pane is gone")

// livePane returns pane as tmux lists it now, or errPaneGone when it closed or its id was reused.
func livePane(srv tmux.Server, pane tmux.Pane) (tmux.Pane, error) {
	panes, err := srv.Panes()
	if err != nil {
		return pane, err
	}
	for _, p := range panes {
		if p.ID == pane.ID && (pane.PID == 0 || p.PID == pane.PID) {
			return p, nil
		}
	}
	return pane, errPaneGone
}

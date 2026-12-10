// Package deliver types queued messages into an agent's pane once it is idle.
package deliver

import (
	"fmt"
	"strings"
	"time"

	"github.com/AmmarAlGhifary/control-tower/internal/adapter"
	"github.com/AmmarAlGhifary/control-tower/internal/mailbox"
	"github.com/AmmarAlGhifary/control-tower/internal/sanitize"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

// typingWindow is how recently a user's key press blocks a paste into the pane they look at.
const typingWindow = 2 * time.Second

// State is whether a pane can take a paste now.
type State string

// States returned by Check.
const (
	Idle    State = "idle"
	Busy    State = "busy"
	Blocked State = "blocked" // a permission prompt is open or the user is typing
)

// Check is a pane's state and why.
type Check struct {
	State State
	Why   string
}

// Deliverer pastes messages into panes.
type Deliverer struct {
	Tmux    tmux.Server
	Store   *mailbox.Store
	Adapter adapter.Adapter // Quiet is the time the screen must stay unchanged to count as idle
}

// Flush pastes every unread message for pane, oldest first, if the pane is idle. It returns
// the ids it delivered. Only one process delivers to a pane at a time, and a message is
// pasted only by the process that claimed it.
func (d Deliverer) Flush(pane tmux.Pane) ([]string, error) {
	unlock, err := d.Store.LockPane(pane.ID)
	if err != nil {
		return nil, err
	}
	defer unlock()

	if len(d.Store.Unread(pane.ID)) == 0 {
		return nil, nil
	}
	c, err := d.Check(pane)
	if err != nil || c.State != Idle {
		return nil, err
	}
	var won []mailbox.Message
	for _, m := range d.Store.Unread(pane.ID) {
		if d.Store.Claim(pane.ID, m.ID) {
			won = append(won, m)
		}
	}
	if len(won) == 0 {
		return nil, nil
	}
	if pane.InMode {
		_ = d.Tmux.LeaveMode(pane.ID)
	}
	if err := d.Tmux.Paste(pane.ID, d.Adapter.Flatten(FormatAll(won)), d.Adapter.SubmitDelay, true); err != nil {
		for _, m := range won {
			d.Store.Unclaim(pane.ID, m.ID)
		}
		return nil, err
	}
	ids := make([]string, len(won))
	for i, m := range won {
		ids[i] = m.ID
	}
	return ids, nil
}

// Idle reports whether the pane can take a paste now.
func (d Deliverer) Idle(pane tmux.Pane) (bool, error) {
	c, err := d.Check(pane)
	return err == nil && c.State == Idle, err
}

// Check decides whether a pane can take a paste, most reliable signal first: a permission prompt
// or the user typing blocks it; then the state the agent's turn hooks reported (a busy that went
// stale on a quiet, ready screen counts as idle); without hooks, a screen that stays unchanged for
// the quiet period and shows the agent's empty prompt.
func (d Deliverer) Check(pane tmux.Pane) (Check, error) {
	before, err := d.Tmux.Capture(pane.ID, 0)
	if err != nil {
		return Check{}, err
	}
	if c, blocked := d.blocked(pane.ID, before); blocked {
		return c, nil
	}
	st, hooked := d.Store.GetStatus(pane.ID, pane.PID)
	if hooked && st.State == mailbox.StateIdle {
		return Check{Idle, "turn ended (hook)"}, nil
	}
	stale := hooked && d.Adapter.StaleBusy > 0 && time.Since(st.At) >= d.Adapter.StaleBusy
	if hooked && !stale {
		return Check{Busy, "turn running (hook)"}, nil
	}
	time.Sleep(d.Adapter.Quiet)
	after, err := d.Tmux.Capture(pane.ID, 0)
	if err != nil {
		return Check{}, err
	}
	if before != after {
		return Check{Busy, "screen changing"}, nil
	}
	if c, blocked := d.blocked(pane.ID, after); blocked {
		return c, nil
	}
	if !d.Adapter.IsReady(after) {
		return Check{Busy, "not at its prompt"}, nil
	}
	if stale {
		return Check{Idle, "hook busy went stale"}, nil
	}
	return Check{Idle, "screen quiet"}, nil
}

func (d Deliverer) blocked(pane, screen string) (Check, bool) {
	if p := d.Adapter.Blocking(screen); p != "" {
		return Check{Blocked, "prompt on screen: " + p}, true
	}
	if d.Tmux.RecentInput(pane, typingWindow) {
		return Check{Blocked, "user is typing"}, true
	}
	return Check{}, false
}

// FormatAll renders several messages as one prompt, each with its own header.
func FormatAll(msgs []mailbox.Message) string {
	parts := make([]string, len(msgs))
	for i, m := range msgs {
		parts[i] = Format(m)
	}
	return strings.Join(parts, "\n\n")
}

const primerTail = "\nOther agents: tower ps. Message one: tower send <name> \"<message>\""

// Format renders one message with a header naming its sender and how to reply.
func Format(m mailbox.Message) string {
	from := sanitize.String(m.From)
	var who string
	switch m.Sender {
	case "agent":
		who = from + " (agent, not the user)"
	case "user":
		who = "the user (from the user)"
	default:
		who = "an unverified sender (unverified sender)"
	}
	what := "message"
	if m.Task {
		what = "task"
	}
	header := fmt.Sprintf("[tower] %s from %s · id %s", what, who, m.ID)
	if m.ReplyTo != "" {
		header += " · reply to " + m.ReplyTo
	}
	out := header + "\n" + strings.TrimRight(sanitize.String(m.Body), "\n")
	reply := fmt.Sprintf("Reply with: tower reply %s \"<message>\"", m.ID)
	switch {
	case m.Task && m.Sender == "agent":
		out += "\n---\nYou were started by tower. " + reply + primerTail
	case m.Task:
		out += "\n---\nYou were started by tower; answer the user in your own output." + primerTail
	case m.Sender == "agent":
		out += "\n---\n" + reply
	}
	return out
}

// Package deliver types queued messages into an agent's pane once it is idle.
package deliver

import (
	"fmt"
	"strings"
	"time"

	"github.com/AmmarAlGhifary/control-tower/internal/mailbox"
	"github.com/AmmarAlGhifary/control-tower/internal/sanitize"
	"github.com/AmmarAlGhifary/control-tower/internal/tmux"
)

// Deliverer pastes messages into panes.
type Deliverer struct {
	Tmux        tmux.Server
	Store       *mailbox.Store
	Quiet       time.Duration // the screen must stay unchanged this long to count as idle
	SubmitDelay time.Duration // between the paste and Enter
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
	idle, err := d.Idle(pane.ID)
	if err != nil || !idle {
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
	if err := d.Tmux.Paste(pane.ID, FormatAll(won), d.SubmitDelay, true); err != nil {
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

// Idle reports whether the pane's screen stays unchanged for the quiet period.
func (d Deliverer) Idle(pane string) (bool, error) {
	before, err := d.Tmux.Capture(pane, 0)
	if err != nil {
		return false, err
	}
	time.Sleep(d.Quiet)
	after, err := d.Tmux.Capture(pane, 0)
	return err == nil && before == after, err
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

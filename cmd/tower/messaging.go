package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/AmmarAlGhifary/control-tower/internal/agents"
	"github.com/AmmarAlGhifary/control-tower/internal/deliver"
	"github.com/AmmarAlGhifary/control-tower/internal/identity"
	"github.com/AmmarAlGhifary/control-tower/internal/mailbox"
)

const sendExitCodes = `Exit codes: 0 delivered, 2 queued (target busy or not running yet), 3 unknown target,
4 rate limited (more than 20 messages a minute to one agent), 1 other error.`

const (
	rateLimit  = 20
	rateWindow = time.Minute
)

func newSendCmd() *cobra.Command {
	var replyTo string
	c := &cobra.Command{
		Use:   `send <name> "<msg>"|-`,
		Short: "Send a message to an agent (- reads the message from stdin)",
		Long: "Send a message to an agent by name, unique name prefix or pane id (%17).\n" +
			"A busy agent gets it later; a name with no live agent gets it when one appears.\n\n" + sendExitCodes,
		Example: `  tower send dev "Run the tests and report back"
  git diff | tower send reviewer -`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := readBody(args[1], cmd.InOrStdin())
			if err != nil {
				return err
			}
			e, err := loadEnv()
			if err != nil {
				return err
			}
			return e.send(cmd.OutOrStdout(), args[0], body, replyTo)
		},
	}
	c.Flags().StringVar(&replyTo, "reply-to", "", "id of the message this one answers")
	return c
}

func newReplyCmd() *cobra.Command {
	return &cobra.Command{
		Use:     `reply <id> "<msg>"|-`,
		Short:   "Reply to whoever sent message <id> (any unique prefix of the id)",
		Long:    "Reply to the sender of a message, threaded to it.\n\n" + sendExitCodes,
		Example: `  tower reply 01JF8Z3K "Done: 3 commits on feat/req-1"`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := readBody(args[1], cmd.InOrStdin())
			if err != nil {
				return err
			}
			e, err := loadEnv()
			if err != nil {
				return err
			}
			orig, err := e.store.Find(args[0])
			if err != nil {
				return &exitError{exitUnknown, fmt.Sprintf("%v: %s", err, args[0])}
			}
			if orig.Sender != identity.Agent {
				return &exitError{exitUnknown, fmt.Sprintf("message %s came from %s, not an agent; there is no one to reply to", orig.ID, orig.From)}
			}
			return e.send(cmd.OutOrStdout(), e.replyAddress(orig), body, orig.ID)
		},
	}
}

func newPsCmd() *cobra.Command {
	var asJSON bool
	c := &cobra.Command{
		Use:   "ps",
		Short: "List agents in tmux",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			e, err := loadEnv()
			if err != nil {
				return err
			}
			rows := e.psRows()
			if asJSON {
				enc := json.NewEncoder(cmd.OutOrStdout())
				enc.SetIndent("", "  ")
				return enc.Encode(rows)
			}
			e.printPs(cmd.OutOrStdout(), rows)
			return nil
		},
	}
	c.Flags().BoolVar(&asJSON, "json", false, "print JSON")
	return c
}

func newInboxCmd() *cobra.Command {
	var peek bool
	var hook string
	c := &cobra.Command{
		Use:   "inbox",
		Short: "Print this agent's unread messages and mark them delivered",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if hook != "" {
				return hookInbox(cmd.OutOrStdout(), hook)
			}
			e, err := loadEnv()
			if err != nil {
				return err
			}
			if e.me.Pane.ID == "" {
				return errors.New("not running inside a tmux pane, so there is no inbox")
			}
			var got []mailbox.Message
			for _, m := range e.store.Unread(e.me.Pane.ID) {
				if peek || e.store.Claim(e.me.Pane.ID, m.ID) {
					got = append(got, m)
				}
			}
			if len(got) > 0 {
				fmt.Fprintln(cmd.OutOrStdout(), deliver.FormatAll(got))
			}
			return nil
		},
	}
	c.Flags().BoolVar(&peek, "peek", false, "print without marking delivered")
	c.Flags().StringVar(&hook, "hook", "", "print in this agent kind's hook output format")
	return c
}

func newLogCmd() *cobra.Command {
	var follow bool
	var with string
	c := &cobra.Command{
		Use:   "log",
		Short: "Show message history",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			dir, err := mailbox.DefaultDir()
			if err != nil {
				return err
			}
			store, err := mailbox.Open(dir)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			show := func(msgs []mailbox.Message) {
				for _, m := range msgs {
					if with == "" || strings.EqualFold(m.From, with) || strings.EqualFold(m.To, with) {
						printLogLine(out, m)
					}
				}
			}
			show(store.Log())
			if !follow {
				return nil
			}
			var off int64
			if fi, err := os.Stat(store.LogPath()); err == nil {
				off = fi.Size()
			}
			for {
				time.Sleep(500 * time.Millisecond)
				var msgs []mailbox.Message
				msgs, off = mailbox.ReadLogFrom(store.LogPath(), off)
				show(msgs)
			}
		},
	}
	c.Flags().BoolVarP(&follow, "follow", "f", false, "keep printing new messages")
	c.Flags().StringVar(&with, "with", "", "only messages to or from this name")
	return c
}

func maxPerMinute() int {
	if n, err := strconv.Atoi(os.Getenv("TOWER_RATE_LIMIT")); err == nil && n > 0 {
		return n
	}
	return rateLimit
}

// send stores a message for name and delivers it at once if the target is idle.
func (e *env) send(out io.Writer, name, body, replyTo string) error {
	target, err := agents.Resolve(name, e.agents, e.panes)
	notRunning := errors.Is(err, agents.ErrNotFound) && agents.ValidName(name)
	if err != nil && !notRunning {
		e.printPs(os.Stderr, e.psRows())
		return &exitError{exitUnknown, fmt.Sprintf("%v: %s", err, name)}
	}
	if err == nil && target.Pane.ID == e.me.Pane.ID {
		return fmt.Errorf("%s is this pane; an agent cannot message itself", name)
	}

	toPane := ""
	if err == nil {
		toPane = target.Pane.ID
	}
	if n := e.store.SentWithin(e.me.Name, e.me.Pane.ID, name, toPane, rateWindow); n >= maxPerMinute() {
		return &exitError{exitLimited, fmt.Sprintf("rate limited: %d messages to %s in the last minute (limit %d); wait and batch them", n, name, maxPerMinute())}
	}

	m := &mailbox.Message{
		ID: mailbox.NewID(), From: e.me.Name, FromPane: e.me.Pane.ID, Sender: e.me.Kind,
		To: name, Body: body, ReplyTo: replyTo, CreatedAt: time.Now().Format(time.RFC3339),
	}
	if notRunning {
		if err := e.store.Enqueue(m, nil); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "no live agent named %q; the message waits until one appears. Live agents:\n", name)
		e.printPs(os.Stderr, e.psRows())
		fmt.Fprintf(out, "queued for %s · id %s\n", name, m.ID)
		return &exitError{code: exitQueued}
	}

	m.To, m.ToPane = target.Name, target.Pane.ID
	if err := e.store.Enqueue(m, &mailbox.Target{Pane: target.Pane.ID, PID: target.Pane.PID, Name: target.Name}); err != nil {
		return err
	}
	if _, err := e.deliverer(target.Kind).Flush(target.Pane); err != nil {
		fmt.Fprintln(os.Stderr, "tower: delivery failed, message kept in the inbox:", err)
	}
	if e.store.Delivered(target.Pane.ID, m.ID) {
		fmt.Fprintf(out, "delivered to %s · id %s\n", target.Name, m.ID)
		return nil
	}
	if err := startCourier(target, m.ID); err != nil {
		fmt.Fprintln(os.Stderr, "tower: could not start background delivery:", err)
	}
	fmt.Fprintf(out, "queued for %s (busy) · id %s\n", target.Name, m.ID)
	return &exitError{code: exitQueued}
}

// replyAddress is the original sender's pane if it still holds that agent, else its name.
func (e *env) replyAddress(m mailbox.Message) string {
	for _, a := range e.agents {
		if a.Pane.ID == m.FromPane && strings.EqualFold(a.Name, m.From) {
			return a.Pane.ID
		}
	}
	return m.From
}

type psRow struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Pane      string `json:"pane"`
	Status    string `json:"status"`
	Unread    int    `json:"unread"`
	SpawnedBy string `json:"spawned_by"`
	Cwd       string `json:"cwd"`
	You       bool   `json:"you,omitempty"`
}

func (e *env) psRows() []psRow {
	rows := make([]psRow, len(e.agents))
	var wg sync.WaitGroup
	for i, a := range e.agents {
		rows[i] = psRow{Name: a.Name, Kind: a.Kind, Pane: a.Pane.ID, Status: "unknown",
			Unread: len(e.store.Unread(a.Pane.ID)), SpawnedBy: a.SpawnedBy, Cwd: a.Pane.Path, You: a.Pane.ID == e.me.Pane.ID}
		if rows[i].You {
			rows[i].Status = "busy"
			continue
		}
		wg.Add(1)
		go func(i int, a agents.Agent) {
			defer wg.Done()
			if c, err := e.deliverer(a.Kind).Check(a.Pane); err == nil {
				rows[i].Status = string(c.State)
			}
		}(i, a)
	}
	wg.Wait()
	return rows
}

func (e *env) printPs(w io.Writer, rows []psRow) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tKIND\tPANE\tSTATUS\tUNREAD\tSPAWNED BY\tCWD")
	for _, r := range rows {
		name := r.Name
		if r.You {
			name += " (you)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", name, r.Kind, r.Pane, r.Status, r.Unread, dash(r.SpawnedBy), r.Cwd)
	}
	_ = tw.Flush()
	for name, msgs := range e.store.Pending() {
		fmt.Fprintf(w, "waiting for %s (not running): %d message(s)\n", name, len(msgs))
	}
}

func printLogLine(w io.Writer, m mailbox.Message) {
	t, _ := time.Parse(time.RFC3339, m.CreatedAt)
	first, _, more := strings.Cut(m.Body, "\n")
	if more {
		first += " …"
	}
	re := ""
	if m.ReplyTo != "" {
		re = " re " + m.ReplyTo
	}
	fmt.Fprintf(w, "%s  %s → %s  [%s%s]  %s\n", t.Local().Format("2006-01-02 15:04:05"), m.From, m.To, m.ID, re, first)
}

func readBody(arg string, stdin io.Reader) (string, error) {
	body := arg
	if arg == "-" {
		data, err := io.ReadAll(io.LimitReader(stdin, mailbox.MaxBody+1))
		if err != nil {
			return "", err
		}
		body = string(data)
	}
	if strings.TrimSpace(body) == "" {
		return "", errors.New("empty message")
	}
	return body, nil
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

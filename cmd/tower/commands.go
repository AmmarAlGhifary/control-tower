package main

import (
	"time"

	"github.com/spf13/cobra"
)

func newSpawnCmd() *cobra.Command {
	c := stub("spawn <agent> \"<task>\" [-- <agent args>]", "Start an agent in a new tmux window and hand it a task", cobra.MinimumNArgs(1))
	c.Flags().String("name", "", "name for the agent (default <kind>-<n>)")
	c.Flags().String("cwd", "", "working directory for the agent")
	c.Flags().Bool("split", false, "open in a split pane instead of a new window")
	return c
}

func newSendCmd() *cobra.Command {
	c := stub("send <name> \"<msg>\"|-", "Send a message to an agent (- reads stdin)", cobra.ExactArgs(2))
	c.Flags().String("reply-to", "", "message id this message answers")
	return c
}

func newReplyCmd() *cobra.Command {
	return stub("reply <id> \"<msg>\"", "Reply to whoever sent message <id>", cobra.ExactArgs(2))
}

func newPsCmd() *cobra.Command {
	c := stub("ps", "List agents in tmux", cobra.NoArgs)
	c.Flags().Bool("json", false, "print JSON")
	return c
}

func newPeekCmd() *cobra.Command {
	c := stub("peek <name>", "Print the last lines of an agent's screen", cobra.ExactArgs(1))
	c.Flags().IntP("lines", "n", 40, "number of lines")
	return c
}

func newWaitCmd() *cobra.Command {
	c := stub("wait <name>", "Wait until an agent is idle or a reply arrives", cobra.ExactArgs(1))
	c.Flags().Bool("idle", false, "wait until the agent is idle")
	c.Flags().String("reply", "", "wait for a reply to this message id")
	c.Flags().Duration("timeout", 90*time.Second, "give up after this long")
	return c
}

func newStopCmd() *cobra.Command {
	c := stub("stop <name>...", "Stop agents and close their panes", cobra.MinimumNArgs(1))
	c.Flags().Bool("force", false, "close the pane at once")
	return c
}

func newInboxCmd() *cobra.Command {
	c := stub("inbox", "Print unread messages and mark them delivered", cobra.NoArgs)
	c.Flags().Bool("peek", false, "print without marking delivered")
	c.Flags().String("hook", "", "print in this agent kind's hook output format")
	return c
}

func newSetupCmd() *cobra.Command {
	c := stub("setup", "Install turn hooks and pre-approve tower commands", cobra.NoArgs)
	c.Flags().Bool("dry-run", false, "print diffs, write nothing")
	c.Flags().Bool("uninstall", false, "remove what setup added")
	return c
}

func newLogCmd() *cobra.Command {
	c := stub("log", "Show message history", cobra.NoArgs)
	c.Flags().BoolP("follow", "f", false, "keep printing new messages")
	c.Flags().String("with", "", "only messages to or from this agent")
	return c
}

func newStatusCmd() *cobra.Command {
	c := stub("status idle|busy", "Record this agent's status (used by hooks)", cobra.ExactArgs(1))
	c.Hidden = true
	return c
}

func stub(use, short string, args cobra.PositionalArgs) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Args:  args,
		RunE:  func(*cobra.Command, []string) error { return errNotImplemented },
	}
}

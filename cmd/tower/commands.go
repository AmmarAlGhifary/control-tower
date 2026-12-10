package main

import (
	"github.com/spf13/cobra"

	"github.com/AmmarAlGhifary/control-tower/internal/setup"
)

func newSetupCmd() *cobra.Command {
	var dryRun, uninstall bool
	c := &cobra.Command{
		Use:   "setup",
		Short: "Install turn hooks and pre-approve tower commands",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return setup.Run(setup.Options{
				DryRun:    dryRun,
				Uninstall: uninstall,
				In:        cmd.InOrStdin(),
				Out:       cmd.OutOrStdout(),
				Err:       cmd.ErrOrStderr(),
			})
		},
	}
	c.Flags().BoolVar(&dryRun, "dry-run", false, "print diffs, write nothing")
	c.Flags().BoolVar(&uninstall, "uninstall", false, "remove what setup added")
	return c
}

const agentsHelpText = `tower: spawn, message, and manage terminal AI agents in tmux.

Discover & inspect:
  tower ps                              list agents (name, kind, status, pane)
  tower peek <agent> [-n 40]            read last N lines of an agent's screen

Send & receive:
  tower send <agent> "review auth.go"   queue or deliver a message
  tower reply "done; tests pass"        reply to your last sender
  tower inbox                           read unread messages

Spawn & coordinate:
  tower spawn claude --name worker      start a named agent in a new pane
  tower wait worker --timeout 5m        wait until worker finishes its turn
  tower stop worker                     gracefully quit worker

Notes:
  Incoming messages arrive as [TOWER from <sender>].
  Never send to yourself; use reply when responding to a peer.`

func newAgentsHelpTopic() *cobra.Command {
	return &cobra.Command{
		Use:   "agents",
		Short: "Quick guide for AI agents using tower",
		Long:  agentsHelpText,
	}
}

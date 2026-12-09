package main

import (
	"github.com/spf13/cobra"
)

func newSetupCmd() *cobra.Command {
	c := stub("setup", "Install turn hooks and pre-approve tower commands", cobra.NoArgs)
	c.Flags().Bool("dry-run", false, "print diffs, write nothing")
	c.Flags().Bool("uninstall", false, "remove what setup added")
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

package main

import "github.com/spf13/cobra"

func newDrainCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "drain", Short: "Helpers for the /drain-beads work loop"}
	cmd.AddCommand(newDrainIsolateCmd())
	cmd.AddCommand(newDrainReclaimCmd())
	cmd.AddCommand(newDrainReleaseCmd())
	cmd.AddCommand(newDrainClaimNextCmd())
	cmd.AddCommand(newDrainStartCmd())
	cmd.AddCommand(newDrainShowCmd())
	cmd.AddCommand(newDrainRenewCmd())
	cmd.AddCommand(newDrainContainerHitCmd())
	cmd.AddCommand(newDrainVerifyLandedCmd())
	cmd.AddCommand(newDrainBriefCmd())
	cmd.AddCommand(newDrainStampCheckCmd())
	cmd.AddCommand(newDrainStampRefuseCmd())
	cmd.AddCommand(newDrainLandStatusCmd())
	return cmd
}

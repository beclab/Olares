package node

import (
	"github.com/beclab/Olares/cli/pkg/cliutil"
	"github.com/beclab/Olares/cli/pkg/storage"
	"github.com/spf13/cobra"
)

func NewCmdCleanRootFSBackup() *cobra.Command {
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "clean-rootfs-backup",
		Short: "Remove local rootfs backups left by node enable-juicefs",
		Long: `Permanently remove /olares/rootfs.local.bak and copies with a 10-digit
Unix timestamp suffix. Verify your data on JuiceFS first. After cleanup
you can no longer roll back using these local copies.

Run as root on the active master after node enable-juicefs has finished.
Use --dry-run to check the node and list the directories before deletion.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return storage.CleanRootFSBackups(cmd.Context(), dryRun, cmd.OutOrStdout(), func() error {
				return cliutil.ConfirmDestructive(cmd.ErrOrStderr(), cmd.InOrStdin(),
					"Permanently delete the listed backups and lose the local rollback copy?", yes)
			})
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Check and list backups without deleting them")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "Skip the confirmation prompt (required for non-interactive use)")
	return cmd
}

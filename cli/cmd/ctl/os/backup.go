package os

import (
	backupssdk "github.com/beclab/backup/sdk"
	"github.com/spf13/cobra"
)

func NewCmdBackup() *cobra.Command {
	return backupssdk.NewBackupCommands()
}

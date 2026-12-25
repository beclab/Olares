package user

import "github.com/spf13/cobra"

func NewUserCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "user",
		Short: "reset user passwords via auth-provider",
	}
	cmd.AddCommand(NewCmdResetPassword())
	return cmd
}

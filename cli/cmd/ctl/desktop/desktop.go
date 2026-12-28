package desktop

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/spf13/cobra"
)

const service = "olares-desktop.service"

func NewDesktopCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "desktop",
		Short: "Manage Olares Desktop on this host",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "start",
		Short: "Start Olares Desktop if it is not already running",
		Args:  cobra.NoArgs,
		RunE:  start,
	})
	return cmd
}

func start(cmd *cobra.Command, _ []string) error {
	status, err := systemctl(cmd.Context(), "show", "--property=LoadState,ActiveState", service)
	if err != nil {
		return err
	}

	var load, active string
	for _, line := range strings.Split(status, "\n") {
		key, value, _ := strings.Cut(line, "=")
		switch key {
		case "LoadState":
			load = value
		case "ActiveState":
			active = value
		}
	}
	switch load {
	case "not-found":
		return fmt.Errorf("%s not found", service)
	case "loaded":
	default:
		return fmt.Errorf("cannot start %s: unexpected LoadState %q", service, load)
	}
	switch active {
	case "":
		return fmt.Errorf("missing ActiveState for %s", service)
	case "active", "reloading":
		fmt.Fprintln(cmd.OutOrStdout(), "Olares Desktop is already running.")
		return nil
	}

	if _, err := systemctl(cmd.Context(), "start", service); err != nil {
		return err
	}
	fmt.Fprintln(cmd.OutOrStdout(), "Olares Desktop started.")
	return nil
}

func systemctl(ctx context.Context, action string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "systemctl", append([]string{action}, args...)...).Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
			err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr)))
		}
		return "", fmt.Errorf("systemctl %s %s failed: %w", action, service, err)
	}
	return string(out), nil
}

package exec

import (
	"fmt"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type ToggleOptions struct {
	IO       *iostreams.IOStreams
	Client   *client.Client
	Confirm  *bool
	AutoMode string
	Format   string
}

func NewCmdToggle(f *Factory, confirm *bool, runF func(*ToggleOptions) error) *cobra.Command {
	opts := &ToggleOptions{Format: "json", Confirm: confirm}
	cmd := &cobra.Command{
		Use:   "toggle --auto-mode on|off",
		Short: "Toggle executor auto mode (requires --confirm)",
		Long: "Toggle the executor's auto mode. Requires admin role or --admin-key.\n" +
			"开启（on）后，后续告警将自动执行修复（无需人工审批）。",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if !*opts.Confirm {
				return fmt.Errorf("[ERROR] destructive operation requires --confirm flag (exit_code=2)\n[HINT] 开启后后续告警将自动执行修复；add --confirm to proceed")
			}
			if opts.AutoMode != "on" && opts.AutoMode != "off" {
				return fmt.Errorf("[ERROR] invalid --auto-mode value %q (exit_code=2)\n[HINT] use on or off", opts.AutoMode)
			}
			if runF != nil {
				return runF(opts)
			}
			return toggleRun(opts)
		},
	}
	cmd.Flags().StringVar(&opts.AutoMode, "auto-mode", "", "Auto mode: on/off (required)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("auto-mode")
	return cmd
}

func toggleRun(opts *ToggleOptions) error {
	eapi := api.NewExecutorAPI(opts.Client)
	result, err := eapi.Toggle(opts.AutoMode == "on")
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

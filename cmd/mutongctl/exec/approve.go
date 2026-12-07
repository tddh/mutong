package exec

import (
	"fmt"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type ApproveOptions struct {
	IO      *iostreams.IOStreams
	Client  *client.Client
	Confirm *bool
	ID      string
	Format  string
}

func NewCmdApprove(f *Factory, confirm *bool, runF func(*ApproveOptions) error) *cobra.Command {
	opts := &ApproveOptions{Format: "json", Confirm: confirm}
	cmd := &cobra.Command{
		Use:   "approve <audit-id>",
		Short: "Approve a pending execution plan (executes immediately; requires --confirm)",
		Long: "Approve a pending execution plan from the audit log. 批准后立即执行。\n" +
			"Requires admin role or --admin-key.\n" +
			"409 conflict semantics (server message is passed through verbatim):\n" +
			"  - 该计划已执行成功，无需审批\n" +
			"  - 该计划已作废（告警已恢复），不可审批执行 (result message prefixed cancelled:)\n" +
			"  - 该计划已被审批: <approver>",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.ID = args[0]
			if !*opts.Confirm {
				return fmt.Errorf("[ERROR] destructive operation requires --confirm flag (exit_code=2)\n[HINT] 批准后立即执行；add --confirm to proceed")
			}
			if runF != nil {
				return runF(opts)
			}
			return approveRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func approveRun(opts *ApproveOptions) error {
	eapi := api.NewExecutorAPI(opts.Client)
	result, err := eapi.Approve(opts.ID)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

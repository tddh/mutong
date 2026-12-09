package retro

import (
	"fmt"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type UpdateOptions struct {
	IO             *iostreams.IOStreams
	Client         *client.Client
	Confirm        *bool
	Fingerprint    string
	RootCause      string
	Resolution     string
	LessonsLearned []string
	UpdatedBy      string
	Reason         string
	Format         string
}

func NewCmdUpdate(f *Factory, confirm *bool, runF func(*UpdateOptions) error) *cobra.Command {
	opts := &UpdateOptions{Format: "json", Confirm: confirm}
	cmd := &cobra.Command{
		Use:   "update <fingerprint>",
		Short: "Apply manual corrections to a postmortem (requires --confirm)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !*opts.Confirm {
				return fmt.Errorf("[ERROR] destructive operation requires --confirm flag (exit_code=2)\n[HINT] add --confirm to proceed")
			}
			opts.IO = f.IO
			opts.Client = f.Client
			opts.Fingerprint = args[0]
			if runF != nil {
				return runF(opts)
			}
			return updateRun(opts)
		},
	}
	cmd.Flags().StringVar(&opts.RootCause, "root-cause", "", "Corrected root cause (final value)")
	cmd.Flags().StringVar(&opts.Resolution, "resolution", "", "Corrected resolution (final value)")
	cmd.Flags().StringSliceVar(&opts.LessonsLearned, "lessons-learned", nil, "Corrected lessons learned (repeatable or comma-separated)")
	cmd.Flags().StringVar(&opts.UpdatedBy, "updated-by", "", "Who made the correction")
	cmd.Flags().StringVar(&opts.Reason, "reason", "", "Why the correction is made (recorded in revision history)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func updateRun(opts *UpdateOptions) error {
	req := api.UpdatePostmortemRequest{UpdatedBy: opts.UpdatedBy, Reason: opts.Reason}
	// 指针语义：未显式设置的字段保持 nil，服务端不修改。
	if opts.RootCause != "" {
		req.RootCause = &opts.RootCause
	}
	if opts.Resolution != "" {
		req.Resolution = &opts.Resolution
	}
	if len(opts.LessonsLearned) > 0 {
		req.LessonsLearned = opts.LessonsLearned
	}
	a := api.NewRetrospectiveAPI(opts.Client)
	report, err := a.Update(opts.Fingerprint, req)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, report, opts.IO.ColorEnabled())
}

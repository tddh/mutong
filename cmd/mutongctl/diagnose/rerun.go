package diagnose

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
)

// NewCmdRerunDiagnosis creates the diagnose rerun command: invalidates the
// cached diagnosis for the fingerprint and runs a fresh one.
func NewCmdRerunDiagnosis(f *Factory, runF func(*RunDiagnosisOptions) error) *cobra.Command {
	opts := &RunDiagnosisOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "rerun",
		Short: "Invalidate cached diagnosis and run a fresh one",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return rerunDiagnosisRun(opts)
		},
	}
	addDiagnosisRequestFlags(cmd, opts)
	return cmd
}

func rerunDiagnosisRun(opts *RunDiagnosisOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.Rerun(opts.request())
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

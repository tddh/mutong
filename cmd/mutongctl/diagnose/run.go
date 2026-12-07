package diagnose

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/models/diagnosis"
)

// RunDiagnosisOptions holds the options for the diagnose run command.
type RunDiagnosisOptions struct {
	IO           *iostreams.IOStreams
	Client       *client.Client
	Fingerprint  string
	Namespace    string
	ResourceKind string
	ResourceName string
	AlertName    string
	Severity     string
	Query        string
	Format       string
}

// NewCmdRunDiagnosis creates the diagnose run command.
func NewCmdRunDiagnosis(f *Factory, runF func(*RunDiagnosisOptions) error) *cobra.Command {
	opts := &RunDiagnosisOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "run",
		Short: "Run AI diagnosis for an alert",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return runDiagnosisRun(opts)
		},
	}
	addDiagnosisRequestFlags(cmd, opts)
	return cmd
}

// addDiagnosisRequestFlags registers the DiagnosisRequest flags shared by run/rerun.
func addDiagnosisRequestFlags(cmd *cobra.Command, opts *RunDiagnosisOptions) {
	cmd.Flags().StringVarP(&opts.Fingerprint, "fingerprint", "f", "", "Alert fingerprint (required)")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace (optional)")
	cmd.Flags().StringVar(&opts.ResourceKind, "resource-kind", "", "Resource kind, e.g. Pod/Deployment (optional)")
	cmd.Flags().StringVar(&opts.ResourceName, "resource-name", "", "Resource name (optional)")
	cmd.Flags().StringVar(&opts.AlertName, "alert-name", "", "Alert name (optional)")
	cmd.Flags().StringVar(&opts.Severity, "severity", "", "Alert severity (optional)")
	cmd.Flags().StringVarP(&opts.Query, "query", "q", "", "Free-form diagnosis query (optional)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("fingerprint")
}

func (opts *RunDiagnosisOptions) request() diagnosis.DiagnosisRequest {
	return diagnosis.DiagnosisRequest{
		Fingerprint:  opts.Fingerprint,
		Namespace:    opts.Namespace,
		ResourceKind: api.NormalizeKind(opts.ResourceKind),
		ResourceName: opts.ResourceName,
		AlertName:    opts.AlertName,
		Severity:     opts.Severity,
		Query:        opts.Query,
	}
}

func runDiagnosisRun(opts *RunDiagnosisOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.RunDiagnosis(opts.request())
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

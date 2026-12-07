package exec

import (
	"fmt"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/models/diagnosis"
)

type DiagnoseExecuteOptions struct {
	IO           *iostreams.IOStreams
	Client       *client.Client
	Confirm      *bool
	Fingerprint  string
	Namespace    string
	ResourceKind string
	ResourceName string
	AlertName    string
	Severity     string
	Format       string
}

func NewCmdDiagnoseExecute(f *Factory, confirm *bool, runF func(*DiagnoseExecuteOptions) error) *cobra.Command {
	opts := &DiagnoseExecuteOptions{Format: "json", Confirm: confirm}
	cmd := &cobra.Command{
		Use:   "diagnose-and-execute",
		Short: "Run diagnosis and create/execute a remediation plan (requires --confirm)",
		Long: "Run an AI diagnosis and derive a remediation plan. Requires admin role or --admin-key.\n" +
			"注意：autoMode 开启时诊断出的修复计划可能被直接执行；关闭时仅生成待审批提案（exec approve）。",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if !*opts.Confirm {
				return fmt.Errorf("[ERROR] destructive operation requires --confirm flag (exit_code=2)\n[HINT] autoMode 开启时可能直接执行修复；add --confirm to proceed")
			}
			if runF != nil {
				return runF(opts)
			}
			return diagnoseExecuteRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Fingerprint, "fingerprint", "f", "", "Alert fingerprint (required)")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace (optional)")
	cmd.Flags().StringVar(&opts.ResourceKind, "resource-kind", "", "Resource kind, e.g. Pod/Deployment (optional)")
	cmd.Flags().StringVar(&opts.ResourceName, "resource-name", "", "Resource name (optional)")
	cmd.Flags().StringVar(&opts.AlertName, "alert-name", "", "Alert name (optional)")
	cmd.Flags().StringVar(&opts.Severity, "severity", "", "Alert severity (optional)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("fingerprint")
	return cmd
}

func diagnoseExecuteRun(opts *DiagnoseExecuteOptions) error {
	req := diagnosis.DiagnosisRequest{
		Fingerprint:  opts.Fingerprint,
		Namespace:    opts.Namespace,
		ResourceKind: api.NormalizeKind(opts.ResourceKind),
		ResourceName: opts.ResourceName,
		AlertName:    opts.AlertName,
		Severity:     opts.Severity,
	}
	eapi := api.NewExecutorAPI(opts.Client)
	result, err := eapi.DiagnoseAndExecute(req)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

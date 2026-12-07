package retro

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type ListOptions struct {
	IO           *iostreams.IOStreams
	Client       *client.Client
	Severity     string
	Page         int
	PageSize     int
	Namespace    string
	ResourceKind string
	ResourceName string
	Keyword      string
	StartTime    string
	EndTime      string
	FaultType    string
	Format       string
}

func NewCmdList(f *Factory, runF func(*ListOptions) error) *cobra.Command {
	opts := &ListOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List retrospective postmortems",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return listRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Severity, "severity", "S", "", "Filter by severity")
	cmd.Flags().IntVarP(&opts.Page, "page", "p", 0, "Page number")
	cmd.Flags().IntVar(&opts.PageSize, "page-size", 0, "Page size (server default 20, max 100)")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "Filter by namespace")
	cmd.Flags().StringVar(&opts.ResourceKind, "resource-kind", "", "Filter by resource kind (Pod/Node/Deployment/...)")
	cmd.Flags().StringVar(&opts.ResourceName, "resource-name", "", "Filter by resource name")
	cmd.Flags().StringVar(&opts.Keyword, "keyword", "", "Filter by incident title keyword")
	cmd.Flags().StringVar(&opts.StartTime, "start-time", "", "Filter created_at >= time (RFC3339)")
	cmd.Flags().StringVar(&opts.EndTime, "end-time", "", "Filter created_at <= time (RFC3339)")
	cmd.Flags().StringVar(&opts.FaultType, "fault-type", "", "Filter by fault type")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func listRun(opts *ListOptions) error {
	a := api.NewRetrospectiveAPI(opts.Client)
	result, err := a.List(api.RetrospectiveListFilter{
		Severity:     opts.Severity,
		Page:         opts.Page,
		PageSize:     opts.PageSize,
		Namespace:    opts.Namespace,
		ResourceKind: opts.ResourceKind,
		ResourceName: opts.ResourceName,
		Keyword:      opts.Keyword,
		StartTime:    opts.StartTime,
		EndTime:      opts.EndTime,
		FaultType:    opts.FaultType,
	})
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

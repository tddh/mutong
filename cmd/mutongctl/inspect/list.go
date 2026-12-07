package inspect

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type ListInspectsOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Start  string
	End    string
	Limit  int
	Offset int
	Format string
}

func NewCmdListInspects(f *Factory, runF func(*ListInspectsOptions) error) *cobra.Command {
	opts := &ListInspectsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List inspection reports",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return listInspectsRun(opts)
		},
	}
	cmd.Flags().StringVar(&opts.Start, "start", "", "Start time (RFC3339); defaults to 7 days ago")
	cmd.Flags().StringVar(&opts.End, "end", "", "End time (RFC3339); defaults to now")
	cmd.Flags().IntVar(&opts.Limit, "limit", 0, "Max reports to return (server default 20)")
	cmd.Flags().IntVar(&opts.Offset, "offset", 0, "Number of reports to skip")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func listInspectsRun(opts *ListInspectsOptions) error {
	start, end := opts.Start, opts.End
	if start == "" || end == "" {
		defStart, defEnd := api.DefaultTimeRange(7)
		if start == "" {
			start = defStart
		}
		if end == "" {
			end = defEnd
		}
	}
	a := api.NewInspectionAPI(opts.Client)
	result, err := a.ListReports(start, end, opts.Limit, opts.Offset)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

package trace

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type QueryOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	Service   string
	Operation string
	TraceID   string
	Limit     int
	Format    string
}

func NewCmdTraceQuery(f *Factory, runF func(*QueryOptions) error) *cobra.Command {
	opts := &QueryOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "query",
		Short: "Query traces by service, operation or trace ID",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return queryRun(opts)
		},
	}
	cmd.Flags().StringVar(&opts.Service, "service", "", "Filter by service name")
	cmd.Flags().StringVar(&opts.Operation, "operation", "", "Filter by operation name")
	cmd.Flags().StringVar(&opts.TraceID, "trace-id", "", "Filter by trace ID")
	cmd.Flags().IntVar(&opts.Limit, "limit", 0, "Max traces to return (server default 100)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func queryRun(opts *QueryOptions) error {
	tapi := api.NewTraceAPI(opts.Client)
	traces, err := tapi.QueryTraces(opts.Service, opts.Operation, opts.TraceID, opts.Limit)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, traces, opts.IO.ColorEnabled())
}

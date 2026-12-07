package trace

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type SpansOptions struct {
	IO      *iostreams.IOStreams
	Client  *client.Client
	TraceID string
	Format  string
}

func NewCmdTraceSpans(f *Factory, runF func(*SpansOptions) error) *cobra.Command {
	opts := &SpansOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "spans <traceId>",
		Short: "Get all spans of a trace",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.TraceID = args[0]
			if runF != nil {
				return runF(opts)
			}
			return spansRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func spansRun(opts *SpansOptions) error {
	tapi := api.NewTraceAPI(opts.Client)
	spans, err := tapi.GetSpans(opts.TraceID)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, spans, opts.IO.ColorEnabled())
}

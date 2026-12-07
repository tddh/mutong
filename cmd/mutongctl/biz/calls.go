package biz

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type CallsOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdCalls(f *Factory, runF func(*CallsOptions) error) *cobra.Command {
	opts := &CallsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "calls",
		Short: "List call relationships between business apps",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return callsRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func callsRun(opts *CallsOptions) error {
	bapi := api.NewBusinessAPI(opts.Client)
	edges, err := bapi.GetCalls()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, edges, opts.IO.ColorEnabled())
}

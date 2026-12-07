package stats

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type ResourceTotalOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdResourceTotal(f *Factory, runF func(*ResourceTotalOptions) error) *cobra.Command {
	opts := &ResourceTotalOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "total",
		Short: "Get total count of K8s resources in the graph",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return resourceTotalRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func resourceTotalRun(opts *ResourceTotalOptions) error {
	statsAPI := api.NewStatsAPI(opts.Client)
	total, err := statsAPI.GetResourceTotal()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, total, opts.IO.ColorEnabled())
}

package metrics

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// CatalogOptions holds the options for the metrics catalog command.
type CatalogOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

// NewCmdCatalog creates the metrics catalog subcommand.
func NewCmdCatalog(f *Factory, runF func(*CatalogOptions) error) *cobra.Command {
	opts := &CatalogOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "catalog",
		Short: "List available metrics (catalog)",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return catalogRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func catalogRun(opts *CatalogOptions) error {
	metricsAPI := api.NewMetricsAPI(opts.Client)
	entries, err := metricsAPI.GetCatalog()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, entries, opts.IO.ColorEnabled())
}

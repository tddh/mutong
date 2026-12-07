package alert

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type SourcesOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdSources(f *Factory, runF func(*SourcesOptions) error) *cobra.Command {
	opts := &SourcesOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "sources",
		Short: "List registered external alert sources",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return sourcesRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func sourcesRun(opts *SourcesOptions) error {
	a := api.NewAlertAPI(opts.Client)
	sources, err := a.ListSources()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, sources, opts.IO.ColorEnabled())
}

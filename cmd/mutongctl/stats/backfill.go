package stats

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type BackfillOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdBackfill(f *Factory, runF func(*BackfillOptions) error) *cobra.Command {
	opts := &BackfillOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "backfill",
		Short: "Trigger relationship backfill (starts a background task)",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return backfillRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func backfillRun(opts *BackfillOptions) error {
	statsAPI := api.NewStatsAPI(opts.Client)
	result, err := statsAPI.Backfill()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

package trace

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type ServicesOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdTraceServices(f *Factory, runF func(*ServicesOptions) error) *cobra.Command {
	opts := &ServicesOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "services",
		Short: "List service names seen by the trace backend",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return servicesRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func servicesRun(opts *ServicesOptions) error {
	tapi := api.NewTraceAPI(opts.Client)
	services, err := tapi.GetServices()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, services, opts.IO.ColorEnabled())
}

package biz

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type AppOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	UID    string
	Format string
}

func NewCmdApp(f *Factory, runF func(*AppOptions) error) *cobra.Command {
	opts := &AppOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "app <uid>",
		Short: "Get the full detail of a business app by UID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.UID = args[0]
			if runF != nil {
				return runF(opts)
			}
			return appRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func appRun(opts *AppOptions) error {
	bapi := api.NewBusinessAPI(opts.Client)
	detail, err := bapi.GetApp(opts.UID)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, detail, opts.IO.ColorEnabled())
}

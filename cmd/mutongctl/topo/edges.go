package topo

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type TopoEdgesOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdTopoEdges(f *Factory, runF func(*TopoEdgesOptions) error) *cobra.Command {
	opts := &TopoEdgesOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "edges",
		Short: "Get the full resource relationship graph",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return topoEdgesRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func topoEdgesRun(opts *TopoEdgesOptions) error {
	resAPI := api.NewResourcesAPI(opts.Client)
	edges, err := resAPI.Edges()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, edges, opts.IO.ColorEnabled())
}

package topo

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type TopoMetadataOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdTopoMetadata(f *Factory, runF func(*TopoMetadataOptions) error) *cobra.Command {
	opts := &TopoMetadataOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "metadata",
		Short: "Get graph metadata (kinds and namespaces)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return topoMetadataRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func topoMetadataRun(opts *TopoMetadataOptions) error {
	resAPI := api.NewResourcesAPI(opts.Client)
	metadata, err := resAPI.Metadata()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, metadata, opts.IO.ColorEnabled())
}

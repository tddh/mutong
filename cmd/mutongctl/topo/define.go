package topo

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type TopoDefineOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	UID    string
	Format string
}

func NewCmdTopoDefine(f *Factory, runF func(*TopoDefineOptions) error) *cobra.Command {
	opts := &TopoDefineOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "define <uid>",
		Short: "Get the full definition of a resource",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.UID = args[0]
			if runF != nil {
				return runF(opts)
			}
			return topoDefineRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func topoDefineRun(opts *TopoDefineOptions) error {
	resAPI := api.NewResourcesAPI(opts.Client)
	define, err := resAPI.ResourceDefine(opts.UID)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, define, opts.IO.ColorEnabled())
}

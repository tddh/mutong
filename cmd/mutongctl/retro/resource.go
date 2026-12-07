package retro

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type ResourceOptions struct {
	IO          *iostreams.IOStreams
	Client      *client.Client
	ResourceUID string
	Limit       int
	Format      string
}

func NewCmdResource(f *Factory, runF func(*ResourceOptions) error) *cobra.Command {
	opts := &ResourceOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "resource <uid>",
		Short: "List postmortems linked to a resource UID",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.ResourceUID = args[0]
			if runF != nil {
				return runF(opts)
			}
			return resourceRun(opts)
		},
	}
	cmd.Flags().IntVar(&opts.Limit, "limit", 0, "Max reports to return (server default 10)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func resourceRun(opts *ResourceOptions) error {
	a := api.NewRetrospectiveAPI(opts.Client)
	result, err := a.ByResource(opts.ResourceUID, opts.Limit)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

package diagnose

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// ToolsOptions holds the options for the diagnose tools command.
type ToolsOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

// NewCmdTools creates the diagnose tools command.
func NewCmdTools(f *Factory, runF func(*ToolsOptions) error) *cobra.Command {
	opts := &ToolsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "tools",
		Short: "List MCP tools available to the diagnosis service",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return toolsRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func toolsRun(opts *ToolsOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	tools, err := dapi.ListTools()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, tools, opts.IO.ColorEnabled())
}

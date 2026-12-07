package trace

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type Factory struct {
	IO     *iostreams.IOStreams
	Client *client.Client
}

func NewCmdTrace(f *Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "trace",
		Short: "Query distributed traces",
	}
	cmd.AddCommand(NewCmdTraceQuery(f, nil))
	cmd.AddCommand(NewCmdTraceSpans(f, nil))
	cmd.AddCommand(NewCmdTraceServices(f, nil))
	return cmd
}

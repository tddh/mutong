package logs

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// InfoLogsOptions holds the options for the logs info command.
type InfoLogsOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	Namespace string
	Since     string
	Format    string
}

// NewCmdLogsInfo creates the logs info subcommand.
func NewCmdLogsInfo(f *Factory, runF func(*InfoLogsOptions) error) *cobra.Command {
	opts := &InfoLogsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "info",
		Short: "Get info-level logs",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return infoLogsRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace")
	cmd.Flags().StringVar(&opts.Since, "since", "", "Time range (e.g. 15m, 1h, 1d)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func infoLogsRun(opts *InfoLogsOptions) error {
	logsAPI := api.NewLogsAPI(opts.Client)
	entries, err := logsAPI.GetInfoLogs(opts.Namespace, opts.Since)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, entries, opts.IO.ColorEnabled())
}

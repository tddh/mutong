package retro

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type RevisionsOptions struct {
	IO          *iostreams.IOStreams
	Client      *client.Client
	Fingerprint string
	Format      string
}

// NewCmdRevisions 查询复盘报告的修正留痕（谁/何时/改了什么/为什么）。
func NewCmdRevisions(f *Factory, runF func(*RevisionsOptions) error) *cobra.Command {
	opts := &RevisionsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "revisions <fingerprint>",
		Short: "List postmortem correction history (who/when/what/why)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.Fingerprint = args[0]
			if runF != nil {
				return runF(opts)
			}
			return revisionsRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func revisionsRun(opts *RevisionsOptions) error {
	retroAPI := api.NewRetrospectiveAPI(opts.Client)
	revs, err := retroAPI.Revisions(opts.Fingerprint)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, revs, opts.IO.ColorEnabled())
}

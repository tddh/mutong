package list

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type ListDaemonSetsOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	Namespace string
	Page      int
	PageSize  int
	Format    string
}

func NewCmdListDaemonSets(f *Factory, runF func(*ListDaemonSetsOptions) error) *cobra.Command {
	opts := &ListDaemonSetsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "daemonsets",
		Short: "List DaemonSets",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return listDaemonSetsRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	addPageFlags(cmd, &opts.Page, &opts.PageSize)
	return cmd
}

func listDaemonSetsRun(opts *ListDaemonSetsOptions) error {
	resAPI := api.NewResourcesAPI(opts.Client)
	ds, total, err := resAPI.ListDaemonSets(opts.Namespace, pageOf(opts.Page, opts.PageSize))
	if err != nil {
		return err
	}
	noteTruncation(opts.IO, len(ds), total)
	return format.Print(opts.IO.Out, opts.Format, ds, opts.IO.ColorEnabled())
}

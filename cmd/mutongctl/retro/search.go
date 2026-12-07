package retro

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type SearchOptions struct {
	IO           *iostreams.IOStreams
	Client       *client.Client
	Query        string
	FaultType    string
	ResourceKind string
	ResourceUID  string
	Namespace    string
	Limit        int
	Format       string
}

func NewCmdSearch(f *Factory, runF func(*SearchOptions) error) *cobra.Command {
	opts := &SearchOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search retrospective knowledge base",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.Query = args[0]
			if runF != nil {
				return runF(opts)
			}
			return searchRun(opts)
		},
	}
	cmd.Flags().StringVar(&opts.FaultType, "fault-type", "", "Filter by fault type")
	cmd.Flags().StringVar(&opts.ResourceKind, "resource-kind", "", "Filter by resource kind (Pod/Node/Deployment/...)")
	cmd.Flags().StringVar(&opts.ResourceUID, "resource-uid", "", "Filter by resource UID (enables hybrid retrieval)")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "Filter by namespace")
	cmd.Flags().IntVar(&opts.Limit, "limit", 0, "Max results (server default 20)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func searchRun(opts *SearchOptions) error {
	a := api.NewRetrospectiveAPI(opts.Client)
	result, err := a.Search(opts.Query, opts.FaultType, opts.ResourceKind, opts.ResourceUID, opts.Namespace, opts.Limit)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

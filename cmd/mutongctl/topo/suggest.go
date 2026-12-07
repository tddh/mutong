package topo

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type TopoSuggestOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	Query     string
	Namespace string
	Format    string
}

func NewCmdTopoSuggest(f *Factory, runF func(*TopoSuggestOptions) error) *cobra.Command {
	opts := &TopoSuggestOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "suggest",
		Short: "Fuzzy resource name suggestions (server returns top 10)",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return topoSuggestRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Query, "query", "q", "", "Fuzzy name/UID query (required)")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "Restrict to a namespace")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("query")
	return cmd
}

func topoSuggestRun(opts *TopoSuggestOptions) error {
	resAPI := api.NewResourcesAPI(opts.Client)
	suggestions, err := resAPI.Suggest(opts.Query, opts.Namespace)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, suggestions, opts.IO.ColorEnabled())
}

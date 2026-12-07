package topo

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type TopoSearchOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	Kind      string
	Name      string
	Namespace string
	Format    string
}

func NewCmdTopoSearch(f *Factory, runF func(*TopoSearchOptions) error) *cobra.Command {
	opts := &TopoSearchOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "search",
		Short: "Search resources by name (server-side fuzzy match, top 10)",
		Long: `Search resources via GET /graph/suggest: the server fuzzy-matches
name/UID and returns at most the first 10 matches.

--name is required (it is the fuzzy query). --kind is a client-side filter
applied to those matches; the suggest endpoint has no kind parameter.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return topoSearchRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Kind, "kind", "k", "", "Resource kind filter (client-side, e.g. Pod, Deployment)")
	cmd.Flags().StringVarP(&opts.Name, "name", "n", "", "Resource name (fuzzy query, required)")
	cmd.Flags().StringVar(&opts.Namespace, "namespace", "", "Restrict to a namespace")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("name")
	return cmd
}

func topoSearchRun(opts *TopoSearchOptions) error {
	if strings.TrimSpace(opts.Name) == "" {
		return fmt.Errorf("--name is required (server-side fuzzy query)")
	}
	resAPI := api.NewResourcesAPI(opts.Client)
	suggestions, err := resAPI.Suggest(opts.Name, opts.Namespace)
	if err != nil {
		return err
	}
	if opts.Kind != "" {
		kind := api.NormalizeKind(opts.Kind)
		filtered := suggestions[:0]
		for _, s := range suggestions {
			if strings.EqualFold(s.Kind, kind) {
				filtered = append(filtered, s)
			}
		}
		suggestions = filtered
	}
	return format.Print(opts.IO.Out, opts.Format, suggestions, opts.IO.ColorEnabled())
}

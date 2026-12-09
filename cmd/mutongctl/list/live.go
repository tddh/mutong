package list

import (
	"fmt"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// ListLiveOptions 通用实时列表参数（cm/secret/pvc/ingress/job 等）。
type ListLiveOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	Kind      string
	Namespace string
	Cluster   string
	Limit     int
	Format    string
}

// NewCmdListLive 为指定 Kind 生成 `list <kind>` 子命令，走 live 端点（非图快照）。
func NewCmdListLive(f *Factory, k api.LiveKind, runF func(*ListLiveOptions) error) *cobra.Command {
	opts := &ListLiveOptions{Kind: k.Kind, Format: "json"}
	cmd := &cobra.Command{
		Use:     k.Command,
		Aliases: k.Aliases,
		Short:   "List " + k.Kind + " (live, not graph snapshot)",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return listLiveRun(opts)
		},
	}
	if !k.ClusterScoped {
		cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace")
	}
	cmd.Flags().StringVar(&opts.Cluster, "cluster", "", "Cluster name (default: server context)")
	cmd.Flags().IntVar(&opts.Limit, "limit", 0, "Max items (server default 200, max 1000)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func listLiveRun(opts *ListLiveOptions) error {
	resAPI := api.NewResourcesAPI(opts.Client)
	result, err := resAPI.LiveList(opts.Kind, opts.Namespace, opts.Cluster, opts.Limit)
	if err != nil {
		return err
	}
	if items, ok := result["items"].([]any); ok {
		if total, ok := result["totalCount"].(float64); ok && int(total) > len(items) {
			_, _ = fmt.Fprintf(opts.IO.ErrOut, "[NOTE] showing %d of %d %s (result truncated; use --limit)\n", len(items), int(total), opts.Kind)
		}
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

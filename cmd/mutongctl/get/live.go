package get

import (
	"fmt"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// GetLiveOptions 通用实时详情参数。
type GetLiveOptions struct {
	IO            *iostreams.IOStreams
	Client        *client.Client
	Kind          string
	Name          string
	Namespace     string
	Cluster       string
	Reveal        bool
	ClusterScoped bool
	Format        string
}

// NewCmdGetLive 为指定 Kind 生成 `get <kind> <name>` 子命令，走 live 端点。
// Secret 额外提供 --reveal（服务端仍需 admin + kubernetes.allowSecretReveal 开关）。
func NewCmdGetLive(f *Factory, k api.LiveKind, runF func(*GetLiveOptions) error) *cobra.Command {
	opts := &GetLiveOptions{Kind: k.Kind, ClusterScoped: k.ClusterScoped, Format: "json"}
	cmd := &cobra.Command{
		Use:     k.Command + " <name>",
		Aliases: append([]string(nil), k.Aliases...),
		Short:   "Get a " + k.Kind + " by name (live, not graph snapshot)",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.Name = args[0]
			if runF != nil {
				return runF(opts)
			}
			return getLiveRun(opts)
		},
	}
	if !k.ClusterScoped {
		cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace (required)")
	}
	cmd.Flags().StringVar(&opts.Cluster, "cluster", "", "Cluster name (default: server context)")
	if k.Kind == "Secret" {
		cmd.Flags().BoolVar(&opts.Reveal, "reveal", false, "Return secret values in plaintext (admin + server switch required; audited)")
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func getLiveRun(opts *GetLiveOptions) error {
	if !opts.ClusterScoped && opts.Namespace == "" {
		return fmt.Errorf("namespace is required for %s (use -n)", opts.Kind)
	}
	resAPI := api.NewResourcesAPI(opts.Client)
	define, err := resAPI.LiveGet(opts.Kind, opts.Name, opts.Namespace, opts.Cluster, opts.Reveal)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, define, opts.IO.ColorEnabled())
}

package diagnose

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// McpOptions holds the options for the diagnose mcp command.
type McpOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Tool   string
	Args   map[string]string
	Format string
}

// NewCmdMcp creates the diagnose mcp command.
func NewCmdMcp(f *Factory, runF func(*McpOptions) error) *cobra.Command {
	opts := &McpOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "mcp <tool>",
		Short: "Invoke a diagnosis MCP tool",
		Long: "Invoke a diagnosis MCP tool by name (see 'mutongctl diagnose tools').\n" +
			"执行类工具（restart_pod_safe/rollout_restart/scale_deployment/update_workload_image 等）" +
			"仅 admin 可调用（--admin-key），且只产生待审批执行提案，不直接执行；" +
			"是否执行由 autoMode 与 exec approve 审批机制决定。",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.Tool = args[0]
			if runF != nil {
				return runF(opts)
			}
			return mcpRun(opts)
		},
	}
	cmd.Flags().StringToStringVarP(&opts.Args, "arg", "a", nil, "Tool argument as k=v (repeatable)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func mcpRun(opts *McpOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	raw, err := dapi.ExecuteMCPTool(opts.Tool, opts.Args)
	if err != nil {
		return err
	}
	// JSON 响应原样输出；其他格式先解析再走通用渲染。
	if opts.Format == "json" {
		_, err := fmt.Fprintln(opts.IO.Out, string(raw))
		return err
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, v, opts.IO.ColorEnabled())
}

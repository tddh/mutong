package terminal

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type NamespacesOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdTerminalNamespaces(f *Factory, runF func(*NamespacesOptions) error) *cobra.Command {
	opts := &NamespacesOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "namespaces",
		Short: "List namespaces available for terminal access (no TTY needed)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return namespacesRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func namespacesRun(opts *NamespacesOptions) error {
	tapi := api.NewTerminalAPI(opts.Client)
	namespaces, err := tapi.Namespaces()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, namespaces, opts.IO.ColorEnabled())
}

type PodsOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	Namespace string
	Format    string
}

func NewCmdTerminalPods(f *Factory, runF func(*PodsOptions) error) *cobra.Command {
	opts := &PodsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "pods",
		Short: "List pods in a namespace (no TTY needed)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return podsRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "default", "K8s namespace")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func podsRun(opts *PodsOptions) error {
	tapi := api.NewTerminalAPI(opts.Client)
	pods, err := tapi.Pods(opts.Namespace)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, pods, opts.IO.ColorEnabled())
}

type ContainersOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	Namespace string
	Pod       string
	Format    string
}

func NewCmdTerminalContainers(f *Factory, runF func(*ContainersOptions) error) *cobra.Command {
	opts := &ContainersOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "containers",
		Short: "List containers of a pod (no TTY needed)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return containersRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "default", "K8s namespace")
	cmd.Flags().StringVarP(&opts.Pod, "pod", "p", "", "Pod name (required)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("pod")
	return cmd
}

func containersRun(opts *ContainersOptions) error {
	tapi := api.NewTerminalAPI(opts.Client)
	containers, err := tapi.Containers(opts.Namespace, opts.Pod)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, containers, opts.IO.ColorEnabled())
}

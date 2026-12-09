package exec

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/models/executor"
)

// actionTypes is the single source of truth for the action help text
// (models/executor/executor.go ActionType constants).
var actionTypes = []executor.ActionType{
	executor.ActionRestartPod,
	executor.ActionScaleDeployment,
	executor.ActionScaleWorkload,
	executor.ActionDeletePod,
	executor.ActionCreateHPA,
	executor.ActionUpdateHPA,
	executor.ActionUpdateConfigMap,
	executor.ActionUpdateSecret,
	executor.ActionUpdateResourceLimits,
	executor.ActionUpdateDeploymentImage,
	executor.ActionUpdateAnnotations,
	executor.ActionUpdateLabels,
	executor.ActionRolloutRestart,
	executor.ActionRolloutUndo,
}

func actionTypeList() string {
	names := make([]string, len(actionTypes))
	for i, a := range actionTypes {
		names[i] = string(a)
	}
	return strings.Join(names, ", ")
}

type ExecuteOptions struct {
	IO                 *iostreams.IOStreams
	Client             *client.Client
	Confirm            *bool
	Action             string
	Target             string
	Namespace          string
	Kind               string
	Fingerprint        string
	Reason             string
	Risk               string
	Replicas           int32
	MinReplicas        int32
	MaxReplicas        int32
	TargetCPU          int32
	TargetMemory       int32
	Image              string
	ContainerName      string
	Revision           int64
	ExpectedGeneration int64
	ConfigData         map[string]string
	Annotations        map[string]string
	Labels             map[string]string
	Format             string
}

func NewCmdExecute(f *Factory, confirm *bool, runF func(*ExecuteOptions) error) *cobra.Command {
	opts := &ExecuteOptions{Format: "json", Confirm: confirm}
	cmd := &cobra.Command{
		Use:   "execute",
		Short: "Execute a remediation action (requires --confirm)",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if !*opts.Confirm {
				return fmt.Errorf("[ERROR] destructive operation requires --confirm flag (exit_code=2)\n[HINT] add --confirm to proceed")
			}
			if runF != nil {
				return runF(opts)
			}
			return executeRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Action, "action", "a", "", "Action type: "+actionTypeList())
	cmd.Flags().StringVar(&opts.Target, "target", "", "Target resource (namespace/name)")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace")
	cmd.Flags().StringVar(&opts.Kind, "kind", "", "Workload kind for workload-level actions: Deployment/StatefulSet/DaemonSet (default Deployment; scale_workload accepts Deployment/StatefulSet only)")
	cmd.Flags().StringVarP(&opts.Fingerprint, "fingerprint", "f", "", "Alert fingerprint this plan derives from")
	cmd.Flags().StringVarP(&opts.Reason, "reason", "r", "", "Reason for execution")
	cmd.Flags().StringVar(&opts.Risk, "risk", "low", "Risk level: low/medium/high")
	cmd.Flags().Int32Var(&opts.Replicas, "replicas", 0, "Desired replicas for scale_deployment/scale_workload")
	cmd.Flags().Int32Var(&opts.MinReplicas, "min-replicas", 0, "HPA min replicas (create_hpa/update_hpa)")
	cmd.Flags().Int32Var(&opts.MaxReplicas, "max-replicas", 0, "HPA max replicas (create_hpa/update_hpa)")
	cmd.Flags().Int32Var(&opts.TargetCPU, "target-cpu", 0, "HPA target CPU utilization percentage")
	cmd.Flags().Int32Var(&opts.TargetMemory, "target-memory", 0, "HPA target memory utilization percentage (optional)")
	cmd.Flags().StringVar(&opts.Image, "image", "", "Target container image (update_deployment_image)")
	cmd.Flags().StringVar(&opts.ContainerName, "container-name", "", "Target container name (image/resource-limit actions)")
	cmd.Flags().Int64Var(&opts.Revision, "revision", 0, "Target revision for rollout_undo (0 = previous; StatefulSet uses ControllerRevision)")
	cmd.Flags().Int64Var(&opts.ExpectedGeneration, "expected-generation", 0, "Expected metadata.generation of the target (stale-proposal guard)")
	cmd.Flags().StringToStringVar(&opts.ConfigData, "config-data", nil, "ConfigMap/Secret data as k=v pairs (update_configmap/update_secret)")
	cmd.Flags().StringToStringVar(&opts.Annotations, "annotations", nil, "Annotations to patch as k=v pairs (update_annotations)")
	cmd.Flags().StringToStringVar(&opts.Labels, "labels", nil, "Labels to patch as k=v pairs (update_labels)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("action")
	_ = cmd.MarkFlagRequired("target")
	return cmd
}

func executeRun(opts *ExecuteOptions) error {
	plan := executor.ExecutionPlan{
		Action:             executor.ActionType(opts.Action),
		Target:             opts.Target,
		Namespace:          opts.Namespace,
		Kind:               api.NormalizeKind(opts.Kind),
		Fingerprint:        opts.Fingerprint,
		Reason:             opts.Reason,
		Risk:               executor.RiskLevel(opts.Risk),
		Replicas:           opts.Replicas,
		MinReplicas:        opts.MinReplicas,
		MaxReplicas:        opts.MaxReplicas,
		TargetCPU:          opts.TargetCPU,
		TargetMemory:       opts.TargetMemory,
		Image:              opts.Image,
		ContainerName:      opts.ContainerName,
		Revision:           opts.Revision,
		ExpectedGeneration: opts.ExpectedGeneration,
		ConfigData:         opts.ConfigData,
		Annotations:        opts.Annotations,
		Labels:             opts.Labels,
	}
	eapi := api.NewExecutorAPI(opts.Client)
	result, err := eapi.Execute(plan)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

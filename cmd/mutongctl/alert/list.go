package alert

import (
	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	alert_models "gitee.com/tddh/mutong/models/alert"
)

type ListAlertsOptions struct {
	IO           *iostreams.IOStreams
	Client       *client.Client
	Severity     string
	Namespace    string
	ResourceType string
	NodeName     string
	Status       string
	ResourceName string
	Format       string
}

func NewCmdListAlerts(f *Factory, runF func(*ListAlertsOptions) error) *cobra.Command {
	opts := &ListAlertsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List active alerts",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return listAlertsRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Severity, "severity", "S", "", "Alert severity (warning/critical)")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace")
	cmd.Flags().StringVar(&opts.ResourceType, "resource-type", "", "Resource type (Pod/Node/Service/Deployment)")
	cmd.Flags().StringVar(&opts.NodeName, "node-name", "", "Node name")
	cmd.Flags().StringVar(&opts.Status, "status", "", "Alert status (firing/resolved/all; server default firing)")
	cmd.Flags().StringVar(&opts.ResourceName, "resource-name", "", "Resource name")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

// alertListRow is the display row for table/md output; severity comes from
// routing.severity with a fallback to labels["severity"] (server filters
// severity by routing.severity, services/alert/storage.go matchFilters).
type alertListRow struct {
	Fingerprint  string `json:"fingerprint"`
	Status       string `json:"status"`
	Severity     string `json:"severity"`
	AlertName    string `json:"alertname"`
	ResourceType string `json:"resourceType"`
	ResourceName string `json:"resourceName"`
	Namespace    string `json:"namespace"`
	NodeName     string `json:"nodeName"`
}

func listAlertsRun(opts *ListAlertsOptions) error {
	alertAPI := api.NewAlertAPI(opts.Client)
	alerts, err := alertAPI.ListAlerts(api.AlertListFilters{
		Severity:     opts.Severity,
		Namespace:    opts.Namespace,
		ResourceType: opts.ResourceType,
		NodeName:     opts.NodeName,
		Status:       opts.Status,
		ResourceName: opts.ResourceName,
	})
	if err != nil {
		return err
	}
	if opts.Format == "table" || opts.Format == "md" || opts.Format == "markdown" {
		rows := make([]alertListRow, 0, len(alerts))
		for i := range alerts {
			a := &alerts[i]
			rows = append(rows, alertListRow{
				Fingerprint:  a.Fingerprint,
				Status:       a.Status,
				Severity:     displaySeverity(a),
				AlertName:    a.Labels["alertname"],
				ResourceType: a.ResourceType,
				ResourceName: a.ResourceName,
				Namespace:    a.Namespace,
				NodeName:     a.NodeName,
			})
		}
		return format.Print(opts.IO.Out, opts.Format, rows, opts.IO.ColorEnabled())
	}
	return format.Print(opts.IO.Out, opts.Format, alerts, opts.IO.ColorEnabled())
}

func displaySeverity(a *alert_models.ProcessedAlert) string {
	if a.Routing.Severity != "" {
		return a.Routing.Severity
	}
	return a.Labels["severity"]
}

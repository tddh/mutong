package inspect

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
	"gitee.com/tddh/mutong/models/inspection"
)

// NewCmdInspectRules groups inspection rule management subcommands.
// command 类型规则（--check-type command 或 checkConfig.type=command）需要 admin 角色/--admin-key。
func NewCmdInspectRules(f *Factory, confirm *bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rules",
		Short: "Manage inspection rules (command-type rules require admin)",
	}
	cmd.AddCommand(NewCmdRulesList(f, nil))
	cmd.AddCommand(NewCmdRulesCreate(f, nil))
	cmd.AddCommand(NewCmdRulesUpdate(f, nil))
	cmd.AddCommand(NewCmdRulesDelete(f, confirm, nil))
	cmd.AddCommand(NewCmdRulesToggle(f, nil))
	return cmd
}

// ruleFlags 是 create/update 共用的规则字段 flags。
type ruleFlags struct {
	Name        string
	Query       string
	CheckType   string
	CheckConfig string
	Severity    string
	Suggestion  string
	Description string
	Enabled     bool
}

func addRuleFlags(cmd *cobra.Command, rf *ruleFlags) {
	cmd.Flags().StringVar(&rf.Name, "name", "", "Rule name (unique)")
	cmd.Flags().StringVar(&rf.Query, "query", "", "Query expression for the check")
	cmd.Flags().StringVar(&rf.CheckType, "check-type", "", "Check type (command-type rules require admin)")
	cmd.Flags().StringVar(&rf.CheckConfig, "check-config", "", "Check config JSON")
	cmd.Flags().StringVar(&rf.Severity, "severity", "warning", "Severity: critical/warning/info")
	cmd.Flags().StringVar(&rf.Suggestion, "suggestion", "", "Remediation suggestion")
	cmd.Flags().StringVar(&rf.Description, "description", "", "Rule description")
	cmd.Flags().BoolVar(&rf.Enabled, "enabled", true, "Whether the rule is enabled")
}

func (rf *ruleFlags) toModel() inspection.InspectionRuleModel {
	return inspection.InspectionRuleModel{
		Name:        rf.Name,
		Description: rf.Description,
		Query:       rf.Query,
		CheckType:   rf.CheckType,
		CheckConfig: rf.CheckConfig,
		Severity:    rf.Severity,
		Suggestion:  rf.Suggestion,
		Enabled:     rf.Enabled,
	}
}

// --- list ---

type RulesListOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdRulesList(f *Factory, runF func(*RulesListOptions) error) *cobra.Command {
	opts := &RulesListOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List inspection rules",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return rulesListRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func rulesListRun(opts *RulesListOptions) error {
	a := api.NewRulesAPI(opts.Client)
	rules, err := a.List()
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, rules, opts.IO.ColorEnabled())
}

// --- create ---

type RulesCreateOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Rule   ruleFlags
	Format string
}

func NewCmdRulesCreate(f *Factory, runF func(*RulesCreateOptions) error) *cobra.Command {
	opts := &RulesCreateOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an inspection rule (command-type rules require admin)",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return rulesCreateRun(opts)
		},
	}
	addRuleFlags(cmd, &opts.Rule)
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("query")
	_ = cmd.MarkFlagRequired("check-type")
	_ = cmd.MarkFlagRequired("check-config")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func rulesCreateRun(opts *RulesCreateOptions) error {
	a := api.NewRulesAPI(opts.Client)
	created, err := a.Create(opts.Rule.toModel())
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, created, opts.IO.ColorEnabled())
}

// --- update ---

type RulesUpdateOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	ID     uint
	Rule   ruleFlags
	Format string
}

func NewCmdRulesUpdate(f *Factory, runF func(*RulesUpdateOptions) error) *cobra.Command {
	opts := &RulesUpdateOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an inspection rule (command-type rules require admin)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseUint(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("[ERROR] invalid rule id %q: must be a positive integer", args[0])
			}
			opts.IO = f.IO
			opts.Client = f.Client
			opts.ID = uint(id)
			if runF != nil {
				return runF(opts)
			}
			return rulesUpdateRun(opts)
		},
	}
	addRuleFlags(cmd, &opts.Rule)
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("query")
	_ = cmd.MarkFlagRequired("check-type")
	_ = cmd.MarkFlagRequired("check-config")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func rulesUpdateRun(opts *RulesUpdateOptions) error {
	a := api.NewRulesAPI(opts.Client)
	updated, err := a.Update(opts.ID, opts.Rule.toModel())
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, updated, opts.IO.ColorEnabled())
}

// --- delete ---

type RulesDeleteOptions struct {
	IO      *iostreams.IOStreams
	Client  *client.Client
	Confirm *bool
	ID      uint
	Format  string
}

func NewCmdRulesDelete(f *Factory, confirm *bool, runF func(*RulesDeleteOptions) error) *cobra.Command {
	opts := &RulesDeleteOptions{Format: "json", Confirm: confirm}
	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete an inspection rule (requires --confirm)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if !*opts.Confirm {
				return fmt.Errorf("[ERROR] destructive operation requires --confirm flag (exit_code=2)\n[HINT] add --confirm to proceed")
			}
			id, err := strconv.ParseUint(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("[ERROR] invalid rule id %q: must be a positive integer", args[0])
			}
			opts.IO = f.IO
			opts.Client = f.Client
			opts.ID = uint(id)
			if runF != nil {
				return runF(opts)
			}
			return rulesDeleteRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func rulesDeleteRun(opts *RulesDeleteOptions) error {
	a := api.NewRulesAPI(opts.Client)
	result, err := a.Delete(opts.ID)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

// --- toggle ---

type RulesToggleOptions struct {
	IO      *iostreams.IOStreams
	Client  *client.Client
	ID      uint
	Enabled bool
	Format  string
}

func NewCmdRulesToggle(f *Factory, runF func(*RulesToggleOptions) error) *cobra.Command {
	opts := &RulesToggleOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "toggle <id>",
		Short: "Enable or disable an inspection rule",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseUint(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("[ERROR] invalid rule id %q: must be a positive integer", args[0])
			}
			opts.IO = f.IO
			opts.Client = f.Client
			opts.ID = uint(id)
			if runF != nil {
				return runF(opts)
			}
			return rulesToggleRun(opts)
		},
	}
	cmd.Flags().BoolVar(&opts.Enabled, "enabled", true, "Set rule enabled state")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func rulesToggleRun(opts *RulesToggleOptions) error {
	a := api.NewRulesAPI(opts.Client)
	result, err := a.Toggle(opts.ID, opts.Enabled)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

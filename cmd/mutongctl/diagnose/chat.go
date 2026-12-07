package diagnose

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

// NewCmdChat creates the diagnose chat command group.
func NewCmdChat(f *Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "chat",
		Short: "Interactive diagnosis chat sessions",
	}
	cmd.AddCommand(NewCmdChatContext(f, nil))
	cmd.AddCommand(NewCmdChatAsk(f, nil))
	cmd.AddCommand(NewCmdChatSessions(f, nil))
	cmd.AddCommand(NewCmdChatSessionGet(f, nil))
	cmd.AddCommand(NewCmdChatSessionDelete(f, nil))
	cmd.AddCommand(NewCmdChatByAlert(f, nil))
	cmd.AddCommand(NewCmdChatClose(f, nil))
	return cmd
}

// ChatContextOptions holds the options for chat context.
type ChatContextOptions struct {
	IO               *iostreams.IOStreams
	Client           *client.Client
	AlertFingerprint string
	ResourceKind     string
	ResourceName     string
	Namespace        string
	Description      string
	Format           string
}

func NewCmdChatContext(f *Factory, runF func(*ChatContextOptions) error) *cobra.Command {
	opts := &ChatContextOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "context",
		Short: "Build a diagnosis chat context and initial messages",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return chatContextRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.AlertFingerprint, "alert-fingerprint", "f", "", "Alert fingerprint")
	cmd.Flags().StringVar(&opts.ResourceKind, "resource-kind", "", "Resource kind, e.g. Pod/Deployment")
	cmd.Flags().StringVar(&opts.ResourceName, "resource-name", "", "Resource name")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace")
	cmd.Flags().StringVar(&opts.Description, "description", "", "Free-form problem description")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func chatContextRun(opts *ChatContextOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.ChatContext(api.ChatContextRequest{
		AlertFingerprint: opts.AlertFingerprint,
		ResourceKind:     api.NormalizeKind(opts.ResourceKind),
		ResourceName:     opts.ResourceName,
		Namespace:        opts.Namespace,
		Description:      opts.Description,
	})
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

// ChatAskOptions holds the options for chat ask.
type ChatAskOptions struct {
	IO           *iostreams.IOStreams
	Client       *client.Client
	SessionID    string
	Message      string
	ResourceKind string
	ResourceName string
	Namespace    string
	Format       string
}

func NewCmdChatAsk(f *Factory, runF func(*ChatAskOptions) error) *cobra.Command {
	opts := &ChatAskOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "ask",
		Short: "Ask the diagnosis assistant (LLM call, non-destructive)",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return chatAskRun(opts)
		},
	}
	cmd.Flags().StringVar(&opts.SessionID, "session-id", "", "Existing session ID (empty starts a new session)")
	cmd.Flags().StringVarP(&opts.Message, "message", "m", "", "User message (required)")
	cmd.Flags().StringVar(&opts.ResourceKind, "resource-kind", "", "Resource kind hint, e.g. Pod/Deployment")
	cmd.Flags().StringVar(&opts.ResourceName, "resource-name", "", "Resource name hint")
	cmd.Flags().StringVarP(&opts.Namespace, "namespace", "n", "", "K8s namespace hint")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("message")
	return cmd
}

func chatAskRun(opts *ChatAskOptions) error {
	messages := []api.ChatMessage{{
		ID:        fmt.Sprintf("msg_user_%d", time.Now().UnixNano()),
		Role:      "user",
		Content:   opts.Message,
		Timestamp: time.Now(),
	}}
	ctx := map[string]string{}
	if kind := api.NormalizeKind(opts.ResourceKind); kind != "" {
		ctx["resource_kind"] = kind
	}
	if opts.ResourceName != "" {
		ctx["resource_name"] = opts.ResourceName
	}
	if opts.Namespace != "" {
		ctx["namespace"] = opts.Namespace
	}
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.ChatAsk(opts.SessionID, messages, ctx)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

// ChatSessionsOptions holds the options for chat sessions.
type ChatSessionsOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Limit  int
	Offset int
	Format string
}

func NewCmdChatSessions(f *Factory, runF func(*ChatSessionsOptions) error) *cobra.Command {
	opts := &ChatSessionsOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "sessions",
		Short: "List your diagnosis chat sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return chatSessionsRun(opts)
		},
	}
	cmd.Flags().IntVar(&opts.Limit, "limit", 0, "Max sessions to return (server default 20, max 50)")
	cmd.Flags().IntVar(&opts.Offset, "offset", 0, "Pagination offset")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func chatSessionsRun(opts *ChatSessionsOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.ListSessions(opts.Limit, opts.Offset)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

// ChatSessionGetOptions holds the options for chat session-get.
type ChatSessionGetOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	ID     string
	Format string
}

func NewCmdChatSessionGet(f *Factory, runF func(*ChatSessionGetOptions) error) *cobra.Command {
	opts := &ChatSessionGetOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "session-get <id>",
		Short: "Get a chat session with messages and context",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.ID = args[0]
			if runF != nil {
				return runF(opts)
			}
			return chatSessionGetRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func chatSessionGetRun(opts *ChatSessionGetOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.GetSession(opts.ID)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

// ChatSessionDeleteOptions holds the options for chat session-delete.
type ChatSessionDeleteOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	ID     string
	Format string
}

func NewCmdChatSessionDelete(f *Factory, runF func(*ChatSessionDeleteOptions) error) *cobra.Command {
	opts := &ChatSessionDeleteOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "session-delete <id>",
		Short: "Delete a chat session permanently (owner only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.ID = args[0]
			if runF != nil {
				return runF(opts)
			}
			return chatSessionDeleteRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func chatSessionDeleteRun(opts *ChatSessionDeleteOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.DeleteSession(opts.ID)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

// ChatByAlertOptions holds the options for chat by-alert.
type ChatByAlertOptions struct {
	IO          *iostreams.IOStreams
	Client      *client.Client
	Fingerprint string
	Format      string
}

func NewCmdChatByAlert(f *Factory, runF func(*ChatByAlertOptions) error) *cobra.Command {
	opts := &ChatByAlertOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "by-alert",
		Short: "Find the active chat session for an alert fingerprint",
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return chatByAlertRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Fingerprint, "fingerprint", "f", "", "Alert fingerprint (required)")
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	_ = cmd.MarkFlagRequired("fingerprint")
	return cmd
}

func chatByAlertRun(opts *ChatByAlertOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.SessionByAlert(opts.Fingerprint)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

// ChatCloseOptions holds the options for chat close.
type ChatCloseOptions struct {
	IO        *iostreams.IOStreams
	Client    *client.Client
	SessionID string
	Format    string
}

func NewCmdChatClose(f *Factory, runF func(*ChatCloseOptions) error) *cobra.Command {
	opts := &ChatCloseOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "close <session-id>",
		Short: "Close an active chat session",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			opts.SessionID = args[0]
			if runF != nil {
				return runF(opts)
			}
			return chatCloseRun(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func chatCloseRun(opts *ChatCloseOptions) error {
	dapi := api.NewDiagnosisAPI(opts.Client)
	result, err := dapi.CloseChat(opts.SessionID)
	if err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, result, opts.IO.ColorEnabled())
}

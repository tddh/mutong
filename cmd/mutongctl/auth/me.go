package auth

import (
	"context"
	"encoding/json"

	"github.com/spf13/cobra"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/format"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type MeOptions struct {
	IO     *iostreams.IOStreams
	Client *client.Client
	Format string
}

func NewCmdMe(f *Factory, runF func(*MeOptions) error) *cobra.Command {
	opts := &MeOptions{Format: "json"}
	cmd := &cobra.Command{
		Use:   "me",
		Short: "Show the authenticated user (server-side identity)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.IO = f.IO
			opts.Client = f.Client
			if runF != nil {
				return runF(opts)
			}
			return runMe(opts)
		},
	}
	cmd.Flags().StringVarP(&opts.Format, "output", "o", "json", "Output format: json/table/md/yaml")
	return cmd
}

func runMe(opts *MeOptions) error {
	// GET /api/auth/me returns a bare user object
	// (controllers/auth_controller.go Me: id/uuid/username/email/display_name/role/auth_provider).
	data, err := opts.Client.Do(context.Background(), "GET", "/api/auth/me", nil)
	if err != nil {
		return err
	}
	var user map[string]any
	if err := json.Unmarshal(data, &user); err != nil {
		return err
	}
	return format.Print(opts.IO.Out, opts.Format, user, opts.IO.ColorEnabled())
}

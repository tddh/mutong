package terminal

import (
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
	"golang.org/x/term"

	"gitee.com/tddh/mutong/cmd/mutongctl/internal/api"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/client"
	"gitee.com/tddh/mutong/cmd/mutongctl/internal/iostreams"
)

type Factory struct {
	IO     *iostreams.IOStreams
	Client *client.Client
}

// shellNames are the user-facing shell choices.
var shellNames = []string{"/bin/sh", "bash", "ash", "zsh", "dash"}

// normalizeShell maps a shell choice to the server whitelist
// (controllers/terminal_controller.go:279-283: /bin/sh, /bin/bash, /bin/ash,
// /bin/zsh, /bin/dash; anything else silently falls back to /bin/sh there).
func normalizeShell(shell string) (string, bool) {
	for _, s := range shellNames {
		if shell == s {
			if shell == "/bin/sh" {
				return shell, true
			}
			return "/bin/" + shell, true
		}
	}
	return "", false
}

func NewCmdTerminal(f *Factory) *cobra.Command {
	var namespace, pod, container, cluster, shell string
	cmd := &cobra.Command{
		Use:   "terminal",
		Short: "Start a WebSocket terminal to a K8s pod (human-only)",
		Long: `Opens an interactive WebSocket terminal session to a Kubernetes pod container.

This command is designed for interactive human use and forwards stdin/stdout
through a WebSocket connection.

Non-interactive discovery subcommands (namespaces/pods/containers) do not
require a TTY.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !f.IO.IsStdoutTTY() {
				return fmt.Errorf("terminal requires a TTY")
			}
			wsShell, ok := normalizeShell(shell)
			if !ok {
				return fmt.Errorf("invalid shell %q (allowed: /bin/sh, bash, ash, zsh, dash)", shell)
			}
			return terminalRun(f, cluster, namespace, pod, container, wsShell)
		},
	}
	cmd.Flags().StringVarP(&namespace, "namespace", "n", "default", "K8s namespace")
	cmd.Flags().StringVarP(&pod, "pod", "p", "", "Pod name")
	cmd.Flags().StringVarP(&container, "container", "c", "", "Container name (optional)")
	cmd.Flags().StringVar(&cluster, "cluster", "", "Cluster name (optional, server default)")
	cmd.Flags().StringVar(&shell, "shell", "/bin/sh", "Shell to start (/bin/sh, bash, ash, zsh, dash)")
	_ = cmd.MarkFlagRequired("pod")
	cmd.AddCommand(NewCmdTerminalNamespaces(f, nil))
	cmd.AddCommand(NewCmdTerminalPods(f, nil))
	cmd.AddCommand(NewCmdTerminalContainers(f, nil))
	return cmd
}

func terminalRun(f *Factory, cluster, namespace, pod, container, shell string) error {
	path := api.BuildPath("/api/v1/terminal/ws", map[string]string{
		"cluster":   cluster,
		"namespace": namespace,
		"pod":       pod,
		"container": container,
		"shell":     shell,
	})

	ws := client.NewWSClient(f.Client.BaseURL(), f.Client.Token())
	conn, err := ws.Dial(path)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	oldState, err := term.MakeRaw(int(os.Stdin.Fd()))
	if err != nil {
		return fmt.Errorf("setting terminal raw mode: %w", err)
	}
	defer func() { _ = term.Restore(int(os.Stdin.Fd()), oldState) }()

	done := make(chan struct{})
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)

	go func() {
		defer close(done)
		_, _ = io.Copy(conn.UnderlyingConn(), os.Stdin)
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
	}()

	go func() {
		_, _ = io.Copy(os.Stdout, conn.UnderlyingConn())
		done <- struct{}{}
	}()

	select {
	case <-done:
	case <-interrupt:
		_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
		<-done
	}

	return nil
}

package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
	"github.com/yachiko/clerk/internal/ui"
)

// InitBrowseCommand initializes the BROWSE command
func InitBrowseCommand() *cobra.Command {
	browseCmd := &cobra.Command{
		Use:   "browse",
		Short: "Interactively browse secrets in AWS Parameter Store",
		Long: `Start an interactive terminal UI to browse and manage secrets.

Keyboard shortcuts:
  Navigation:
    ↑/↓, j/k     Move selection up/down
    PgUp/PgDn    Move page up/down
    Home/End     Jump to first/last item
    
  Actions:
    d, Enter     Describe selected secret
    c            Copy secret value to clipboard
    e            Edit secret in $EDITOR
    Delete       Delete secret (with confirmation)
    
  View:
    /            Search/filter
    t            Toggle tree/flat view
    Space        Expand/collapse (tree view)
    
  General:
    q            Quit / Back
    Esc          Cancel search / Close describe

Examples:
  clerk browse
  clerk browse --profile production`,
		RunE: runBrowse,
	}

	return browseCmd
}

// newBrowseProgram configures the terminal for the browse UI. Cell motion is the
// narrowest mouse mode that still reports the wheel; reporting all motion would
// redraw the screen on every pointer movement.
func newBrowseProgram(model tea.Model, opts ...tea.ProgramOption) *tea.Program {
	return tea.NewProgram(model, append([]tea.ProgramOption{tea.WithAltScreen(), tea.WithMouseCellMotion()}, opts...)...)
}

func runBrowse(cmd *cobra.Command, args []string) error {
	// Short timeout for initial setup only
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Load config
	cfgMgr, err := config.NewManager()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	cfg := cfgMgr.Get()

	// Create AWS client
	awsOpts, err := resolveAWSOptions(cmd, cfg)
	if err != nil {
		return err
	}

	client, err := aws.NewClient(ctx, awsOpts)
	if err != nil {
		return fmt.Errorf("failed to create AWS client: %w", err)
	}

	// Initialize cache with region and account ID
	cacheMgr, err := cache.NewManager(cfg, client.GetRegion(), client.GetAccountID(), client.GetBackend())
	if err != nil {
		return fmt.Errorf("failed to initialize cache: %w", err)
	}

	// Create and run UI immediately - background refresh will load data
	model := ui.NewModel(client, cacheMgr, cfg)
	return runBrowseProgram(newBrowseProgram(model), func() {
		// Best effort: clipboard tools also fail when the clipboard is empty.
		_ = model.Close()
	})
}

// runBrowseProgram runs the UI and calls cleanup on every way out. Bubble Tea
// ends the program itself on SIGINT and SIGTERM; SIGHUP, sent when the terminal
// is closed, would otherwise kill the process before cleanup could run.
func runBrowseProgram(p *tea.Program, cleanup func()) error {
	defer cleanup()

	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	defer signal.Stop(hangup)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-hangup:
			p.Quit()
		case <-done:
		}
	}()

	if _, err := p.Run(); err != nil {
		return fmt.Errorf("UI error: %w", err)
	}
	return nil
}

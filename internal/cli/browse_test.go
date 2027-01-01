package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// initModel runs one command on start and is otherwise inert.
type initModel struct{ init tea.Cmd }

func (m initModel) Init() tea.Cmd                       { return m.init }
func (m initModel) Update(tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (m initModel) View() string                        { return "" }

func TestBrowseProgramTerminalModes(t *testing.T) {
	var out bytes.Buffer
	p := newBrowseProgram(initModel{init: tea.Quit}, tea.WithInput(nil), tea.WithOutput(&out))
	if _, err := p.Run(); err != nil {
		t.Fatal(err)
	}
	for sequence, want := range map[string]bool{
		"\x1b[?1049h": true,  // alternate screen
		"\x1b[?1002h": true,  // mouse cell motion
		"\x1b[?1003h": false, // all mouse motion
	} {
		if got := strings.Contains(out.String(), sequence); got != want {
			t.Errorf("output contains %q = %v, want %v", sequence, got, want)
		}
	}
}

func TestBrowseCleansUpOnEveryExit(t *testing.T) {
	run := func(t *testing.T, ctx context.Context, init tea.Cmd) error {
		t.Helper()
		cleanups := 0
		p := newBrowseProgram(initModel{init: init}, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard))
		err := runBrowseProgram(p, func() { cleanups++ })
		if cleanups != 1 {
			t.Errorf("cleanup ran %d times, want once", cleanups)
		}
		return err
	}

	t.Run("quit", func(t *testing.T) {
		if err := run(t, context.Background(), tea.Quit); err != nil {
			t.Error(err)
		}
	})
	t.Run("killed", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := run(t, ctx, nil); !errors.Is(err, tea.ErrProgramKilled) {
			t.Errorf("err = %v, want ErrProgramKilled", err)
		}
	})

	if runtime.GOOS == "windows" {
		return // a process cannot send itself these signals there
	}
	for sig, want := range map[syscall.Signal]error{
		syscall.SIGHUP:  nil,
		syscall.SIGTERM: nil,
		syscall.SIGINT:  tea.ErrInterrupted,
	} {
		t.Run(sig.String(), func(t *testing.T) {
			// Keep the signal from killing the test process, and repeat it
			// because Bubble Tea subscribes to signals asynchronously.
			guard := make(chan os.Signal, 1)
			signal.Notify(guard, sig)
			defer signal.Stop(guard)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			self, err := os.FindProcess(os.Getpid())
			if err != nil {
				t.Fatal(err)
			}
			init := func() tea.Msg {
				for ctx.Err() == nil {
					_ = self.Signal(sig)
					time.Sleep(20 * time.Millisecond)
				}
				return nil
			}
			if err := run(t, ctx, init); !errors.Is(err, want) {
				t.Errorf("err = %v, want %v", err, want)
			}
		})
	}
}

package ui

import (
	"errors"
	"net/url"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// apiError is the part of smithy.APIError needed to describe an AWS failure.
type apiError interface {
	error
	ErrorCode() string
	ErrorMessage() string
}

// errorDetail describes the cause of a failed AWS call on one line, without
// the request metadata that the SDK wraps around it.
func errorDetail(err error) string {
	var apiErr apiError
	if errors.As(err, &apiErr) {
		return apiErrorDetail(apiErr.ErrorCode(), strings.Join(strings.Fields(apiErr.ErrorMessage()), " "))
	}
	text := strings.Join(strings.Fields(err.Error()), " ")
	// The SDK has no typed error for reaching the end of the credential chain,
	// where it may wrap a failed request to the instance metadata service.
	if strings.Contains(text, "no EC2 IMDS role found") {
		return "no AWS credentials found"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return "cannot reach AWS: " + urlErr.Err.Error()
	}
	return text
}

// changeErrorDetail is errorDetail for operations of several steps. It keeps
// clerk's own account of the step that failed and of what was already changed.
func changeErrorDetail(err error) string {
	step, _, ok := strings.Cut(err.Error(), "operation error ") // where the SDK's text begins
	if !ok {
		return errorDetail(err)
	}
	return step + errorDetail(err)
}

func apiErrorDetail(code, message string) string {
	// Put the denied action and resource before the caller, so that they
	// survive truncation on narrow terminals.
	if caller, denied, ok := strings.Cut(message, " is not authorized to perform: "); ok {
		message = "not authorized: " + strings.Replace(denied, " on resource: ", " on ", 1) + " (" + caller + ")"
	}
	if code == "ExpiredToken" || code == "ExpiredTokenException" {
		message += " (renew your AWS credentials and restart clerk)"
	}
	if message == "" {
		return code
	}
	return code + ": " + message
}

// maxErrorLines limits how much of the view an error can take up.
const maxErrorLines = 8

// errorIndent is the width of the marker in front of an error.
const errorIndent = 4

// isLongError reports whether an error does not fit on one line.
func (m Model) isLongError(text string) bool {
	return m.state.Width > 0 && lipgloss.Width(text)+errorIndent > m.state.Width
}

// errorLines wraps the current error to the terminal width. It is cut short
// only if the views would otherwise not fit the terminal height.
func (m Model) errorLines() []string {
	text, width := m.state.ErrorMessage, m.state.Width-errorIndent
	if !m.isLongError(text) || width < 1 {
		return []string{text}
	}
	// The describe view needs 16 lines besides the error.
	limit := max(1, min(maxErrorLines, m.state.Height-16))
	if limit == 1 {
		return []string{truncateLine(text, width)}
	}
	lines := strings.Split(lipgloss.NewStyle().Width(width).Render(text), "\n")
	if len(lines) > limit {
		rest := strings.Join(strings.Fields(strings.Join(lines[limit-1:], " ")), " ")
		lines = append(lines[:limit-1], truncateLine(rest, width))
	}
	return lines
}

// extraErrorLines is the number of lines an error takes from the view above it.
func (m Model) extraErrorLines() int {
	if m.state.ErrorMessage == "" {
		return 0
	}
	return len(m.errorLines()) - 1
}

// renderError renders the current error for the status area.
func (m Model) renderError() string {
	lines := m.errorLines()
	for i, line := range lines {
		marker := "    "
		if i == 0 {
			marker = "  ✗ "
		}
		lines[i] = errorStyle.Render(marker + strings.TrimRight(line, " "))
	}
	return strings.Join(lines, "\n")
}

// truncateLine shortens text to width columns, marking the cut with an
// ellipsis. A non-positive width means that the terminal size is unknown.
func truncateLine(text string, width int) string {
	if width <= 0 || lipgloss.Width(text) <= width {
		return text
	}
	used := 0
	for i, r := range text {
		used += lipgloss.Width(string(r))
		if used > width-1 {
			return text[:i] + "…"
		}
	}
	return text
}

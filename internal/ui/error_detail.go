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

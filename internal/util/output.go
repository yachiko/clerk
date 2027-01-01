package util

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// OutputFormat represents the output format
type OutputFormat string

const (
	OutputPlain OutputFormat = "plain"
	OutputJSON  OutputFormat = "json"
)

// Formatter handles output formatting
type Formatter struct {
	format OutputFormat
	writer io.Writer
}

// NewFormatter creates a new output formatter
func NewFormatter(format string, writer io.Writer) *Formatter {
	f := OutputFormat(strings.ToLower(format))
	if f != OutputJSON {
		f = OutputPlain
	}
	return &Formatter{
		format: f,
		writer: writer,
	}
}

// Print outputs data in the configured format
func (f *Formatter) Print(data any) error {
	if f.format == OutputJSON {
		return f.printJSON(data)
	}
	return f.printPlain(data)
}

func (f *Formatter) printJSON(data any) error {
	encoder := json.NewEncoder(f.writer)
	encoder.SetIndent("", "  ")
	return encoder.Encode(data)
}

func (f *Formatter) printPlain(data any) error {
	_, err := fmt.Fprintln(f.writer, data)
	return err
}

// MaskValue masks a secret value
func MaskValue(value string) string {
	return "********"
}

// SanitizeTerminal makes untrusted text safe for human terminal rendering.
// Newline, tab, and ordinary Unicode remain readable; controls are escaped.
func SanitizeTerminal(value string) string {
	var out strings.Builder
	for _, r := range value {
		switch {
		case r == '\n' || r == '\t':
			out.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&out, "\\x%02x", r)
		case r >= 0x80 && r <= 0x9f:
			fmt.Fprintf(&out, "\\u%04x", r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

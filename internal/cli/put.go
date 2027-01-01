package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"strings"
	"time"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
	"github.com/yachiko/clerk/internal/util"
	"golang.org/x/term"
)

var (
	putTags     string
	putType     string
	putKMSKeyID string
	putFile     string
	putStdin    bool

	putOverwrite bool
)

// InitPutCommand initializes the PUT command
func InitPutCommand() *cobra.Command {
	putCmd := &cobra.Command{
		Use:   "put <name> [value]",
		Short: "Create or update a secret in AWS Parameter Store",
		Long: `Create a new secret or update an existing one in AWS Parameter Store.

Without a value, put asks for it at the terminal and does not show it. Prefer
this, --file or --stdin for secrets: a positional value is visible in the process
list and is saved in the shell history.

Positional values are literal. Use --file or --stdin for exact bytes.

Replacing an existing parameter asks for confirmation. Pass --overwrite to skip
the question; it is required in scripts, with --stdin and with --output json.

Examples:
  # Create a secret, entering the value at a hidden prompt
  clerk put "/dev/db_password"

  # Create a secret with a string value
  clerk put "/dev/db_password" "mypassword123"

  # Create a secret from a file
  clerk put "/dev/api_key" --file ./secrets/api_key.txt

  # Create a secret from standard input
  printf '%s' "$API_KEY" | clerk put "/dev/api_key" --stdin

  # Replace an existing secret without confirmation
  clerk put "/dev/db_password" "mynewpassword" --overwrite

  # Create with tags
  clerk put "/dev/db_password" "mypassword123" --tags "env=dev,team=backend"

  # Create as StringList
  clerk put "/dev/allowed_ips" "10.0.0.1,10.0.0.2" --type StringList

  # Create with custom KMS key
  clerk put "/prod/secret" "value" --kms-key-id "alias/my-key"`,
		Args: validatePutArgs,
		RunE: runPut,
	}

	putCmd.Flags().StringVar(&putTags, "tags", "", "Tags in format key1=value1,key2=value2")
	putCmd.Flags().StringVar(&putType, "type", "", "Parameter type: String, StringList, SecureString")
	putCmd.Flags().StringVar(&putKMSKeyID, "kms-key-id", "", "KMS key ID for SecureString encryption")
	putCmd.Flags().StringVar(&putFile, "file", "", "Read an exact value from this file")
	putCmd.Flags().BoolVar(&putStdin, "stdin", false, "Read an exact value from standard input")
	putCmd.Flags().BoolVar(&putOverwrite, "overwrite", false, "Replace an existing parameter without confirmation")

	return putCmd
}

func runPut(cmd *cobra.Command, args []string) error {
	if err := requireWritableBackend(); err != nil {
		return err
	}

	name := args[0]
	valueOrFile := ""
	if len(args) == 2 {
		valueOrFile = args[1]
	}

	if err := validateParameterIdentifier(name, false); err != nil {
		return err
	}

	// Load config
	cfgMgr, err := config.NewManager()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	cfg := cfgMgr.Get()

	var value string
	if needsPrompt(args) {
		value, err = promptValue(name)
	} else {
		value, err = resolveValue(valueOrFile, putFile, putStdin, os.Stdin)
	}
	if err != nil {
		return fmt.Errorf("failed to resolve value: %w", err)
	}

	// Parse tags
	tags, err := parseTags(putTags)
	if err != nil {
		return fmt.Errorf("failed to parse tags: %w", err)
	}

	// The timeout starts here so that it does not cover time spent at the prompt.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Create AWS client
	awsOpts, err := resolveAWSOptions(cmd, cfg)
	if err != nil {
		return err
	}

	client, err := aws.NewClient(ctx, awsOpts)
	if err != nil {
		return fmt.Errorf("failed to create AWS client: %w", err)
	}

	// Check if parameter exists (to determine if we're creating or updating)
	existing, err := client.GetParameter(ctx, name, false)
	isUpdate := err == nil
	if err != nil && !aws.IsParameterNotFoundError(err) {
		return fmt.Errorf("failed to check existing parameter: %w", err)
	}
	interactive := !putStdin && isTerminal(os.Stdin) && isTerminal(os.Stderr)
	switch decideExisting(isUpdate, putOverwrite, interactive, globalOpts.Output == "json") {
	case existingRefuse:
		return overwriteRequiredError(name)
	case existingConfirm:
		confirmed, err := confirmReplace(os.Stdin, os.Stderr, name, existing, client.GetAccountID(), client.GetRegion())
		if err != nil {
			return err
		}
		if !confirmed {
			_, _ = fmt.Fprintln(os.Stderr, "Cancelled: the parameter was not changed")
			return nil
		}
		// Time spent at the prompt must not count against the AWS calls.
		ctx, cancel = context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
	case existingProceed:
	}
	paramType := putType
	if paramType == "" && existing != nil {
		paramType = existing.Type
	}
	if paramType == "" {
		paramType = cfg.DefaultType
	}
	if !isValidParamType(paramType) {
		return fmt.Errorf("invalid parameter type: %s (valid: String, StringList, SecureString)", paramType)
	}
	kmsKeyID := putKMSKeyID
	if kmsKeyID == "" && existing != nil && paramType == "SecureString" {
		metadata, metadataErr := client.GetParameterMetadata(ctx, existing.Name)
		if metadataErr != nil {
			return fmt.Errorf("failed to read existing encryption metadata: %w", metadataErr)
		}
		kmsKeyID = metadata.KMSKeyID
	}

	// Prepare input
	input := &aws.PutParameterInput{
		Name:      name,
		Value:     value,
		Type:      paramType,
		Overwrite: isUpdate,
		KMSKeyID:  kmsKeyID,
		Tags:      tags,
	}

	// Put parameter
	output, err := client.PutParameter(ctx, input)
	if err != nil {
		return fmt.Errorf("failed to put parameter: %w", err)
	}

	// Update cache with region and account ID
	cacheMgr, err := cache.NewManager(cfg, client.GetRegion(), client.GetAccountID(), client.GetBackend())
	if err == nil {
		var cached *cache.CacheEntry
		if isUpdate {
			cached, _ = cacheMgr.Get(name)
		}
		cacheEntry := putCacheEntry(cached, isUpdate, tags)
		cacheEntry.Name = name
		cacheEntry.Type = paramType
		cacheEntry.Version = output.Version
		cacheEntry.LastModifiedDate = time.Now()
		_ = cacheMgr.Update(cacheEntry)
	}

	// Output result
	if globalOpts.Output == "json" {
		formatter := util.NewFormatter("json", os.Stdout)
		result := map[string]any{
			"name":    name,
			"version": output.Version,
			"type":    paramType,
			"action":  "updated",
		}
		if !isUpdate {
			result["action"] = "created"
		}
		if len(tags) > 0 {
			result["tags"] = tags
		}
		return formatter.Print(result)
	}

	// Plain output
	action := "Created"
	if isUpdate {
		action = "Updated"
	}
	color.Green("%s parameter: %s (version %d)", action, name, output.Version)

	if len(tags) > 0 {
		color.Cyan("Tags: %s", formatTags(tags))
	}

	return nil
}

// putCacheEntry returns what is known about the tags and history of a parameter
// after a put that sent tags. A create sets exactly those tags. An update adds
// them to the existing ones, which are known only if the parameter was cached.
func putCacheEntry(cached *cache.CacheEntry, isUpdate bool, tags map[string]string) cache.CacheEntry {
	if !isUpdate {
		return cache.CacheEntry{Tags: tags, TagsComplete: true, TagsFetchedAt: time.Now()}
	}
	if cached == nil {
		return cache.CacheEntry{Tags: tags}
	}
	entry := *cached
	entry.Tags = make(map[string]string, len(cached.Tags)+len(tags))
	maps.Copy(entry.Tags, cached.Tags)
	maps.Copy(entry.Tags, tags)
	return entry
}

// existingAction is what put does about a parameter that may already exist.
type existingAction int

const (
	existingProceed existingAction = iota
	existingConfirm
	existingRefuse
)

// decideExisting chooses how put treats the target. Only an existing parameter
// needs consent, given by --overwrite or at a prompt when one can be shown.
func decideExisting(exists, overwrite, interactive, jsonOutput bool) existingAction {
	switch {
	case !exists || overwrite:
		return existingProceed
	case interactive && !jsonOutput:
		return existingConfirm
	default:
		return existingRefuse
	}
}

func overwriteRequiredError(name string) error {
	return fmt.Errorf("parameter already exists: %s; pass --overwrite to replace it", name)
}

// confirmReplace shows what put is about to replace and asks for consent.
// Anything but an explicit yes declines. Input that ends without an answer is
// an error, so that a script never mistakes it for a completed put.
func confirmReplace(in io.Reader, out io.Writer, name string, existing *aws.Parameter, account, region string) (bool, error) {
	_, _ = fmt.Fprintf(out, "This will replace an existing parameter:\n"+
		"  Name:     %s\n  Type:     %s\n  Version:  %d\n  Modified: %s\n  Account:  %s\n  Region:   %s\n\nReplace it? [y/N]: ",
		util.SanitizeTerminal(name), util.SanitizeTerminal(existing.Type), existing.Version,
		existing.LastModifiedDate.Format(time.RFC3339), account, region)

	answer, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || answer == "") {
		_, _ = fmt.Fprintln(out)
		if errors.Is(err, io.EOF) {
			return false, overwriteRequiredError(name)
		}
		return false, fmt.Errorf("failed to read confirmation: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}

func isTerminal(f *os.File) bool {
	return term.IsTerminal(int(f.Fd()))
}

// maxPromptBytes is the longest value accepted at the prompt. Terminals cut off
// longer lines without an error: macOS after 1024 bytes, Linux after 4096.
const maxPromptBytes = 1000

// Terminal access, replaced in tests.
var (
	stdinIsTerminal = func() bool { return isTerminal(os.Stdin) }
	readHidden      = readHiddenLine
)

// readHiddenLine shows prompt on stderr and reads a line without echo.
func readHiddenLine(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if state, err := term.GetState(fd); err == nil {
		// Without this, Ctrl-C at the prompt leaves the terminal without echo.
		util.NewSignalHandler().RegisterCleanup(func() {
			_ = term.Restore(fd, state)
			_, _ = fmt.Fprintln(os.Stderr)
		})
	}
	_, _ = fmt.Fprint(os.Stderr, prompt)
	line, err := term.ReadPassword(fd)
	_, _ = fmt.Fprintln(os.Stderr)
	return string(line), err
}

// promptValue asks for the value twice, so a typo in the hidden input is caught.
func promptValue(name string) (string, error) {
	value, err := readHidden(fmt.Sprintf("Value for %s: ", util.SanitizeTerminal(name)))
	if err != nil {
		return "", fmt.Errorf("read value: %w", err)
	}
	if value == "" {
		return "", fmt.Errorf("value cannot be empty")
	}
	if len(value) > maxPromptBytes {
		return "", fmt.Errorf("value is too long for the prompt (limit %d bytes); use --file or --stdin", maxPromptBytes)
	}
	repeated, err := readHidden("Repeat value: ")
	if err != nil {
		return "", fmt.Errorf("read repeated value: %w", err)
	}
	if value != repeated {
		return "", fmt.Errorf("values do not match")
	}
	return value, nil
}

func validatePutArgs(cmd *cobra.Command, args []string) error {
	if len(args) < 1 || len(args) > 2 {
		return fmt.Errorf("accepts a name and one literal value, or a name with --file/--stdin")
	}
	if putFile != "" && putStdin {
		return fmt.Errorf("--file and --stdin cannot be used together")
	}
	if len(args) == 2 && (putFile != "" || putStdin) {
		return fmt.Errorf("literal value cannot be combined with --file or --stdin")
	}
	if needsPrompt(args) && !stdinIsTerminal() {
		return fmt.Errorf("a literal value, --file, or --stdin is required")
	}
	return nil
}

// needsPrompt reports whether the arguments name no source for the value.
func needsPrompt(args []string) bool {
	return len(args) == 1 && putFile == "" && !putStdin
}

// resolveValue resolves the value from a file path or returns it directly
func resolveValue(literal, file string, stdin bool, in *os.File) (string, error) {
	if file != "" && stdin {
		return "", fmt.Errorf("--file and --stdin cannot be used together")
	}
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("read --file %q: %w", file, err)
		}
		return string(data), nil
	}
	if stdin {
		data, err := io.ReadAll(in)
		if err != nil {
			return "", fmt.Errorf("read --stdin: %w", err)
		}
		return string(data), nil
	}
	return literal, nil
}

// parseTags parses tags from string format "key1=value1,key2=value2"
func parseTags(tagsStr string) (map[string]string, error) {
	if tagsStr == "" {
		return nil, nil
	}

	tags := make(map[string]string)
	pairs := strings.Split(tagsStr, ",")

	for _, pair := range pairs {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}

		parts := strings.SplitN(pair, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid tag format: %s (expected key=value)", pair)
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		if key == "" {
			return nil, fmt.Errorf("empty tag key in: %s", pair)
		}

		tags[key] = value
	}

	return tags, nil
}

// formatTags formats tags for display
func formatTags(tags map[string]string) string {
	var pairs []string
	for k, v := range tags {
		pairs = append(pairs, fmt.Sprintf("%s=%s", k, v))
	}
	return strings.Join(pairs, ", ")
}

// isValidParamType checks if the parameter type is valid
func isValidParamType(t string) bool {
	switch t {
	case "String", "StringList", "SecureString":
		return true
	default:
		return false
	}
}

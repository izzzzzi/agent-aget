package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/izzzzzi/agent-aget/internal/agenthelp"
	"github.com/izzzzzi/agent-aget/internal/browser"
	"github.com/izzzzzi/agent-aget/internal/response"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const invalidArgsHint = "run `aget --help` for agent command map or `aget prompt` for full agent instructions"

func NewRootCommand() *cobra.Command { return newRootCommand(browser.Launch) }

func newRootCommand(launch func(browser.LaunchOptions) (*browser.Process, error)) *cobra.Command {
	cmd := &cobra.Command{
		Use:           "aget",
		Short:         "Browser workflow helper for LLM agents",
		SilenceUsage:  true,
		SilenceErrors: true,
		CompletionOptions: cobra.CompletionOptions{
			DisableDefaultCmd: true,
		},
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return writeInvalidArgs(cmd, "unknown command "+args[0])
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return writeInvalidArgs(cmd, "command required")
		},
	}
	cmd.PersistentFlags().Bool("json", true, "emit JSON output")
	cmd.PersistentFlags().Var(new(outputBudgetValue), "max-output", "JSON output budget in bytes (0: unlimited; minimum positive: 256)")
	_ = cmd.PersistentFlags().MarkHidden("json")
	configureAgentHelp(cmd)
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return writeInvalidArgs(cmd, err.Error())
	})
	cmd.AddCommand(newVersionCommand(), newSessionCommand(), newOpenCommand(launch), newPageCommand(), newBatchCommand(), newDoctorCommand(), newBrowserCommand(), newProfileCommand(), newPromptCommand(), newAgentInstructionsCommand(), newInspectCommand(), newTabCommand(), newFrameCommand())
	return cmd
}

func Execute() error {
	return NewRootCommand().Execute()
}

func noPositionalArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return writeInvalidArgs(cmd, "unexpected positional arguments")
	}
	return nil
}

func writeInvalidArgs(cmd *cobra.Command, message string) error {
	hint := invalidArgsHint
	if cmd.HasParent() {
		hint = "run `" + cmd.CommandPath() + " --help` for usage and flags"
	}
	return writeError(cmd, "invalid_args", message, map[string]any{"hint": hint})
}

func writeJSON(cmd *cobra.Command, v any) error {
	body, err := response.MarshalLimited(v, outputBudget(cmd))
	if err != nil {
		return err
	}
	_, err = cmd.OutOrStdout().Write(body)
	return err
}

func writeError(cmd *cobra.Command, code, message string, details map[string]any) error {
	body, marshalErr := response.MarshalLimited(response.Error{OK: false, Code: code, Message: message, Details: details}, outputBudget(cmd))
	if marshalErr != nil {
		return marshalErr
	}
	if _, writeErr := cmd.ErrOrStderr().Write(body); writeErr != nil {
		return writeErr
	}
	return errors.New(message)
}

type outputBudgetValue int

func (v *outputBudgetValue) Set(raw string) error {
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 || (value > 0 && value < 256) {
		return fmt.Errorf("max-output must be 0 or at least 256 bytes")
	}
	*v = outputBudgetValue(value)
	return nil
}
func (v *outputBudgetValue) String() string { return strconv.Itoa(int(*v)) }
func (*outputBudgetValue) Type() string     { return "int" }
func outputBudget(cmd *cobra.Command) int {
	value, _ := cmd.Root().PersistentFlags().GetInt("max-output")
	return value
}

func configureAgentHelp(cmd *cobra.Command) {
	cmd.Flags().VarP(&agentHelpFlag{cmd: cmd}, "help", "h", "help for "+cmd.Name())
	cmd.Flags().Lookup("help").NoOptDefVal = "true"
	cmd.SetHelpFunc(func(helpCmd *cobra.Command, args []string) {
		if err := writeAgentHelp(helpCmd); err != nil {
			helpCmd.PrintErr(err)
		}
	})
}

type agentHelpFlag struct {
	cmd     *cobra.Command
	enabled bool
}

func (f *agentHelpFlag) IsBoolFlag() bool {
	return true
}

func (f *agentHelpFlag) Set(value string) error {
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return err
	}
	f.enabled = enabled
	return nil
}

func (f *agentHelpFlag) String() string {
	// Cobra checks the help flag with pflag.GetBool, which reads Value.String().
	// By waiting until here, pflag has finished parsing and trailing args are visible.
	if f.enabled && helpArgsValid(f.cmd) {
		return "true"
	}
	return "false"
}

func (f *agentHelpFlag) Type() string {
	return "bool"
}

func helpArgsValid(cmd *cobra.Command) bool {
	// Keep this side-effect-free: cmd.Args validators write JSON errors. This
	// Command usage declares the supported positionals (e.g. "delete NAME").
	// Missing required args are allowed for help; surplus args remain errors.
	return len(cmd.Flags().Args()) <= len(strings.Fields(cmd.Use))-1
}

func writeAgentHelp(cmd *cobra.Command) error {
	payload := agenthelp.CommandHelp(agentHelpGroup(cmd), cmd.CommandPath())
	return writeJSON(cmd, struct {
		agenthelp.HelpPayload
		Schema commandHelpSchema `json:"command_schema"`
	}{payload, helpSchema(cmd)})
}

type commandHelpSchema struct {
	Path        string     `json:"path"`
	Use         string     `json:"use"`
	Description string     `json:"description"`
	Flags       []helpFlag `json:"flags"`
	Subcommands []string   `json:"subcommands,omitempty"`
}

type helpFlag struct {
	Name        string `json:"name"`
	Shorthand   string `json:"shorthand,omitempty"`
	Type        string `json:"type"`
	Default     string `json:"default"`
	Description string `json:"description"`
}

func helpSchema(cmd *cobra.Command) commandHelpSchema {
	schema := commandHelpSchema{
		Path: cmd.CommandPath(), Use: cmd.UseLine(), Description: cmd.Short,
		Flags: []helpFlag{},
	}
	addFlag := func(flag *pflag.Flag) {
		if !flag.Hidden {
			schema.Flags = append(schema.Flags, helpFlag{
				Name: flag.Name, Shorthand: flag.Shorthand, Type: flag.Value.Type(),
				Default: flag.DefValue, Description: flag.Usage,
			})
		}
	}
	cmd.LocalFlags().VisitAll(addFlag)
	cmd.InheritedFlags().VisitAll(addFlag)
	for _, child := range cmd.Commands() {
		if !child.Hidden {
			schema.Subcommands = append(schema.Subcommands, child.Name())
		}
	}
	return schema
}

func agentHelpGroup(cmd *cobra.Command) string {
	if cmd == nil || cmd.CommandPath() == "aget" {
		return ""
	}
	current := cmd
	for current.Parent() != nil && current.Parent().Name() != "aget" {
		current = current.Parent()
	}
	if current.Name() == "agent-instructions" {
		return "prompt"
	}
	return current.Name()
}

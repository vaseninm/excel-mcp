package setup

import (
	"path"
	"slices"

	"excel-mcp/internal/relay"
)

// StdioCommand has direct executable/argv boundaries, never a shell expression,
// environment credential, selected workbook or a command to start a relay.
type StdioCommand struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func ManagedStdioCommand(config RuntimeConfig, client Client) (StdioCommand, error) {
	if err := config.Validate(); err != nil {
		return StdioCommand{}, err
	}
	if !client.valid() {
		return StdioCommand{}, ErrInvalidModel
	}
	return StdioCommand{Command: nativePath(config.Executable), Args: []string{
		"mcp", "--config", nativePath(path.Join(config.StateDir, runtimeFile)), "--client-name", string(client),
	}}, nil
}

func (command StdioCommand) Validate(config RuntimeConfig, client Client) error {
	expected, err := ManagedStdioCommand(config, client)
	if err != nil {
		return err
	}
	if command.Command != expected.Command || !slices.Equal(command.Args, expected.Args) {
		return ErrInvalidModel
	}
	return nil
}

// A label is informational metadata, never authentication or workbook choice.
// "setup-probe" cannot masquerade as a selected client in readiness evidence.
func ValidClientLabel(label string) bool {
	return relay.ValidClientLabel(label)
}

package cli

import (
	"encoding/json"
	"github.com/izzzzzi/agent-aget/internal/agenthelp"
	"strings"
	"testing"
)

func TestPromptCommandReturnsAgentPrompt(t *testing.T) {
	stdout, stderr, err := executeForTest("prompt")
	if err != nil {
		t.Fatalf("prompt failed: %v stderr=%s", err, stderr)
	}
	if stderr != "" {
		t.Fatalf("stderr = %q, want empty", stderr)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatal(err)
	}
	if got["kind"] != "agent_prompt" || got["tool"] != "aget" || got["audience"] != "llm_agent" {
		t.Fatalf("unexpected prompt payload: %#v", got)
	}
	if got["prompt"] == "" {
		t.Fatalf("prompt missing: %#v", got)
	}
}

func TestAgentInstructionsAliasMatchesPrompt(t *testing.T) {
	promptStdout, _, promptErr := executeForTest("prompt")
	if promptErr != nil {
		t.Fatal(promptErr)
	}
	aliasStdout, stderr, aliasErr := executeForTest("agent-instructions")
	if aliasErr != nil {
		t.Fatalf("agent-instructions failed: %v stderr=%s", aliasErr, stderr)
	}
	if aliasStdout != promptStdout {
		t.Fatalf("alias payload differs\nprompt=%s\nalias=%s", promptStdout, aliasStdout)
	}
}

func TestPromptExplainsOutputAndOriginContracts(t *testing.T) {
	stdout, stderr, err := executeForTest("prompt")
	if err != nil {
		t.Fatalf("prompt: %v %s", err, stderr)
	}
	var payload struct {
		Prompt string `json:"prompt"`
	}
	if err := json.Unmarshal([]byte(stdout), &payload); err != nil {
		t.Fatal(err)
	}
	for _, contract := range []string{"plain text", "batch", "stdout", "origin", "profile_storage_failed"} {
		if !strings.Contains(payload.Prompt, contract) {
			t.Errorf("prompt omits %s contract", contract)
		}
	}
}

func TestCapabilityHelpExamplesResolveAgainstCommandTree(t *testing.T) {
	groups := []string{"tab", "frame"}
	for _, group := range groups {
		payload := agenthelp.RootHelp()
		if group != "" {
			var ok bool
			payload, ok = agenthelp.GroupHelp(group)
			if !ok {
				t.Fatalf("missing help group %s", group)
			}
		}
		for key, example := range payload.Commands {
			if at := strings.Index(example, " #"); at >= 0 {
				example = example[:at]
			}
			example = strings.ReplaceAll(strings.ReplaceAll(example, "[", ""), "]", "")
			args := strings.Fields(example)
			for i, arg := range args {
				if arg == "N" {
					args[i] = "1"
				}
			}
			if len(args) < 2 || args[0] != "aget" {
				t.Fatalf("invalid help example %s: %s", key, example)
			}
			cmd, remaining, err := NewRootCommand().Find(args[1:])
			if err != nil {
				t.Fatalf("unresolved help example %s: %v", key, err)
			}
			if err := cmd.ParseFlags(remaining); err != nil {
				t.Fatalf("invalid help flags %s: %v", key, err)
			}
		}
	}
}

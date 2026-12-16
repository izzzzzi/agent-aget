package cli

import (
	"bytes"
	"encoding/json"
	"github.com/izzzzzi/agent-aget/internal/state"
	"os"
	"testing"
)

func TestConsoleEvidencePersistsAndClears(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	os.MkdirAll(state.ConsoleDir(), 0700)
	path := state.ConsoleLogPath("1234abcd")
	os.WriteFile(path, []byte("{\"kind\":\"exception\",\"event\":{\"text\":\"synthetic\"}}\nmalformed\n"), 0600)
	cmd := newConsoleCommand()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"list", "-s", "1234abcd"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if json.Unmarshal(out.Bytes(), &got) != nil || len(got.Entries) != 1 {
		t.Fatal("lost valid persisted evidence")
	}
	cmd = newConsoleCommand()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"clear", "-s", "1234abcd"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("did not clear journal")
	}
}

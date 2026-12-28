package cli

import (
	"bytes"
	"encoding/json"
	"github.com/izzzzzi/agent-aget/internal/state"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

func TestConsoleClearReclaimsOnlyDeadListener(t *testing.T) {
	t.Setenv("AGET_STATE_DIR", t.TempDir())
	const sid = "1234abcd"
	if err := os.MkdirAll(state.ConsoleDir(), 0700); err != nil {
		t.Fatal(err)
	}
	pidPath := filepath.Join(state.ConsoleDir(), sid+".pid")
	clear := []string{"page", "console", "clear", "-s", sid}
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		t.Fatal(err)
	}
	removeConsoleListener(state.ConsoleDir(), sid, os.Getpid()+1)
	if _, stderr, err := executeForTest(clear...); err == nil || !strings.Contains(stderr, "capture_active") {
		t.Fatalf("cleared live listener: %v, %s", err, stderr)
	}
	removeConsoleListener(state.ConsoleDir(), sid, os.Getpid())
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("exiting listener left its own PID: %v", err)
	}
	child := exec.Command(os.Args[0], "-test.run=^$")
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pidPath, []byte(strconv.Itoa(child.ProcessState.Pid())), 0600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := executeForTest(clear...); err != nil {
		t.Fatalf("could not clear exited listener: %v, %s", err, stderr)
	}
	if _, err := os.Stat(pidPath); !os.IsNotExist(err) {
		t.Fatalf("left stale PID: %v", err)
	}
}

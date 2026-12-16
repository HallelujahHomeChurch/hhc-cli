package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestImportHistoryCommand(t *testing.T) {
	var out bytes.Buffer
	if !showHelp([]string{"bulletins", "import-history", "--help"}, &out) || !strings.Contains(out.String(), "--plan-hash") {
		t.Fatal("missing help")
	}
	file := filepath.Join(t.TempDir(), "draft.json")
	if err := os.WriteFile(file, []byte(`{"text":"private","dryRun":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--dry-run"}, {"--plan-hash", "--help"}, {"--publish"}, {"--dry-run", "--plan-hash", strings.Repeat("a", 64)}} {
		out.Reset()
		argv := []string{"bulletins", "import-history", "--json", "--profile", "test", "--issue-id", "00000000-0000-4000-8000-000000000041", "--file", file, "--no-input"}
		exit := Run(context.Background(), append(argv, args...), nil, &out, io.Discard, "1.0.0")
		var v result
		if exit == 0 || json.Unmarshal(out.Bytes(), &v) != nil || v.OK || v.Profile != nil || v.Command != "bulletins import-history" || strings.Contains(out.String(), "private") {
			t.Fatal("unsafe command")
		}
	}
}

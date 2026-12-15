package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
)

func TestHansCommandsRequirePinnedTraditionalBeforeAuthentication(t *testing.T) {
	for _, cmd := range []string{"upload-hans", "publish-hans"} {
		var out bytes.Buffer
		if !showHelp([]string{"bulletins", cmd, "--help"}, &out) || !strings.Contains(out.String(), "--hant-asset-id") || !strings.Contains(out.String(), "--dry-run") {
			t.Fatal("help", cmd)
		}
		out.Reset()
		args := []string{"bulletins", cmd, "--profile", "test", "--json", "--no-input", "--dry-run", "--issue-id", "00000000-0000-4000-8000-000000000041", "--number", "1730", "--date", "2025-01-05", "--version", "4", "--sha256", strings.Repeat("a", 64), "--hant-asset-id", "--help"}
		exit := Run(context.Background(), args, nil, &out, io.Discard, "1.0.0")
		var value result
		if json.Unmarshal(out.Bytes(), &value) != nil || exit == 0 || value.OK || value.Command != "bulletins "+cmd || value.Profile != nil {
			t.Fatal("missing pin", cmd)
		}
	}
}

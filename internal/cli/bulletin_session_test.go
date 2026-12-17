package cli

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
)

func TestBulletinSessionStream(t *testing.T) {
	row := `["reading","--issue-id","00000000-0000-4000-8000-000000000041"]` + "\n"
	c := &commandContext{output: io.Discard, diagnostics: io.Discard, jsonMode: true}
	count := 0
	if rc := scanBulletinSession(context.Background(), strings.NewReader(strings.Repeat(row, 4)), c, func(args []string) int {
		count++
		if count == 3 {
			return 7
		}
		return 0
	}); rc != 7 || count != 3 {
		t.Fatal(rc, count)
	}
	for _, line := range []string{`["session","--json"]`, `["publish","--dry-run"]`, `["reading","-profile=other"]`, `["reading","--profile","other"]`, `["retry-layout","--json=false"]`, `["import-history","--no-input=false"]`, `["reading",null]`, `{"secret":"private"}`, strings.Repeat("x", 70000)} {
		var out bytes.Buffer
		c.output = &out
		if rc := scanBulletinSession(context.Background(), strings.NewReader(line), c, func([]string) int { t.Fatal("accepted invalid input"); return 0 }); rc == 0 || strings.Contains(out.String(), "private") {
			t.Fatal("invalid stream response")
		}
	}
}
func TestBulletinSessionNoAuthForInvalidInput(t *testing.T) {
	for _, row := range []string{`["reading","--issue-id","bad"]`, `["retry-layout","--issue-id","bad"]`, `["import-history","--issue-id","bad"]`} {
		var out bytes.Buffer
		c := &commandContext{output: &out, diagnostics: io.Discard, jsonMode: true}
		session := &bulletinSession{profile: "test"}
		rc := scanBulletinSession(context.Background(), strings.NewReader(row), c, func(args []string) int {
			return runBulletinCommand(context.Background(), append(args, "--profile", "test", "--json", "--no-input"), c, session)
		})
		if rc == 0 || session.client != nil {
			t.Fatal("invalid row should not initialize a client")
		}
	}
}

func TestReviewSessionCommands(t *testing.T) {
	input := `["import-history","--issue-id","test","--file","draft.json","--dry-run"]
["import-history","--issue-id","test","--file","draft.json","--plan-hash","test"]
["retry-history-layout","--issue-id","test"]
["confirm-history","--issue-id","test"]
["release-history","--action","review"]
["release-history","--action","convert"]
["release-history","--action","publish"]
["release-history","--action","withdraw"]`
	c := &commandContext{output: io.Discard, diagnostics: io.Discard, jsonMode: true}
	count := 0
	if rc := scanBulletinSession(t.Context(), strings.NewReader(input), c, func([]string) int { count++; return 0 }); rc != 0 || count != 8 {
		t.Fatal(rc, count)
	}
	for _, name := range []string{"confirm-history", "release-history"} {
		var out bytes.Buffer
		if !showHelp([]string{"bulletins", name, "--help"}, &out) || !strings.Contains(out.String(), "--canonical-version") {
			t.Fatal("missing command help")
		}
	}
}

func TestReviewRejectsBeforeAuthentication(t *testing.T) {
	hash := strings.Repeat("a", 64)
	common := " --issue-id 00000000-0000-4000-8000-000000000041 --version 7 --canonical-version 2 "
	release := "release-history" + common + "--sha256 " + hash
	confirm := "confirm-history" + common + "--locale zh-Hant --revision 3 --layout-hash " + hash
	for _, row := range []string{
		"retry-history-layout" + common + "--dry-run",
		"retry-history-layout --issue-id 00000000-0000-4000-8000-000000000041 --dry-run --history-plan-hash " + hash,
		confirm, confirm + " --page-count 81", confirm + " --page-count 4 --accept-issues true", confirm + " --page-count 4 --revision 2",
		release + " --action review --target-version 0 --dry-run",
		release + " --action review --target-version 0 --locale zh-Hans --revision 2 --page-count 4 --layout-hash " + hash + " --content-hash " + hash + " --review-digest " + hash + " --dry-run",
		release + " --action convert --target-version 0 --dry-run --review-digest " + hash,
		release + " --action convert --target-version 0 --dry-run --revision 0",
		release + " --action convert --dry-run", release + " --action publish --target-version 0 --dry-run", release + " --action publish --target-version 1",
		release + " --action publish --target-version 1 --dry-run --plan-hash " + hash,
		release + " --action convert --target-version 0 --dry-run=false --plan-hash " + hash,
		release + " --action convert --target-version 0 --dry-run --dry-run=false --plan-hash " + hash,
		release + " --action publish --target-version 1 --dry-run --action withdraw",
	} {
		c := &commandContext{output: io.Discard, diagnostics: io.Discard, jsonMode: true}
		session := &bulletinSession{profile: "test"}
		args := append(strings.Fields(row), "--profile", "test", "--json", "--no-input")
		if rc := runBulletinCommand(t.Context(), args, c, session); rc == 0 || session.client != nil {
			t.Fatal("unsafe command")
		}
	}
}

func TestHansSessionCommands(t *testing.T) {
	input := `["upload-hans","--file","source.pdf","--dry-run"]
["publish-hans","--asset-id","test"]
["upload-hans","--preserve-historical-reading","--file","source.pdf","--dry-run"]
["publish-hans","--preserve-historical-reading","--asset-id","test"]`
	c := &commandContext{output: io.Discard, diagnostics: io.Discard, jsonMode: true}
	calls := 0
	if rc := scanBulletinSession(t.Context(), strings.NewReader(input), c, func(args []string) int { calls++; return 0 }); rc != 0 || calls != 4 {
		t.Fatal("session rejected Hans operation")
	}
	for _, name := range []string{"upload-hans", "publish-hans"} {
		var out bytes.Buffer
		if !showHelp([]string{"bulletins", name, "--help"}, &out) || !strings.Contains(out.String(), "--preserve-historical-reading") {
			t.Fatal("missing help")
		}
		for _, option := range []string{"--dry-run --dry-run=false", "--preserve-historical-reading=false", "--preserve-historical-reading --preserve-historical-reading", "--version 4 --version 5"} {
			sess := &bulletinSession{profile: "test"}
			args := strings.Fields(name + " --profile test --issue-id 00000000-0000-4000-8000-000000000041 --number 1730 --date 2025-01-05 --hant-asset-id " + strings.Repeat("c", 32) + " --sha256 " + strings.Repeat("b", 64) + " --version 5 --asset-id " + strings.Repeat("e", 32) + " " + option)
			if runBulletinCommand(t.Context(), args, c, sess) == 0 || sess.client != nil {
				t.Fatal("unsafe flags")
			}
		}
	}
}

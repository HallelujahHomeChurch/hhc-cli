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

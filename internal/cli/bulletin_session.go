package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/api"
	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

// A session is private to one process and one native profile. The API client
// retains only its access token and checks the principal again on renewal.
type bulletinSession struct {
	profile string
	client  *api.Client
}

func runBulletinSession(ctx context.Context, args []string, c *commandContext) int {
	c.result.Command = "bulletins session"
	fs := c.flags()
	profile := fs.String("profile", "", "")
	if c.parse(fs, args) != nil || !auth.ValidProfile(*profile) || !c.noInput || !c.jsonMode || c.input == nil {
		return c.finish(auth.ErrInvalidAuthInput)
	}
	session := &bulletinSession{profile: *profile}
	return scanBulletinSession(ctx, c.input, c, func(row []string) int {
		child := &commandContext{output: c.output, diagnostics: c.diagnostics, version: c.version, requestedJSON: true, jsonMode: true, noInput: true, result: result{SchemaVersion: 1}}
		return runBulletinCommand(ctx, append(row, "--profile", session.profile, "--no-input", "--json"), child, session)
	})
}

func scanBulletinSession(ctx context.Context, r io.Reader, c *commandContext, run func([]string) int) int {
	deadline := time.Now().Add(8 * time.Hour)
	scanner := bufio.NewScanner(r)
	for count := 0; scanner.Scan(); count++ {
		var args []string
		if ctx.Err() != nil || count >= 10000 || time.Now().After(deadline) || !utf8.Valid(scanner.Bytes()) || json.Unmarshal(scanner.Bytes(), &args) != nil || len(args) < 2 || len(args) > 40 {
			return c.finish(auth.ErrInvalidAuthInput)
		}
		switch args[0] {
		case "upload-hans", "publish-hans", "reading", "retry-layout", "retry-history-layout", "import-history", "confirm-history", "release-history":
		default:
			return c.finish(auth.ErrInvalidAuthInput)
		}
		for _, arg := range args[1:] {
			if arg == "" || strings.ContainsRune(arg, 0) {
				return c.finish(auth.ErrInvalidAuthInput)
			}
			key, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			switch key {
			case "profile", "json", "no-input":
				return c.finish(auth.ErrInvalidAuthInput)
			}
		}
		if rc := run(args); rc != 0 {
			return rc
		}
	}
	if scanner.Err() != nil {
		return c.finish(auth.ErrInvalidAuthInput)
	}
	return 0
}

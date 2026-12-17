package cli

import (
	"context"
	"errors"
	"github.com/HallelujahHomeChurch/hhc-cli/internal/api"
	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func runBulletins(ctx context.Context, args []string, c *commandContext) int {
	if len(args) > 0 && args[0] == "session" {
		return runBulletinSession(ctx, args[1:], c)
	}
	return runBulletinCommand(ctx, args, c, nil)
}
func runBulletinCommand(ctx context.Context, args []string, c *commandContext, session *bulletinSession) int {
	if len(args) == 0 {
		return c.finish(auth.ErrInvalidAuthInput)
	}
	fs := c.flags()
	profile := fs.String("profile", "", "")
	var s api.BulletinSource
	var id, asset, traditional, file, title, subtitle, locale string
	var version int64
	var plan string
	var draft *api.HistoryImport
	var confirm api.HistoryConfirmation
	var release api.HistoryRelease
	var review api.HistoryReview
	var layout api.ImportLayoutRetry
	var preview, retry, preserve bool
	hans := args[0] == "upload-hans" || args[0] == "publish-hans"
	uploading := args[0] == "upload" || args[0] == "upload-hans"
	switch args[0] {
	case "confirm-history":
		fs.StringVar(&id, "issue-id", "", "")
		fs.StringVar(&confirm.Locale, "locale", "", "")
		fs.Int64Var(&confirm.Version, "version", 0, "")
		fs.Int64Var(&confirm.CanonicalVersion, "canonical-version", 0, "")
		fs.Int64Var(&confirm.Revision, "revision", 0, "")
		fs.StringVar(&confirm.LayoutHash, "layout-hash", "", "")
		fs.IntVar(&confirm.PageCount, "page-count", 0, "")
	case "release-history":
		fs.StringVar(&id, "issue-id", "", "")
		fs.StringVar(&release.Action, "action", "", "")
		fs.StringVar(&review.Locale, "locale", "", "")
		fs.Int64Var(&review.Revision, "revision", 0, "")
		fs.StringVar(&review.ContentHash, "content-hash", "", "")
		fs.StringVar(&review.LayoutValidationHash, "layout-hash", "", "")
		fs.IntVar(&review.PageCount, "page-count", 0, "")
		fs.StringVar(&review.ReviewDigest, "review-digest", "", "")
		fs.Int64Var(&release.Version, "version", 0, "")
		fs.Int64Var(&release.CanonicalVersion, "canonical-version", 0, "")
		fs.Int64Var(&release.TargetVersion, "target-version", -1, "")
		fs.StringVar(&release.SourceChecksum, "sha256", "", "")
		fs.BoolVar(&release.DryRun, "dry-run", false, "")
		fs.StringVar(&release.PlanHash, "plan-hash", "", "")
	case "import-history", "retry-history-layout":
		if args[0] == "retry-history-layout" {
			fs.StringVar(&layout.DocumentID, "document-id", "", "")
			fs.StringVar(&layout.LayoutJobID, "layout-job-id", "", "")
			fs.StringVar(&layout.HistoryPlanHash, "history-plan-hash", "", "")
		}
		fs.StringVar(&id, "issue-id", "", "")
		fs.StringVar(&file, "file", "", "")
		fs.BoolVar(&preview, "dry-run", false, "")
		fs.StringVar(&plan, "plan-hash", "", "")
	case "reading":
		fs.StringVar(&id, "issue-id", "", "")
		fs.StringVar(&locale, "locale", "zh-Hant", "")
	case "get":
		fs.StringVar(&id, "issue-id", "", "")
	case "upload", "publish", "upload-hans", "publish-hans", "extract-history", "retry-layout":
		if args[0] == "extract-history" {
			fs.BoolVar(&retry, "retry", false, "")
		}
		if args[0] == "retry-layout" || args[0] == "publish-hans" || args[0] == "extract-history" {
			fs.BoolVar(&preview, "dry-run", false, "")
		}
		fs.IntVar(&s.Number, "number", 0, "")
		fs.StringVar(&s.Date, "date", "", "")
		fs.StringVar(&s.SHA, "sha256", "", "")
		if uploading {
			fs.StringVar(&file, "file", "", "")
			fs.StringVar(&title, "title", "", "")
			fs.StringVar(&subtitle, "subtitle", "", "")
			fs.BoolVar(&preview, "dry-run", false, "")
		}
		if hans {
			fs.BoolVar(&preserve, "preserve-historical-reading", false, "")
			fs.StringVar(&traditional, "hant-asset-id", "", "")
		}
		if args[0] != "upload" {
			fs.StringVar(&id, "issue-id", "", "")
			if !uploading {
				fs.StringVar(&asset, "asset-id", "", "")
			}
			fs.Int64Var(&version, "version", 0, "")
		}
	default:
		return c.finish(auth.ErrInvalidAuthInput)
	}
	c.result.Command = "bulletins " + args[0]
	if err := c.parse(fs, args[1:]); err != nil {
		return c.finish(err)
	}
	// A repeated option must not override a reviewed version or turn a preview into a write.
	if hans || args[0] == "import-history" || args[0] == "release-history" || args[0] == "confirm-history" || args[0] == "retry-history-layout" {
		seen := map[string]bool{}
		for _, arg := range args[1:] {
			if !strings.HasPrefix(arg, "-") {
				continue
			}
			key, _, _ := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			if seen[key] || (key == "preserve-historical-reading" && !preserve) || (key == "dry-run" && !release.DryRun && !preview) {
				return c.finish(auth.ErrInvalidAuthInput)
			}
			if args[0] == "release-history" {
				switch key {
				case "locale", "revision", "content-hash", "layout-hash", "page-count", "review-digest":
					release.Review = &review
				}
			}
			seen[key] = true
		}
	}
	if args[0] == "extract-history" && preview && !retry {
		return c.finish(auth.ErrInvalidAuthInput)
	}
	if hans && (!api.ValidRecordingID(id) || !api.ValidBulletinAssetID(traditional) || version < 1 || !s.Valid() || s.Number >= 1739) {
		return c.finish(auth.ErrInvalidAuthInput)
	}
	var pdf []byte
	if uploading {
		f, err := os.Open(file)
		if err != nil {
			return c.finish(auth.ErrInvalidAuthInput)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() > 20<<20 {
			return c.finish(auth.ErrInvalidAuthInput)
		}
		pdf, err = io.ReadAll(io.LimitReader(f, (20<<20)+1))
		if err != nil {
			return c.finish(auth.ErrInvalidAuthInput)
		}
		if err = s.ValidatePDF(pdf, title, subtitle); err != nil {
			return c.finish(err)
		}
		if preview && !hans {
			c.result.Data = map[string]any{"source": s, "dryRun": true, "sizeBytes": len(pdf), "notifySubscribers": false}
			return c.finish(nil)
		}
	} else if !api.ValidRecordingID(id) {
		return c.finish(auth.ErrInvalidAuthInput)
	} else if args[0] == "confirm-history" {
		if !confirm.Valid() {
			return c.finish(auth.ErrInvalidAuthInput)
		}
	} else if args[0] == "release-history" {
		if !release.Valid() {
			return c.finish(auth.ErrInvalidAuthInput)
		}
	} else if args[0] == "import-history" || args[0] == "retry-history-layout" {
		if args[0] == "retry-history-layout" {
			layout.DryRun, layout.PlanHash = preview, plan
			if !layout.Valid() {
				return c.finish(auth.ErrInvalidAuthInput)
			}
		}
		info, err := os.Lstat(file)
		if err != nil || !info.Mode().IsRegular() || info.Size() > api.MaxHistoryDraftBytes {
			return c.finish(auth.ErrInvalidAuthInput)
		}
		f, err := os.Open(file)
		if err != nil {
			return c.finish(auth.ErrInvalidAuthInput)
		}
		defer f.Close()
		actual, err := f.Stat()
		if err != nil || !os.SameFile(info, actual) {
			return c.finish(auth.ErrInvalidAuthInput)
		}
		data, err := io.ReadAll(io.LimitReader(f, api.MaxHistoryDraftBytes+1))
		if err != nil || int64(len(data)) != info.Size() {
			return c.finish(auth.ErrInvalidAuthInput)
		}
		if args[0] == "retry-history-layout" {
			draft, err = api.ParseHistoryImport(data, false, layout.HistoryPlanHash)
		} else {
			draft, err = api.ParseHistoryImport(data, preview, plan)
		}
		if err != nil {
			return c.finish(err)
		}
	} else if args[0] != "get" && args[0] != "reading" {
		if !api.ValidBulletinAssetID(asset) || version < 1 || !s.Valid() || args[0] == "publish" && version != 2 || args[0] != "publish" && s.Number >= 1739 {
			return c.finish(auth.ErrInvalidAuthInput)
		}
	}
	if !auth.ValidProfile(*profile) {
		return c.finish(auth.ErrInvalidAuthInput)
	}
	unlock, err := lockInstallation()
	if err != nil {
		return c.finish(err)
	}
	defer unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if session == nil {
		session = &bulletinSession{profile: *profile}
	}
	if *profile != session.profile {
		return c.finish(auth.ErrInvalidAuthInput)
	}
	if session.client == nil {
		dir, err := profileDirectory()
		if err != nil {
			return c.finish(err)
		}
		profiles := auth.NewProfiles(filepath.Join(dir, "HHC", "cli", "profiles"))
		renew := func(ctx context.Context) (auth.Token, error) { return profiles.Token(ctx, session.profile) }
		token, err := renew(ctx)
		if err != nil {
			return c.finish(err)
		}
		session.client = api.NewClient(token, renew)
	}
	client := session.client
	p := client.Principal()
	if p.Type != "human" || p.ClientID != "hhc-cli" {
		return c.finish(auth.ErrPermissionDenied)
	}
	c.result.Profile = profile
	c.result.Principal = &p
	in := api.HansOriginal{BulletinSource: s, IssueID: id, Traditional: traditional, Version: version, PreserveHistoricalReading: preserve}
	switch args[0] {
	case "confirm-history":
		c.result.Data, err = client.ConfirmHistory(ctx, id, confirm)
	case "release-history":
		c.result.Data, err = client.ReleaseHistory(ctx, id, release)
	case "retry-history-layout":
		c.result.Data, err = client.RetryImportedLayout(ctx, id, draft, layout)
	case "import-history":
		c.result.Data, err = client.ImportHistory(ctx, id, draft)
	case "upload-hans":
		c.result.Data, err = client.UploadHans(ctx, in, pdf, title, subtitle, preview)
	case "publish-hans":
		c.result.Data, err = client.PublishHans(ctx, in, asset, preview)
	case "upload":
		c.result.Data, err = client.UploadBulletin(ctx, s, pdf, title, subtitle)
	case "reading":
		c.result.Data, err = client.BulletinReading(ctx, id, locale)
	case "get":
		c.result.Data, err = client.Bulletin(ctx, id)
	case "retry-layout":
		c.result.Data, err = client.RetryBulletinLayout(ctx, id, asset, s, version, preview)
	case "extract-history":
		if retry {
			c.result.Data, err = client.RetryHistoryExtraction(ctx, id, asset, s, version, preview)
		} else {
			c.result.Data, err = client.ExtractHistory(ctx, id, asset, s, version)
		}
	case "publish":
		c.result.Data, err = client.PublishBulletin(ctx, id, asset, s, version)
	}
	var remote *api.Error
	if errors.As(err, &remote) {
		remote.Stage = "bulletin_" + args[0]
	}
	return c.finish(err)
}

package api

import (
	"context"
	"crypto/sha256"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

// HansOriginal pins both the previously published Traditional asset and the
// incoming Simplified source. This flow never creates issues or replaces files.
type HansOriginal struct {
	BulletinSource
	IssueID                   string
	Version                   int64
	Traditional               string
	PreserveHistoricalReading bool
}

type hansResult struct {
	Preserve bool           `json:"preserveHistoricalReading,omitempty"`
	Reading  *publishedPair `json:"reading,omitempty"`
	Issue    Bulletin       `json:"issue"`
	Asset    string         `json:"assetId,omitempty"`
	Source   BulletinSource `json:"source"`
	DryRun   bool           `json:"dryRun"`
	Notify   bool           `json:"notifySubscribers"`
}

func (b Bulletin) publishedSource(id, asset string, s BulletinSource, version int64) bool {
	if b.ID != id || b.Number != s.Number || b.Date != s.Date || b.Version != version || b.Status != "published" {
		return false
	}
	var hant, hans bool
	for _, v := range b.Versions {
		if v.Series != "general" || v.Status != "published" {
			return false
		}
		switch v.Locale {
		case "zh-Hant":
			if hant || v.Asset != asset {
				return false
			}
			hant = true
		case "zh-Hans":
			if hans || !ValidBulletinAssetID(v.Asset) || v.Asset == asset {
				return false
			}
			hans = true
		default:
			return false
		}
	}
	return hant
}

func (in HansOriginal) valid() bool {
	return in.BulletinSource.Valid() && in.Number < 1739 && ValidRecordingID(in.IssueID) && ValidBulletinAssetID(in.Traditional) && in.Version > 0 && in.Version < math.MaxInt64
}

func (in HansOriginal) pair(b Bulletin, asset, status string, version int64) (bulletinEdition, bool) {
	if b.ID != in.IssueID || b.Number != in.Number || b.Date != in.Date || b.Version != version || b.Status != status || len(b.Versions) != 2 {
		return bulletinEdition{}, false
	}
	a, z := b.Versions[0], b.Versions[1]
	if a.Locale == "zh-Hans" {
		a, z = z, a
	}
	revision := int64(1)
	if status != "draft" {
		revision = 2
	}
	return a, a.Series == "general" && a.Locale == "zh-Hant" && a.Status == "published" && a.Asset == in.Traditional &&
		z.Series == "general" && z.Locale == "zh-Hans" && z.Status == status && z.Asset == asset && z.FileName == fmt.Sprintf("%d-zh-Hans.pdf", in.Number) && z.Revision == revision
}

// A bulletin version change can invalidate running extractions or an approved
// historical reading. Recheck immediately before each write, also for previews.
func (in HansOriginal) checkReading(ctx context.Context, c bulletinAPI, locale string) error {
	var r struct {
		readingState
		Confirmed  *bool `json:"confirmed"`
		Pending    *bool `json:"metadataSyncPending"`
		Automation struct {
			AutoPublish bool
			Update      *bulletinJob
		}
	}
	if err := c.request(ctx, "bulletin_reading", http.MethodGet, bulletinPath+"/"+in.IssueID+"/online/general/"+locale, bulletinRead, nil, nil, &r); err != nil {
		return err
	}
	if r.IssueID != in.IssueID || r.Series != "general" || r.Locale != locale || r.CanonicalVersion != in.Version || r.Published != nil || r.Incoming != nil || r.Confirmed == nil || *r.Confirmed || r.Pending == nil || *r.Pending || r.Conversion != nil ||
		r.Automation.AutoPublish || r.Automation.Update != nil ||
		(locale == "zh-Hans" && (r.Version != 0 || r.PDF != "draft")) ||
		(locale == "zh-Hant" && r.PDF != "published") ||
		(r.Extraction != nil && r.Extraction.Status != "review_ready" && r.Extraction.Status != "failed") ||
		(r.Layout != nil && r.Layout.Status != "ready" && r.Layout.Status != "failed") {
		return &Error{Code: "state_changed"}
	}
	return nil
}

func (c *Client) UploadHans(ctx context.Context, in HansOriginal, pdf []byte, title, subtitle string, dry bool) (any, error) {
	return uploadHans(ctx, c, in, pdf, title, subtitle, dry)
}

func uploadHans(ctx context.Context, c bulletinAPI, in HansOriginal, pdf []byte, title, subtitle string, dry bool) (hansResult, error) {
	out := hansResult{Preserve: in.PreserveHistoricalReading, DryRun: dry, Source: in.BulletinSource}
	if !in.valid() || in.ValidatePDF(pdf, title, subtitle) != nil {
		return out, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinRead, bulletinWrite); err != nil {
		return out, err
	}
	b, err := c.Bulletin(ctx, in.IssueID)
	if err != nil {
		return out, err
	}
	var editions [2]bulletinEdition
	if in.PreserveHistoricalReading {
		var ok bool
		editions, ok = in.preservedEditions(b, "", "published", in.Version)
		if !ok || in.Version >= math.MaxInt64-1 || editions[1].Title != title || editions[1].Subtitle != subtitle {
			return out, &Error{Code: "state_changed"}
		}
		pins, err := in.publishedPair(ctx, c, editions, in.Version)
		if err != nil {
			return out, err
		}
		out.Reading = &pins
	} else {
		if len(b.Versions) != 1 || !b.publishedSource(in.IssueID, in.Traditional, in.BulletinSource, in.Version) {
			return out, &Error{Code: "state_changed"}
		}
		if err := in.checkReading(ctx, c, "zh-Hant"); err != nil {
			return out, err
		}
	}
	out.Issue = b
	if dry {
		return out, nil
	}
	key := fmt.Sprintf("bulletin-hans-%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%d/%s/%s", in.IssueID, in.Version, in.Traditional, in.SHA))))
	if in.PreserveHistoricalReading {
		key += "-preserve"
	}
	post := uploadPost(ctx, c, key)
	checked := func(stage, path string, input map[string]any, output any, status int, version int64) error {
		if stage == "complete" && in.PreserveHistoricalReading {
			if err := in.recheckPublished(ctx, c, editions, in.Version, *out.Reading); err != nil {
				return err
			}
			input["preserveHistoricalReading"] = true
		} else if stage == "complete" {
			if err := in.checkReading(ctx, c, "zh-Hant"); err != nil {
				return err
			}
		}
		return post(stage, path, input, output, status, version)
	}
	result, asset, err := attachBulletin(ctx, checked, b, in.BulletinSource, pdf, title, subtitle, "zh-Hans")
	if err != nil {
		return out, err
	}
	if in.PreserveHistoricalReading {
		editions[1].Revision++
		editions[1].Asset = asset
		editions[1].FileName = fmt.Sprintf("%d-zh-Hans.pdf", in.Number)
		if actual, ok := in.preservedEditions(result, asset, "draft", in.Version+1); !ok || actual != editions {
			return out, ErrInvalidResponse
		}
	} else if a, ok := in.pair(result, asset, "draft", in.Version+1); !ok || a != b.Versions[0] {
		return out, ErrInvalidResponse
	}
	current, err := c.Bulletin(ctx, in.IssueID)
	if err != nil {
		return out, err
	}
	if in.PreserveHistoricalReading {
		if actual, ok := in.preservedEditions(current, asset, "draft", in.Version+1); !ok || actual != editions {
			return out, &Error{Code: "state_changed"}
		}
		if err := in.recheckPublished(ctx, c, editions, in.Version+1, *out.Reading); err != nil {
			return out, err
		}
	} else if a, ok := in.pair(current, asset, "draft", in.Version+1); !ok || a != b.Versions[0] {
		return out, &Error{Code: "state_changed"}
	}
	out.Issue, out.Asset = current, asset
	return out, nil
}

func (c *Client) PublishHans(ctx context.Context, in HansOriginal, asset string, dry bool) (any, error) {
	return publishHans(ctx, c, in, asset, dry)
}

func publishHans(ctx context.Context, c bulletinAPI, in HansOriginal, asset string, dry bool) (hansResult, error) {
	out := hansResult{Preserve: in.PreserveHistoricalReading, DryRun: dry, Source: in.BulletinSource, Asset: asset}
	if !in.valid() || !ValidBulletinAssetID(asset) || asset == in.Traditional {
		return out, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinRead, bulletinPublish); err != nil {
		return out, err
	}
	b, err := c.Bulletin(ctx, in.IssueID)
	if err != nil {
		return out, err
	}
	var editions [2]bulletinEdition
	var before bulletinEdition
	var ok bool
	if in.PreserveHistoricalReading {
		editions, ok = in.preservedEditions(b, asset, "draft", in.Version)
	} else {
		before, ok = in.pair(b, asset, "draft", in.Version)
	}
	if !ok {
		return out, &Error{Code: "state_changed"}
	}
	if err := checkBulletinScan(ctx, c, in.IssueID, asset, in.SHA); err != nil {
		return out, err
	}
	if in.PreserveHistoricalReading {
		pins, err := in.publishedPair(ctx, c, editions, in.Version)
		if err != nil {
			return out, err
		}
		out.Reading = &pins
		editions[1].Revision++
	} else {
		for _, locale := range []string{"zh-Hans", "zh-Hant"} {
			if err := in.checkReading(ctx, c, locale); err != nil {
				return out, err
			}
		}
	}
	out.Issue = b
	if dry {
		return out, nil
	}
	if err := submitPublication(ctx, c, in.IssueID, "zh-Hans", in.BulletinSource, in.Version, in.PreserveHistoricalReading); err != nil {
		return out, err
	}
	for {
		current, err := c.Bulletin(ctx, in.IssueID)
		if err != nil {
			return out, err
		}
		if in.PreserveHistoricalReading {
			editions[1].Status = current.Status
			if actual, ok := in.preservedEditions(current, asset, current.Status, in.Version+1); !ok || actual != editions {
				return out, &Error{Code: "state_changed"}
			}
			if current.Status == "published" {
				if err := in.recheckPublished(ctx, c, editions, in.Version+1, *out.Reading); err != nil {
					return out, err
				}
			}
		} else {
			a, ok := in.pair(current, asset, current.Status, in.Version+1)
			if !ok || a != before {
				return out, &Error{Code: "state_changed"}
			}
		}
		switch current.Status {
		case "published":
			out.Issue = current
			return out, nil
		case "publishing":
			select {
			case <-ctx.Done():
				return out, ctx.Err()
			case <-time.After(3 * time.Second):
			}
		default:
			return out, &Error{Code: "publication_unconfirmed"}
		}
	}
}

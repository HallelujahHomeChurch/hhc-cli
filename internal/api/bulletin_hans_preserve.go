package api

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
)

// Only return revision pins. Private titles and local document content must
// never enter CLI output.
type publishedReading struct {
	DocumentID string `json:"documentId"`
	Version    int64  `json:"version"`
	Revision   int64  `json:"revision"`
	Confirmed  bool   `json:"confirmed"`
	Content    string `json:"contentHash"`
	Layout     string `json:"layoutValidationHash"`
	Pages      int    `json:"pageCount"`
}
type publishedPair struct {
	Hant publishedReading `json:"zh-Hant"`
	Hans publishedReading `json:"zh-Hans"`
}
type publicationMetadata struct {
	Title, Subtitle, Date string
	IssueNumber           int
}

// Enforce a single transition on a pre-existing placeholder, independent of
// its starting version (conversion can advance it before any PDF exists).
func (in HansOriginal) preservedEditions(b Bulletin, asset, status string, version int64) ([2]bulletinEdition, bool) {
	var pair [2]bulletinEdition
	if !in.PreserveHistoricalReading || b.ID != in.IssueID || b.Number != in.Number || b.Date != in.Date || b.Version != version || b.Status != status || len(b.Versions) != 2 {
		return pair, false
	}
	pair = [2]bulletinEdition{b.Versions[0], b.Versions[1]}
	if pair[0].Locale == "zh-Hans" {
		pair[0], pair[1] = pair[1], pair[0]
	}
	t, s := pair[0], pair[1]
	if t.Locale != "zh-Hant" || t.Series != "general" || t.Status != "published" || t.Asset != in.Traditional || t.Revision < 1 ||
		s.Locale != "zh-Hans" || s.Series != "general" || s.Asset != asset || s.Revision < 1 || strings.TrimSpace(s.Title) == "" {
		return pair, false
	}
	if asset == "" {
		return pair, status == "published" && s.FileName == "" && s.Status == "draft" && s.Revision <= math.MaxInt64-2
	}
	return pair, s.Revision >= 2 && s.Status == status && s.FileName == fmt.Sprintf("%d-zh-Hans.pdf", in.Number) && (status != "draft" || s.Revision < math.MaxInt64)
}

func (in HansOriginal) publishedPair(ctx context.Context, c bulletinAPI, editions [2]bulletinEdition, version int64) (publishedPair, error) {
	var pair publishedPair
	for i, ed := range editions {
		var r struct {
			readingState
			Canonical  publicationMetadata  `json:"canonicalMetadata"`
			Frozen     *publicationMetadata `json:"publishedMetadata"`
			Confirmed  *bool                `json:"confirmed"`
			Pending    *bool                `json:"metadataSyncPending"`
			Automation struct {
				AutoPublish bool
				Update      *bulletinJob
			}
			Derivation *struct {
				SourceDocumentID, SourceContentHash string
				SourceRevision                      int64
				Stale                               *bool
			}
		}
		if err := c.request(ctx, "bulletin_reading", http.MethodGet, bulletinPath+"/"+in.IssueID+"/online/general/"+ed.Locale, bulletinRead, nil, nil, &r); err != nil {
			return pair, err
		}
		expected := publicationMetadata{ed.Title, ed.Subtitle, in.Date, in.Number}
		if r.IssueID != in.IssueID || r.Series != "general" || r.Locale != ed.Locale || r.CanonicalVersion != version || r.PDF != ed.Status ||
			r.Canonical != expected || r.Frozen == nil || *r.Frozen != expected || strings.TrimSpace(ed.Title) == "" ||
			!ValidRecordingID(r.DocumentID) || r.Version <= 0 || r.Draft != "published" || r.Local == nil || r.Published == nil || *r.Published < 1 || *r.Published != r.Local.Revision ||
			r.Confirmed == nil || r.Pending == nil || *r.Pending || r.Incoming != nil || r.Automation.AutoPublish || r.Automation.Update != nil ||
			(r.Extraction != nil && r.Extraction.Status != "review_ready") || (r.Layout != nil && r.Layout.Status != "ready") {
			return pair, &Error{Code: "state_changed"}
		}
		d := r.Local.Document
		if d.IssueID != in.IssueID || d.Series != "general" || d.Locale != ed.Locale || len(d.Pages) == 0 || !planDigest.MatchString(d.Manifest.Hash) || !planDigest.MatchString(d.Manifest.ContentHash) {
			return pair, &Error{Code: "state_changed"}
		}
		pin := publishedReading{r.DocumentID, r.Version, *r.Published, *r.Confirmed, d.Manifest.ContentHash, d.Manifest.Hash, len(d.Pages)}
		if i == 0 {
			if r.Conversion != nil || r.Derivation != nil {
				return pair, &Error{Code: "state_changed"}
			}
			pair.Hant = pin
		} else {
			source := r.Derivation
			if pin.DocumentID == pair.Hant.DocumentID || r.Conversion == nil || r.Conversion.Status != "review_ready" || source == nil || source.Stale == nil || *source.Stale || source.SourceDocumentID != pair.Hant.DocumentID || source.SourceRevision != pair.Hant.Revision || source.SourceContentHash != pair.Hant.Content {
				return pair, &Error{Code: "state_changed"}
			}
			pair.Hans = pin
		}
	}
	return pair, nil
}

func (in HansOriginal) recheckPublished(ctx context.Context, c bulletinAPI, editions [2]bulletinEdition, version int64, want publishedPair) error {
	got, err := in.publishedPair(ctx, c, editions, version)
	if err != nil {
		return err
	}
	if got != want {
		return &Error{Code: "state_changed"}
	}
	return nil
}

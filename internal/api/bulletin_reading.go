package api

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

// These projections deliberately omit the edition text, source links and review notes.
type bulletinJob struct {
	Status         string `json:"status"`
	Attempts       int    `json:"attempts"`
	ResultRevision *int64 `json:"resultRevision"`
}
type readingJob struct {
	bulletinJob
	ID string `json:"id,omitempty"`
}

func (j readingJob) MarshalJSON() ([]byte, error) {
	if !ValidRecordingID(j.ID) {
		j.ID = ""
	}
	type safeJob readingJob
	return json.Marshal(safeJob(j))
}

type readingRevision struct {
	Document struct {
		IssueID  string     `json:"issueId"`
		Series   string     `json:"series"`
		Locale   string     `json:"contentLocale"`
		Pages    []struct{} `json:"pages"`
		Manifest struct {
			Hash        string `json:"layoutValidationHash"`
			ContentHash string `json:"contentHash"`
		} `json:"layoutManifest"`
	} `json:"document"`
	Revision int64      `json:"revision"`
	Warnings []struct{} `json:"reviewIssues"`
}

type readingState struct {
	DocumentID string `json:"documentId"`
	Metadata   struct {
		Number int `json:"issueNumber"`
	} `json:"canonicalMetadata"`
	IssueID          string           `json:"issueId"`
	Series           string           `json:"series"`
	Locale           string           `json:"contentLocale"`
	CanonicalVersion int64            `json:"canonicalVersion"`
	Version          int64            `json:"version"`
	PDF              string           `json:"pdfStatus"`
	Draft            string           `json:"draftStatus"`
	BaseRevision     *int64           `json:"baseRevision,omitempty"`
	Local            *readingRevision `json:"local"`
	Incoming         *int64           `json:"incomingRevision"`
	Published        *int64           `json:"publishedRevision"`
	Pending          bool             `json:"metadataSyncPending"`
	Confirmed        bool             `json:"confirmed"`
	Extraction       *readingJob      `json:"extraction"`
	Layout           *readingJob      `json:"layout"`
	Conversion       *bulletinJob     `json:"conversion"`
}

func (r readingRevision) MarshalJSON() ([]byte, error) {
	hash := r.Document.Manifest.Hash
	if !planDigest.MatchString(hash) {
		hash = ""
	}
	content := r.Document.Manifest.ContentHash
	if !planDigest.MatchString(content) {
		content = ""
	}
	return json.Marshal(struct {
		ContentHash          string `json:"contentHash,omitempty"`
		LayoutValidationHash string `json:"layoutValidationHash,omitempty"`
		PageCount            int    `json:"pageCount"`
		Revision             int64  `json:"revision"`
		ReviewCount          int    `json:"reviewCount"`
	}{content, hash, len(r.Document.Pages), r.Revision, len(r.Warnings)})
}

func (c *Client) BulletinReading(ctx context.Context, id, locale string) (any, error) {
	if !ValidRecordingID(id) || (locale != "zh-Hant" && locale != "zh-Hans") {
		return nil, auth.ErrInvalidAuthInput
	}
	var state readingState
	if err := c.request(ctx, "bulletin_reading", "GET", bulletinPath+"/"+id+"/online/general/"+locale, bulletinRead, nil, nil, &state); err != nil {
		return nil, err
	}
	if state.IssueID != id || state.Series != "general" || state.Locale != locale || state.CanonicalVersion < 1 || state.Version < 0 {
		return nil, ErrInvalidResponse
	}
	return state, nil
}

type queuedReading struct {
	DocumentID string      `json:"documentId"`
	Version    int64       `json:"version"`
	Job        bulletinJob `json:"job"`
}

// ExtractHistory stages a draft only. The CMS also checks the original under lock.
func (c *Client) ExtractHistory(ctx context.Context, id, asset string, s BulletinSource, version int64) (any, error) {
	return extractHistory(ctx, c, id, asset, s, version)
}
func extractHistory(ctx context.Context, c bulletinAPI, id, asset string, s BulletinSource, version int64) (any, error) {
	if !ValidRecordingID(id) || !ValidBulletinAssetID(asset) || !s.Valid() || s.Number >= 1739 || version < 1 {
		return nil, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinRead, bulletinWrite); err != nil {
		return nil, err
	}
	b, err := c.Bulletin(ctx, id)
	if err != nil {
		return nil, err
	}
	if !b.publishedSource(id, asset, s, version) {
		return nil, &Error{Code: "state_changed"}
	}
	source := struct {
		BulletinSource
		Asset string `json:"assetId"`
	}{s, asset}
	raw, err := json.Marshal(map[string]any{"canonicalVersion": version, "historySource": source})
	if err != nil {
		return nil, err
	}
	var result queuedReading
	err = c.request(ctx, "bulletin_extract", "POST", bulletinPath+"/"+id+"/online/general/zh-Hant/extractions", bulletinWrite, raw, http.Header{"If-Match": {`"0"`}}, &result, 202)
	if err != nil {
		return nil, err
	}
	if !ValidRecordingID(result.DocumentID) || result.Version < 1 || result.Job.Status == "" {
		return nil, ErrInvalidResponse
	}
	return result, nil
}

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

// Decode only the provenance needed for a retry. Never return the CMS draft.
type retryState struct {
	IssueID           string
	DocumentID        string
	Series            string
	ContentLocale     string
	Version           int64
	CanonicalVersion  int64
	CanonicalMetadata struct {
		IssueNumber int
		Date        string
	}
	PDFStatus    string
	DraftStatus  string
	BaseRevision int64
	Local        struct {
		Revision int64
		Document struct {
			IssueID             string
			Series              string
			ContentLocale       string
			SourceAssetChecksum string
		}
	}
	IncomingRevision    *int64
	PublishedRevision   *int64
	Confirmed           *bool
	MetadataSyncPending *bool
	Automation          struct {
		AutoPublish *bool
		Update      *bulletinJob
	}
	Extraction *bulletinJob
	Layout     struct {
		bulletinJob
		ID        string
		ErrorCode string
	}
}

func (d retryState) eligible(id string, s BulletinSource, version int64) bool {
	return d.failedFirstLayout(id, s, version) && d.Extraction != nil &&
		d.Extraction.Status == "review_ready" && d.Extraction.ResultRevision != nil && *d.Extraction.ResultRevision == d.Local.Revision
}

func (d retryState) failedFirstLayout(id string, s BulletinSource, version int64) bool {
	doc := d.Local.Document
	// A fresh extraction starts at version 1. Queuing its first layout adds
	// one version. A restore always advances both revision and version.
	return d.IssueID == id && ValidRecordingID(d.DocumentID) && d.Series == "general" && d.ContentLocale == "zh-Hant" &&
		d.CanonicalVersion == version && d.CanonicalMetadata.IssueNumber == s.Number && d.CanonicalMetadata.Date == s.Date &&
		d.PDFStatus == "published" && d.DraftStatus == "reviewRequired" && d.Version == 2 && d.BaseRevision == 1 && d.Local.Revision == 1 &&
		doc.IssueID == id && doc.Series == d.Series && doc.ContentLocale == d.ContentLocale && doc.SourceAssetChecksum == s.SHA &&
		d.IncomingRevision == nil && d.PublishedRevision == nil && d.Confirmed != nil && !*d.Confirmed &&
		d.MetadataSyncPending != nil && !*d.MetadataSyncPending &&
		d.Automation.AutoPublish != nil && !*d.Automation.AutoPublish && d.Automation.Update == nil &&
		d.Layout.Status == "failed" && d.Layout.ResultRevision == nil
}

type layoutRetry struct {
	DryRun      bool   `json:"dryRun"`
	DocumentID  string `json:"documentId"`
	Version     int64  `json:"version"`
	Revision    int64  `json:"revision"`
	LayoutJobID string `json:"layoutJobId,omitempty"`
}

func (c *Client) RetryBulletinLayout(ctx context.Context, id, asset string, s BulletinSource, version int64, dryRun bool) (any, error) {
	return retryBulletinLayout(ctx, c, id, asset, s, version, dryRun)
}

func retryBulletinLayout(ctx context.Context, c bulletinAPI, id, asset string, s BulletinSource, version int64, dryRun bool) (any, error) {
	if !ValidRecordingID(id) || !ValidBulletinAssetID(asset) || !s.Valid() || s.Number >= 1739 || version < 1 {
		return nil, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinRead, bulletinPublish); err != nil {
		return nil, err
	}
	b, err := c.Bulletin(ctx, id)
	if err != nil {
		return nil, err
	}
	if !b.publishedSource(id, asset, s, version) {
		return nil, &Error{Code: "state_changed"}
	}
	path := bulletinPath + "/" + id + "/online/general/zh-Hant"
	var d retryState
	if err := c.request(ctx, "bulletin_reading", http.MethodGet, path, bulletinRead, nil, nil, &d); err != nil {
		return nil, err
	}
	if !d.eligible(id, s, version) {
		return nil, &Error{Code: "state_changed"}
	}
	if dryRun {
		return layoutRetry{DryRun: true, DocumentID: d.DocumentID, Version: d.Version, Revision: d.Local.Revision}, nil
	}
	return restoreLayout(ctx, c, path, d)
}

func restoreLayout(ctx context.Context, c bulletinAPI, path string, d retryState) (layoutRetry, error) {
	raw, err := json.Marshal(map[string]int64{"canonicalVersion": d.CanonicalVersion})
	if err != nil {
		return layoutRetry{}, err
	}
	headers := http.Header{"If-Match": {fmt.Sprintf(`"%d"`, d.Version)}}
	path += fmt.Sprintf("/revisions/%d/restore", d.Local.Revision)
	var result layoutRetry
	if err := c.request(ctx, "bulletin_retry_layout", http.MethodPost, path, bulletinPublish, raw, headers, &result, http.StatusOK); err != nil {
		return layoutRetry{}, err
	}
	if result.DryRun || result.DocumentID != d.DocumentID || result.Version != d.Version+1 || result.Revision != d.Local.Revision+1 || !ValidRecordingID(result.LayoutJobID) {
		return layoutRetry{}, ErrInvalidResponse
	}
	return result, nil
}

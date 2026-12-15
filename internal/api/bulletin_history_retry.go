package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

// Missing fields are not evidence of absence. Never retain a draft or its text.
type explicitNull bool

func (n *explicitNull) UnmarshalJSON(raw []byte) error {
	*n = string(raw) == "null"
	return nil
}

type historyFailure struct {
	IssueID, DocumentID, Series, ContentLocale string
	Version, CanonicalVersion                  int64
	CanonicalMetadata                          struct {
		IssueNumber int
		Date        string
	}
	PDFStatus, DraftStatus                                                              string
	BaseRevision, Local, IncomingRevision, PublishedRevision, PublishedMetadata, Layout explicitNull
	Conversion, Derivation                                                              *struct{}
	Confirmed, MetadataSyncPending                                                      *bool
	Automation                                                                          struct {
		AutoPublish *bool
		Update      explicitNull
	}
	Extraction struct {
		ID, Status, ErrorCode string
		ResultRevision        explicitNull
		HistoryRetryEligible  bool
	}
}

func (d historyFailure) eligible(id string, s BulletinSource, version int64) bool {
	e := d.Extraction
	return d.IssueID == id && ValidRecordingID(d.DocumentID) && d.Series == "general" && d.ContentLocale == "zh-Hant" &&
		d.Version == 1 && d.CanonicalVersion == version && d.CanonicalMetadata.IssueNumber == s.Number && d.CanonicalMetadata.Date == s.Date &&
		d.PDFStatus == "published" && d.DraftStatus == "extractionFailed" &&
		bool(d.BaseRevision && d.Local && d.IncomingRevision && d.PublishedRevision && d.PublishedMetadata && d.Layout && d.Automation.Update && e.ResultRevision) &&
		d.Conversion == nil && d.Derivation == nil && d.Confirmed != nil && !*d.Confirmed && d.MetadataSyncPending != nil && !*d.MetadataSyncPending &&
		d.Automation.AutoPublish != nil && !*d.Automation.AutoPublish &&
		e.HistoryRetryEligible && e.Status == "failed" && e.ErrorCode == "recognition_failed" && ValidRecordingID(e.ID)
}

type historyRetryResult struct {
	DryRun      bool   `json:"dryRun"`
	DocumentID  string `json:"documentId"`
	Version     int64  `json:"version"`
	FailedJobID string `json:"historyFailedJobId"`
	Job         *struct {
		ID             string `json:"id"`
		Status         string `json:"status"`
		ResultRevision *int64 `json:"resultRevision"`
	} `json:"job,omitempty"`
}

// RetryHistoryExtraction can only queue one private historical extraction.
// CMS rechecks the failed job and source under lock, including on replay.
func (c *Client) RetryHistoryExtraction(ctx context.Context, id, asset string, s BulletinSource, version int64, dryRun bool) (any, error) {
	return retryHistoryExtraction(ctx, c, id, asset, s, version, dryRun)
}
func retryHistoryExtraction(ctx context.Context, c bulletinAPI, id, asset string, s BulletinSource, version int64, dryRun bool) (any, error) {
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
	if err := checkBulletinScan(ctx, c, id, asset, s.SHA); err != nil {
		return nil, err
	}
	path := bulletinPath + "/" + id + "/online/general/zh-Hant"
	var d historyFailure
	if err := c.request(ctx, "bulletin_reading", http.MethodGet, path, bulletinRead, nil, nil, &d); err != nil {
		return nil, err
	}
	if !d.eligible(id, s, version) {
		return nil, &Error{Code: "state_changed"}
	}
	if dryRun {
		return historyRetryResult{DryRun: true, DocumentID: d.DocumentID, Version: d.Version, FailedJobID: d.Extraction.ID}, nil
	}
	source := struct {
		BulletinSource
		Asset string `json:"assetId"`
	}{s, asset}
	raw, err := json.Marshal(map[string]any{"canonicalVersion": version, "historySource": source, "historyFailedJobId": d.Extraction.ID, "retry": true, "autoPublish": false, "notifySubscribers": false})
	if err != nil {
		return nil, err
	}
	headers := http.Header{"If-Match": {fmt.Sprintf(`"%d"`, d.Version)}}
	var result historyRetryResult
	if err := c.request(ctx, "bulletin_extract", http.MethodPost, path+"/extractions", bulletinWrite, raw, headers, &result, http.StatusAccepted); err != nil {
		return nil, err
	}
	j := result.Job
	if result.DryRun || result.DocumentID != d.DocumentID || result.Version != d.Version || j == nil || !ValidRecordingID(j.ID) || j.ID == d.Extraction.ID || j.ResultRevision != nil || (j.Status != "queued" && j.Status != "parsing") {
		return nil, ErrInvalidResponse
	}
	result.FailedJobID = d.Extraction.ID
	return result, nil
}

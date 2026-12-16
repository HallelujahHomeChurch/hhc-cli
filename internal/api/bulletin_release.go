package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

// HistoryConfirmation pins the exact worker measurement reviewed by the operator.
// The caller cannot supply an exception list.
type HistoryConfirmation struct {
	Locale           string `json:"-"`
	Version          int64  `json:"-"`
	CanonicalVersion int64  `json:"canonicalVersion"`
	Revision         int64  `json:"revision"`
	LayoutHash       string `json:"layoutValidationHash"`
	PageCount        int    `json:"pageCount"`
}

func (in HistoryConfirmation) Valid() bool {
	return (in.Locale == "zh-Hant" || in.Locale == "zh-Hans") && in.Version > 0 && in.CanonicalVersion > 0 &&
		in.Revision > 0 && planDigest.MatchString(in.LayoutHash) && in.PageCount >= 1 && in.PageCount <= 80
}

func (in HistoryConfirmation) matches(id string, state readingState) bool {
	local := state.Local
	return state.IssueID == id && ValidRecordingID(state.DocumentID) && state.Series == "general" && state.Locale == in.Locale &&
		state.Metadata.Number > 0 && state.Metadata.Number < 1739 && state.Version == in.Version && state.CanonicalVersion == in.CanonicalVersion &&
		!state.Confirmed && state.Incoming == nil && state.Published == nil && local != nil && local.Revision == in.Revision &&
		local.Warnings != nil && len(local.Warnings) == 0 && local.Document.IssueID == id && local.Document.Series == "general" &&
		local.Document.Locale == in.Locale && local.Document.Manifest.Hash == in.LayoutHash && len(local.Document.Pages) == in.PageCount
}

type confirmedHistory struct {
	DocumentID string `json:"documentId"`
	Version    int64  `json:"version"`
	Revision   int64  `json:"revision"`
}

func (c *Client) ConfirmHistory(ctx context.Context, id string, in HistoryConfirmation) (any, error) {
	return confirmHistory(ctx, c, id, in)
}
func confirmHistory(ctx context.Context, c bulletinAPI, id string, in HistoryConfirmation) (any, error) {
	if !ValidRecordingID(id) || !in.Valid() {
		return nil, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinRead, bulletinWrite); err != nil {
		return nil, err
	}
	path := bulletinPath + "/" + id + "/online/general/" + in.Locale
	var state readingState
	if err := c.request(ctx, "bulletin_reading", http.MethodGet, path, bulletinRead, nil, nil, &state); err != nil {
		return nil, err
	}
	if !in.matches(id, state) {
		return nil, &Error{Code: "state_changed"}
	}
	raw, err := json.Marshal(struct {
		HistoryConfirmation
		AcceptedIssues []struct{} `json:"acceptedIssues"`
	}{in, []struct{}{}})
	if err != nil {
		return nil, err
	}
	var result confirmedHistory
	headers := http.Header{"If-Match": {fmt.Sprintf(`"%d"`, in.Version)}}
	if err = c.request(ctx, "bulletin_confirm_history", http.MethodPost, path+"/confirm", bulletinWrite, raw, headers, &result, http.StatusOK); err != nil {
		return nil, err
	}
	if result.DocumentID != state.DocumentID || result.Version != in.Version+1 || result.Revision != in.Revision {
		return nil, ErrInvalidResponse
	}
	return result, nil
}

// HistoryReview identifies delegated evidence without creating a human confirmation.
type HistoryReview struct {
	Locale               string `json:"locale"`
	Revision             int64  `json:"revision"`
	ContentHash          string `json:"contentHash"`
	LayoutValidationHash string `json:"layoutValidationHash"`
	PageCount            int    `json:"pageCount"`
	ReviewDigest         string `json:"reviewDigest"`
}

func (r HistoryReview) valid(targetVersion int64) bool {
	return (r.Locale == "zh-Hant" || (r.Locale == "zh-Hans" && targetVersion > 0)) &&
		r.Revision > 0 && r.PageCount > 0 && r.PageCount <= 80 &&
		planDigest.MatchString(r.ContentHash) && planDigest.MatchString(r.LayoutValidationHash) && planDigest.MatchString(r.ReviewDigest)
}

type HistoryRelease struct {
	Action           string         `json:"action"`
	Version          int64          `json:"-"`
	CanonicalVersion int64          `json:"canonicalVersion"`
	TargetVersion    int64          `json:"targetVersion"`
	SourceChecksum   string         `json:"sourceChecksum"`
	DryRun           bool           `json:"dryRun"`
	PlanHash         string         `json:"planHash,omitempty"`
	Review           *HistoryReview `json:"review,omitempty"`
}

func (in HistoryRelease) Valid() bool {
	if in.Version < 1 || in.CanonicalVersion < 1 || in.TargetVersion < 0 || !planDigest.MatchString(in.SourceChecksum) ||
		(in.DryRun && in.PlanHash != "") || (!in.DryRun && !planDigest.MatchString(in.PlanHash)) {
		return false
	}
	if in.Action == "review" {
		return in.Review != nil && in.Review.valid(in.TargetVersion)
	}
	return in.Review == nil && (in.Action == "convert" || (in.TargetVersion > 0 && (in.Action == "publish" || in.Action == "withdraw")))
}

type historyReleaseReceipt struct {
	Action         string `json:"action"`
	DryRun         *bool  `json:"dryRun"`
	PlanHash       string `json:"planHash"`
	SourceRevision int64  `json:"sourceRevision"`
	TargetRevision *int64 `json:"targetRevision"`
}

// CMS validates current confirmations and binds the plan to both editions.
// Never infer a confirmation, chain actions or submit a preview automatically.
func (c *Client) ReleaseHistory(ctx context.Context, id string, in HistoryRelease) (any, error) {
	return releaseHistory(ctx, c, id, in)
}
func releaseHistory(ctx context.Context, c bulletinAPI, id string, in HistoryRelease) (any, error) {
	if !ValidRecordingID(id) || !in.Valid() {
		return nil, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinWrite, bulletinPublish); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	path := bulletinPath + "/" + id + "/online/general/zh-Hant/history-releases"
	headers := http.Header{"If-Match": {fmt.Sprintf(`"%d"`, in.Version)}}
	var out historyReleaseReceipt
	if err = c.request(ctx, "bulletin_release_history", http.MethodPost, path, bulletinPublish, raw, headers, &out, http.StatusOK); err != nil {
		return nil, err
	}
	if out.Action != in.Action || out.DryRun == nil || *out.DryRun != in.DryRun || !planDigest.MatchString(out.PlanHash) ||
		(!in.DryRun && out.PlanHash != in.PlanHash) || out.SourceRevision < 1 || out.TargetRevision == nil || *out.TargetRevision < 0 || ((in.Action == "publish" || in.Action == "withdraw") && *out.TargetRevision == 0) {
		return nil, ErrInvalidResponse
	}
	if review := in.Review; review != nil {
		revision := out.SourceRevision
		if review.Locale == "zh-Hans" {
			revision = *out.TargetRevision
		}
		if review.Revision != revision || (in.TargetVersion == 0 && *out.TargetRevision != 0) {
			return nil, ErrInvalidResponse
		}
	}
	return out, nil
}

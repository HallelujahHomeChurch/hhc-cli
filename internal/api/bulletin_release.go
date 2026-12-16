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

type HistoryRelease struct {
	Action           string `json:"action"`
	Version          int64  `json:"-"`
	CanonicalVersion int64  `json:"canonicalVersion"`
	TargetVersion    int64  `json:"targetVersion"`
	SourceChecksum   string `json:"sourceChecksum"`
	DryRun           bool   `json:"dryRun"`
	PlanHash         string `json:"planHash,omitempty"`
}

func (in HistoryRelease) Valid() bool {
	return (in.Action == "convert" || in.Action == "publish" || in.Action == "withdraw") &&
		in.Version > 0 && in.CanonicalVersion > 0 && in.TargetVersion >= 0 && (in.TargetVersion > 0 || in.Action == "convert") &&
		planDigest.MatchString(in.SourceChecksum) && ((in.DryRun && in.PlanHash == "") || (!in.DryRun && planDigest.MatchString(in.PlanHash)))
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
		(!in.DryRun && out.PlanHash != in.PlanHash) || out.SourceRevision < 1 || out.TargetRevision == nil || *out.TargetRevision < 0 || (in.Action != "convert" && *out.TargetRevision == 0) {
		return nil, ErrInvalidResponse
	}
	return out, nil
}

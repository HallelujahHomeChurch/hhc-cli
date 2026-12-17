package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

type ImportLayoutRetry struct {
	DocumentID      string
	LayoutJobID     string
	HistoryPlanHash string
	DryRun          bool
	PlanHash        string
}

func (in ImportLayoutRetry) Valid() bool {
	return ValidRecordingID(in.DocumentID) && ValidRecordingID(in.LayoutJobID) &&
		planDigest.MatchString(in.HistoryPlanHash) &&
		((in.DryRun && in.PlanHash == "") || (!in.DryRun && planDigest.MatchString(in.PlanHash)))
}

type importLayoutReceipt struct {
	layoutRetry
	PlanHash          string `json:"planHash"`
	FailedLayoutJobID string `json:"failedLayoutJobId"`
}

func (c *Client) RetryImportedLayout(ctx context.Context, id string, draft *HistoryImport, in ImportLayoutRetry) (any, error) {
	return retryImportedLayout(ctx, c, id, draft, in)
}

func retryImportedLayout(ctx context.Context, c bulletinAPI, id string, draft *HistoryImport, in ImportLayoutRetry) (any, error) {
	if !ValidRecordingID(id) || !in.Valid() || draft == nil || draft.extractor != nil || draft.plan != in.HistoryPlanHash || len(draft.body) == 0 {
		return nil, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinRead, bulletinWrite, bulletinPublish); err != nil {
		return nil, err
	}
	b, err := c.Bulletin(ctx, id)
	if err != nil {
		return nil, err
	}
	if !b.publishedSource(id, draft.asset, draft.source, draft.version) {
		return nil, &Error{Code: "state_changed"}
	}
	if err = checkBulletinScan(ctx, c, id, draft.asset, draft.source.SHA); err != nil {
		return nil, err
	}
	path := bulletinPath + "/" + id + "/online/general/zh-Hant"
	var state retryState
	if err = c.request(ctx, "bulletin_reading", http.MethodGet, path, bulletinRead, nil, nil, &state); err != nil {
		return nil, err
	}
	if !state.failedFirstLayout(id, draft.source, draft.version) || state.Extraction != nil ||
		state.DocumentID != in.DocumentID || state.Layout.ID != in.LayoutJobID || state.Layout.Attempts < 1 || state.Layout.ErrorCode == "" {
		return nil, &Error{Code: "state_changed"}
	}
	// Pin the exact input bytes and failed worker snapshot to this read-only preview.
	raw, err := json.Marshal([]any{"retry-history-layout-v1", sha256.Sum256(draft.body), state})
	if err != nil {
		return nil, err
	}
	receipt := importLayoutReceipt{PlanHash: fmt.Sprintf("%x", sha256.Sum256(raw)), FailedLayoutJobID: in.LayoutJobID}
	if in.DryRun {
		receipt.layoutRetry = layoutRetry{DryRun: true, DocumentID: state.DocumentID, Version: state.Version, Revision: state.Local.Revision}
		return receipt, nil
	}
	if in.PlanHash != receipt.PlanHash {
		return nil, &Error{Code: "state_changed"}
	}
	// Only after confirming a published source and existing v2 document, replay
	// the original request. CMS forbids initial import over an existing revision.
	// Only the original actor can retrieve the immutable receipt for this plan.
	original, err := submitHistoryImport(ctx, c, id, draft, true)
	if err != nil {
		return nil, err
	}
	if original.DocumentID != state.DocumentID || original.LayoutJobID != state.Layout.ID ||
		original.Revision != state.Local.Revision || original.Version != state.Version {
		return nil, &Error{Code: "state_changed"}
	}
	receipt.layoutRetry, err = restoreLayout(ctx, c, path, state)
	if err != nil {
		return nil, err
	}
	if receipt.LayoutJobID == in.LayoutJobID {
		return nil, ErrInvalidResponse
	}
	return receipt, nil
}

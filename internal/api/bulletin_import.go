package api

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

const historyImportWrite = "bulletin_import_write"

const MaxHistoryDraftBytes = 4 << 20

var planDigest = regexp.MustCompile("^[0-9a-f]{64}$")

// This is a compare-and-swap condition on the original extraction, never
// permission to replace an arbitrary Local document.
type extractorDraft struct {
	DocumentID      string
	Version         int64
	BaseRevision    int64
	LocalRevision   int64
	ExtractionJobID string
	LayoutJobID     string
}

func (d *extractorDraft) parse(raw json.RawMessage) bool {
	return importFields(raw, map[string]any{
		"documentId": &d.DocumentID, "version": &d.Version,
		"baseRevision": &d.BaseRevision, "localRevision": &d.LocalRevision,
		"extractionJobId": &d.ExtractionJobID, "layoutJobId": &d.LayoutJobID,
	}) && ValidRecordingID(d.DocumentID) && ValidRecordingID(d.ExtractionJobID) && ValidRecordingID(d.LayoutJobID) &&
		d.DocumentID != d.ExtractionJobID && d.DocumentID != d.LayoutJobID && d.ExtractionJobID != d.LayoutJobID &&
		d.Version >= 2 && d.Version < math.MaxInt64 && d.BaseRevision == 1 &&
		d.LocalRevision > d.BaseRevision && d.LocalRevision < math.MaxInt64
}

// HistoryImport is a validated request. Private source data must never become
// CLI output or be written to operation journals.
type HistoryImport struct {
	source    BulletinSource
	asset     string
	version   int64
	failedJob string
	extractor *extractorDraft
	plan      string
	body      []byte
}

// Reject duplicate and noncanonical fields before interpreting mode or source.
// Nested content is forwarded untouched for strict validation by CMS.
func importFields(raw []byte, fields map[string]any) bool {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil || dec.Decode(fields[name]) != nil {
			return false
		}
		delete(fields, name)
	}
	_, err := dec.Token()
	return err == nil
}

func ParseHistoryImport(raw []byte, dry bool, plan string) (*HistoryImport, error) {
	if len(raw) > MaxHistoryDraftBytes || !utf8.Valid(raw) || !json.Valid(raw) ||
		(dry && plan != "") || (!dry && !planDigest.MatchString(plan)) {
		return nil, auth.ErrInvalidAuthInput
	}
	in := &HistoryImport{plan: plan}
	var preview bool
	var source, failed, extractor json.RawMessage
	var pages, components, locations []json.RawMessage
	if !importFields(raw, map[string]any{
		"canonicalVersion": &in.version, "historySource": &source, "dryRun": &preview,
		"historyFailedJobId": &failed, "historyExtractorDraft": &extractor, "pages": &pages, "components": &components, "provenance": &locations,
	}) || !preview || in.version < 1 || len(pages) < 4 || len(pages) > 40 || len(components) < 6 || len(components) > 256 ||
		len(locations) < 1 || len(locations) > 50000 || !importFields(source, map[string]any{
		"issueNumber": &in.source.Number, "issueDate": &in.source.Date, "checksumSha256": &in.source.SHA, "assetId": &in.asset,
	}) || !in.source.Valid() || in.source.Number >= 1739 || !bulletinAssetID.MatchString(in.asset) || !ValidBulletinAssetID(in.asset) {
		return nil, auth.ErrInvalidAuthInput
	}
	body := map[string]any{"canonicalVersion": in.version, "historySource": source, "dryRun": dry, "pages": pages, "components": components, "provenance": locations}
	if extractor != nil {
		in.extractor = new(extractorDraft)
		if failed != nil || !in.extractor.parse(extractor) {
			return nil, auth.ErrInvalidAuthInput
		}
		body["historyExtractorDraft"] = extractor
	}
	if failed != nil {
		if json.Unmarshal(failed, &in.failedJob) != nil || !ValidRecordingID(in.failedJob) {
			return nil, auth.ErrInvalidAuthInput
		}
		body["historyFailedJobId"] = in.failedJob
	}
	if !dry {
		body["planHash"] = plan
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(body) != nil || buf.Len()-1 > MaxHistoryDraftBytes {
		return nil, auth.ErrInvalidAuthInput
	}
	in.body = bytes.TrimSuffix(buf.Bytes(), []byte{'\n'})
	return in, nil
}

type historyImportReceipt struct {
	DryRun      *bool  `json:"dryRun"`
	PlanHash    string `json:"planHash"`
	DocumentID  string `json:"documentId,omitempty"`
	LayoutJobID string `json:"layoutJobId,omitempty"`
	Version     int64  `json:"version,omitempty"`
	Revision    int64  `json:"revision,omitempty"`
	Replay      *bool  `json:"replay"`
}

func (c *Client) ImportHistory(ctx context.Context, id string, in *HistoryImport) (any, error) {
	return importHistory(ctx, c, id, in)
}
func importHistory(ctx context.Context, c bulletinAPI, id string, in *HistoryImport) (any, error) {
	if !ValidRecordingID(id) || in == nil || len(in.body) == 0 {
		return nil, auth.ErrInvalidAuthInput
	}
	if err := c.RequireScopes(bulletinRead, bulletinWrite); err != nil {
		return nil, err
	}
	b, err := c.Bulletin(ctx, id)
	if err != nil {
		return nil, err
	}
	if !b.publishedSource(id, in.asset, in.source, in.version) {
		return nil, &Error{Code: "state_changed"}
	}
	if err = checkBulletinScan(ctx, c, id, in.asset, in.source.SHA); err != nil {
		return nil, err
	}
	out, err := submitHistoryImport(ctx, c, id, in, false)
	if err != nil {
		return nil, err
	}
	return out, nil
}

func submitHistoryImport(ctx context.Context, c bulletinAPI, id string, in *HistoryImport, replayOnly bool) (historyImportReceipt, error) {
	match := `"0"`
	if in.extractor != nil {
		if replayOnly {
			return historyImportReceipt{}, auth.ErrInvalidAuthInput
		}
		match = strconv.Quote(strconv.FormatInt(in.extractor.Version, 10))
	} else if in.failedJob != "" {
		match = `"1"`
	}
	path := bulletinPath + "/" + id + "/online/general/zh-Hant/history-imports"
	var out historyImportReceipt
	stage := "bulletin_import"
	codes := []int{http.StatusOK}
	if in.plan != "" && !replayOnly {
		codes = append(codes, http.StatusAccepted)
		stage = historyImportWrite
	}
	if err := c.request(ctx, stage, http.MethodPost, path, bulletinWrite, in.body, http.Header{"If-Match": {match}}, &out, codes...); err != nil {
		return historyImportReceipt{}, err
	}
	if out.DryRun == nil || out.Replay == nil || (replayOnly && !*out.Replay) || *out.DryRun != (in.plan == "") || !planDigest.MatchString(out.PlanHash) {
		return historyImportReceipt{}, ErrInvalidResponse
	}
	if d := in.extractor; d != nil {
		if out.DocumentID != d.DocumentID {
			return historyImportReceipt{}, ErrInvalidResponse
		}
		if *out.DryRun {
			if *out.Replay || out.LayoutJobID != "" || out.Version != d.Version || out.Revision != d.LocalRevision {
				return historyImportReceipt{}, ErrInvalidResponse
			}
		} else if out.PlanHash != in.plan || out.Version != d.Version+1 || out.Revision != d.LocalRevision+1 ||
			!ValidRecordingID(out.LayoutJobID) || out.LayoutJobID == d.LayoutJobID || out.LayoutJobID == d.ExtractionJobID || out.LayoutJobID == d.DocumentID {
			return historyImportReceipt{}, ErrInvalidResponse
		}
	} else if *out.DryRun {
		if *out.Replay || out.LayoutJobID != "" || out.Revision != 0 || out.Version != 0 ||
			(in.failedJob == "" && out.DocumentID != "") || (in.failedJob != "" && !ValidRecordingID(out.DocumentID)) {
			return historyImportReceipt{}, ErrInvalidResponse
		}
	} else if out.PlanHash != in.plan || out.Version != 2 || out.Revision != 1 || !ValidRecordingID(out.DocumentID) || !ValidRecordingID(out.LayoutJobID) {
		return historyImportReceipt{}, ErrInvalidResponse
	}
	return out, nil
}

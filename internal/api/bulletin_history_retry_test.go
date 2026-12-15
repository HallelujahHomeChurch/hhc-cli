package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const failedHistoryJob = "00000000-0000-4000-8000-000000000061"
const newHistoryJob = "00000000-0000-4000-8000-000000000062"

type historyRetryMock struct {
	bulletinMock
	state, asset, response string
	rejected               error
}

func (m *historyRetryMock) RequireScopes(scopes ...string) error {
	if !reflect.DeepEqual(scopes, []string{bulletinRead, bulletinWrite}) {
		m.t.Fatal("wrong scopes")
	}
	return nil
}
func (m *historyRetryMock) request(_ context.Context, stage, method, path, scope string, body []byte, h http.Header, out any, status ...int) error {
	m.calls++
	base := bulletinPath + "/" + recordingID
	online := base + "/online/general/zh-Hant"
	switch m.calls {
	case 1, 2:
		if method != "GET" || scope != bulletinRead || len(body) != 0 || len(h) != 0 {
			m.t.Fatal("unexpected preflight")
		}
		if m.calls == 1 && path == base+"/assets/"+pdfAssetID {
			return json.Unmarshal([]byte(m.asset), out)
		}
		if m.calls == 2 && path == online {
			return json.Unmarshal([]byte(m.state), out)
		}
		m.t.Fatal("wrong preflight")
	case 3:
		if method != "POST" || path != online+"/extractions" || scope != bulletinWrite || h.Get("If-Match") != `"1"` || len(status) != 1 || status[0] != 202 {
			m.t.Fatal("wrong route or version")
		}
		expected := fmt.Sprintf(`{"canonicalVersion":4,"historySource":{"issueNumber":1730,"issueDate":"2025-01-05","assetId":%q,"checksumSha256":%q},"historyFailedJobId":%q,"retry":true,"notifySubscribers":false,"autoPublish":false}`, pdfAssetID, strings.Repeat("a", 64), failedHistoryJob)
		var got, want any
		if json.Unmarshal(body, &got) != nil || json.Unmarshal([]byte(expected), &want) != nil || !reflect.DeepEqual(got, want) {
			m.t.Fatal("unexpected extraction intent")
		}
		if m.rejected != nil {
			return m.rejected
		}
		return json.Unmarshal([]byte(m.response), out)
	}
	m.t.Fatal("resubmission")
	return nil
}

func TestHistoryExtractionRetry(t *testing.T) {
	s := BulletinSource{1730, "2025-01-05", strings.Repeat("a", 64)}
	fixture := fmt.Sprintf(`{"issueId":%q,"documentId":%q,"series":"general","contentLocale":"zh-Hant","version":1,"canonicalVersion":4,
 "canonicalMetadata":{"issueNumber":1730,"date":"2025-01-05"},"pdfStatus":"published","draftStatus":"extractionFailed",
 "baseRevision":null,"local":null,"incomingRevision":null,"publishedRevision":null,"publishedMetadata":null,"layout":null,
 "confirmed":false,"metadataSyncPending":false,"automation":{"autoPublish":false,"update":null},
 "extraction":{"id":%q,"status":"failed","errorCode":"recognition_failed","historyRetryEligible":true,"resultRevision":null,"reviewIssues":[{"message":"private"}]}}`, recordingID, retryDocumentID, failedHistoryJob)
	asset := fmt.Sprintf(`{"id":%q,"uploadStatus":"completed","scanStatus":"clean","processingStatus":"ready","checksumSha256":%q}`, pdfAssetID, s.SHA)
	reply := fmt.Sprintf(`{"documentId":%q,"version":1,"job":{"id":%q,"status":"queued","errorCode":"private"}}`, retryDocumentID, newHistoryJob)
	m := &historyRetryMock{bulletinMock: bulletinMock{t: t}, state: fixture, asset: asset, response: reply}
	m.issue = Bulletin{ID: recordingID, Number: s.Number, Date: s.Date, Version: 4, Status: "published", Versions: []bulletinEdition{
		{Series: "general", Locale: "zh-Hant", Asset: pdfAssetID, Status: "published"},
		{Series: "general", Locale: "zh-Hans", Asset: strings.Repeat("c", 32), Status: "published"},
	}}
	run := func(dry bool) (any, error) {
		m.calls = 0
		return retryHistoryExtraction(context.Background(), m, recordingID, pdfAssetID, s, 4, dry)
	}
	for _, dry := range []bool{true, false} {
		got, err := run(dry)
		if err != nil {
			t.Fatal(err)
		}
		r := got.(historyRetryResult)
		raw, _ := json.Marshal(got)
		if r.DryRun != dry || r.Version != 1 || r.DocumentID != retryDocumentID || r.FailedJobID != failedHistoryJob || strings.Contains(string(raw), "private") || dry && (m.calls != 2 || r.Job != nil) || !dry && (m.calls != 3 || r.Job == nil || r.Job.ID != newHistoryJob) {
			t.Fatal("unexpected proof or submission")
		}
	}
	for _, pair := range [][2]string{
		{"zh-Hant", "zh-Hans"}, {"general", "children"}, {"1730", "1729"}, {"2025-01-05", "2025-01-04"}, {recordingID, newHistoryJob}, {retryDocumentID, "bad"}, {failedHistoryJob, "bad"},
		{`"version":1`, `"version":0`}, {`"version":1`, `"version":2`}, {`"canonicalVersion":4`, `"canonicalVersion":3`},
		{`"published"`, `"draft"`}, {"extractionFailed", "reviewRequired"}, {"failed", "queued"}, {"recognition_failed", "attempt_limit"},
		{`"historyRetryEligible":true,`, ""}, {`"historyRetryEligible":true`, `"historyRetryEligible":false`},
		{`"local":null,`, ""}, {`"local":null`, `"local":{}`}, {`"baseRevision":null`, `"baseRevision":1`},
		{`"incomingRevision":null`, `"incomingRevision":1`}, {`"publishedRevision":null`, `"publishedRevision":1`}, {`"publishedMetadata":null`, `"publishedMetadata":{}`},
		{`"layout":null`, `"layout":{}`}, {`"layout":null`, `"layout":null,"conversion":{}`},
		{`"confirmed":false`, `"confirmed":true`}, {`"metadataSyncPending":false`, `"metadataSyncPending":true`}, {`"autoPublish":false`, `"autoPublish":true`},
		{`"update":null`, `"update":{}`}, {`"resultRevision":null`, `"resultRevision":1`},
	} {
		m.state = strings.Replace(fixture, pair[0], pair[1], 1)
		for _, dry := range []bool{true, false} {
			if _, err := run(dry); err == nil || m.calls != 2 {
				t.Fatalf("unsafe preflight %s", pair[0])
			}
		}
	}
	m.state = fixture
	for _, part := range []string{s.SHA, "clean", "completed", "ready", pdfAssetID} {
		m.asset = strings.Replace(asset, part, "changed", 1)
		if _, err := run(true); err == nil || m.calls != 1 {
			t.Fatal("bad PDF accepted")
		}
	}
	m.asset = asset
	m.rejected = &Error{Code: "state_changed", Status: 412}
	if _, err := run(false); err != m.rejected || m.calls != 3 {
		t.Fatal("stale write repeated")
	}
	m.rejected = nil
	for _, pair := range [][2]string{{retryDocumentID, recordingID}, {newHistoryJob, failedHistoryJob}, {newHistoryJob, "bad"}, {"queued", "failed"}, {"queued", "review_ready"}, {`"version":1`, `"version":2`}, {`"errorCode"`, `"resultRevision":1,"errorCode"`}} {
		m.response = strings.Replace(reply, pair[0], pair[1], 1)
		if _, err := run(false); !errors.Is(err, ErrInvalidResponse) || m.calls != 3 {
			t.Fatal("incorrect acknowledgement")
		}
	}
	m.issue.Version++
	if _, err := run(false); err == nil || m.calls != 0 {
		t.Fatal("stale publication")
	}
	s.Number = 1739
	if _, err := run(false); err == nil || m.calls != 0 {
		t.Fatal("current issue")
	}
}

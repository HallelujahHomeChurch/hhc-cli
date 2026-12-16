package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const originalLayout = "00000000-0000-4000-8000-000000000055"

type importRetryMock struct {
	bulletinMock
	state, receipt, match string
	reject                bool
}

func (m *importRetryMock) RequireScopes(scopes ...string) error {
	if !slices.Equal(scopes, []string{bulletinRead, bulletinWrite, bulletinPublish}) {
		m.t.Fatal("missing scopes")
	}
	return nil
}
func (m *importRetryMock) request(_ context.Context, stage, method, path, scope string, raw []byte, h http.Header, out any, codes ...int) error {
	m.calls++
	base := bulletinPath + "/" + recordingID
	online := base + "/online/general/zh-Hant"
	switch m.calls {
	case 1:
		if path != base+"/assets/"+pdfAssetID || method != "GET" || scope != bulletinRead {
			m.t.Fatal("wrong source")
		}
		return json.Unmarshal([]byte(fmt.Sprintf(`{"id":%q,"uploadStatus":"completed","scanStatus":"clean","processingStatus":"ready","checksumSha256":%q}`, pdfAssetID, strings.Repeat("a", 64))), out)
	case 2:
		if path != online || method != "GET" || scope != bulletinRead {
			m.t.Fatal("wrong preflight")
		}
		return json.Unmarshal([]byte(m.state), out)
	case 3:
		if path != online+"/history-imports" || method != "POST" || scope != bulletinWrite || h.Get("If-Match") != m.match || !slices.Equal(codes, []int{200}) || !strings.Contains(string(raw), `"dryRun":false`) {
			m.t.Fatal("wrong replay")
		}
		return json.Unmarshal([]byte(m.receipt), out)
	case 4:
		if path != online+"/revisions/1/restore" || method != "POST" || scope != bulletinPublish || h.Get("If-Match") != `"2"` || string(raw) != `{"canonicalVersion":4}` || !slices.Equal(codes, []int{200}) {
			m.t.Fatal("wrong restore")
		}
		if m.reject {
			return &Error{Code: "state_changed", Status: 412}
		}
		return json.Unmarshal([]byte(fmt.Sprintf(`{"documentId":%q,"version":3,"revision":2,"layoutJobId":"00000000-0000-4000-8000-000000000056"}`, retryDocumentID)), out)
	}
	m.t.Fatal("unexpected retry")
	return nil
}

func TestRetryReceiptBoundImport(t *testing.T) {
	for _, fromFailed := range []bool{false, true} {
		m := &importRetryMock{bulletinMock: bulletinMock{t: t}, match: `"0"`}
		m.issue = Bulletin{ID: recordingID, Number: 1500, Date: "2022-02-20", Version: 4, Status: "published", Versions: []bulletinEdition{{Series: "general", Locale: "zh-Hant", Asset: pdfAssetID, Status: "published"}}}
		in := ImportLayoutRetry{DocumentID: retryDocumentID, LayoutJobID: originalLayout, HistoryPlanHash: strings.Repeat("d", 64), DryRun: true}
		raw := importFixture()
		if fromFailed {
			raw = `{"historyFailedJobId":"` + failedHistoryJob + `",` + raw[1:]
			m.match = `"1"`
		}
		draft, err := ParseHistoryImport([]byte(raw), false, in.HistoryPlanHash)
		if err != nil {
			t.Fatal(err)
		}
		fixture := fmt.Sprintf(`{"issueId":%q,"documentId":%q,"series":"general","contentLocale":"zh-Hant","version":2,"canonicalVersion":4,
 "canonicalMetadata":{"issueNumber":1500,"date":"2022-02-20"},"pdfStatus":"published","draftStatus":"reviewRequired",
 "baseRevision":1,"local":{"revision":1,"document":{"issueId":%q,"series":"general","contentLocale":"zh-Hant","sourceAssetChecksum":%q,"text":"private"}},
 "incomingRevision":null,"publishedRevision":null,"metadataSyncPending":false,"confirmed":false,"automation":{"autoPublish":false,"update":null},
 "extraction":null,"layout":{"id":%q,"status":"failed","attempts":3,"errorCode":"attempt_limit","resultRevision":null}}`, recordingID, retryDocumentID, recordingID, draft.source.SHA, originalLayout)
		var old retryState
		if json.Unmarshal([]byte(fixture), &old) != nil || old.eligible(recordingID, draft.source, 4) {
			t.Fatal("extraction-only path widened")
		}
		receipt := fmt.Sprintf(`{"dryRun":false,"replay":true,"planHash":%q,"documentId":%q,"layoutJobId":%q,"version":2,"revision":1}`, in.HistoryPlanHash, retryDocumentID, originalLayout)
		m.receipt, m.state = receipt, fixture
		run := func(ok bool, want int) importLayoutReceipt {
			m.calls = 0
			out, err := retryImportedLayout(t.Context(), m, recordingID, draft, in)
			if (err == nil) != ok || m.calls != want {
				t.Fatal("unexpected result", err, m.calls, want)
			}
			if !ok {
				return importLayoutReceipt{}
			}
			b, _ := json.Marshal(out)
			if strings.Contains(string(b), "private") || !strings.Contains(string(b), "planHash") {
				t.Fatal("wrong projection")
			}
			return out.(importLayoutReceipt)
		}
		preview := run(true, 2)
		if !preview.DryRun || preview.Revision != 1 || preview.LayoutJobID != "" || !planDigest.MatchString(preview.PlanHash) {
			t.Fatal("bad preview")
		}
		in.DryRun, in.PlanHash = false, in.HistoryPlanHash
		run(false, 2)
		in.PlanHash = preview.PlanHash
		for _, p := range [][2]string{{"failed", "queued"}, {originalLayout, recordingID}, {retryDocumentID, recordingID}, {"attempt_limit", "other"}, {`"attempts":3`, `"attempts":2`}, {`"extraction":null`, `"extraction":{"status":"review_ready","resultRevision":1}`}, {`"version":2`, `"version":3`}, {`"publishedRevision":null`, `"publishedRevision":1`}, {`"confirmed":false`, `"confirmed":true`}, {`"autoPublish":false`, `"autoPublish":true`}, {draft.source.SHA, in.HistoryPlanHash}} {
			m.state = strings.Replace(fixture, p[0], p[1], 1)
			run(false, 2)
		}
		m.state = fixture
		for _, p := range [][2]string{{"true", "false"}, {originalLayout, recordingID}, {retryDocumentID, recordingID}, {in.HistoryPlanHash, in.PlanHash}} {
			m.receipt = strings.Replace(receipt, p[0], p[1], 1)
			run(false, 3)
		}
		m.receipt = receipt
		m.reject = true
		run(false, 4)
		m.reject = false
		result := run(true, 4)
		if result.DryRun || result.Revision != 2 || result.Version != 3 || result.FailedLayoutJobID != originalLayout || result.LayoutJobID == originalLayout {
			t.Fatal("bad restore")
		}
	}
}

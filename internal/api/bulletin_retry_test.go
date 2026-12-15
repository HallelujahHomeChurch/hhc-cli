package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

const retryDocumentID = "00000000-0000-4000-8000-000000000051"

type retryMock struct {
	bulletinMock
	state  string
	reject bool
}

func (m *retryMock) request(_ context.Context, stage, method, path, scope string, body []byte, h http.Header, out any, status ...int) error {
	m.calls++
	base := bulletinPath + "/" + recordingID + "/online/general/zh-Hant"
	if m.calls == 1 {
		if method != "GET" || path != base || scope != bulletinRead || len(body) != 0 {
			m.t.Fatal("unexpected preflight")
		}
		return json.Unmarshal([]byte(m.state), out)
	}
	if m.calls != 2 || method != "POST" || path != base+"/revisions/1/restore" || scope != bulletinPublish || h.Get("If-Match") != `"2"` || string(body) != `{"canonicalVersion":4}` || len(status) != 1 || status[0] != 200 {
		m.t.Fatal("unexpected restore")
	}
	if m.reject {
		return &Error{Code: "state_changed", Status: 412}
	}
	return json.Unmarshal([]byte(fmt.Sprintf(`{"documentId":%q,"version":3,"revision":2,"layoutJobId":"00000000-0000-4000-8000-000000000052"}`, retryDocumentID)), out)
}
func TestRetryOnlyOriginalFailedLayout(t *testing.T) {
	s := BulletinSource{1730, "2025-01-05", strings.Repeat("a", 64)}
	fixture := fmt.Sprintf(`{"issueId":%q,"documentId":%q,"series":"general","contentLocale":"zh-Hant","version":2,"canonicalVersion":4,
 "canonicalMetadata":{"issueNumber":1730,"date":"2025-01-05"},"pdfStatus":"published","draftStatus":"reviewRequired",
 "baseRevision":1,"local":{"revision":1,"document":{"issueId":%q,"series":"general","contentLocale":"zh-Hant","sourceAssetChecksum":%q,"text":"private"}},
 "incomingRevision":null,"publishedRevision":null,"metadataSyncPending":false,"confirmed":false,"automation":{"autoPublish":false,"update":null},
 "extraction":{"status":"review_ready","resultRevision":1},"layout":{"status":"failed","resultRevision":null}}`, recordingID, retryDocumentID, recordingID, s.SHA)
	m := &retryMock{bulletinMock: bulletinMock{t: t}, state: fixture}
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"id":%q,"issueNumber":1730,"issueDate":"2025-01-05","version":4,"status":"published","versions":[{"series":"general","locale":"zh-Hant","pdfAssetId":%q,"status":"published"}]}`, recordingID, pdfAssetID)), &m.issue); err != nil {
		t.Fatal(err)
	}
	run := func(dry bool) (any, error) {
		m.calls = 0
		return retryBulletinLayout(context.Background(), m, recordingID, pdfAssetID, s, 4, dry)
	}
	for _, dry := range []bool{true, false} {
		got, err := run(dry)
		if err != nil {
			t.Fatal(err)
		}
		r := got.(layoutRetry)
		if r.DryRun != dry || dry && (m.calls != 1 || r.Revision != 1 || r.LayoutJobID != "") || !dry && (m.calls != 2 || r.Revision != 2 || r.LayoutJobID == "") {
			t.Fatalf("unexpected result %+v", r)
		}
	}
	m.reject = true
	if _, err := run(false); err == nil || m.calls != 2 {
		t.Fatal("stale write repeated or ignored")
	}
	m.reject = false
	for _, pair := range [][2]string{
		{"zh-Hant", "zh-Hans"}, {s.SHA, strings.Repeat("f", 64)}, {"1730", "1729"}, {"2025-01-05", "2025-01-04"},
		{`"version":2`, `"version":3`}, {`"canonicalVersion":4`, `"canonicalVersion":3`}, {`"baseRevision":1`, `"baseRevision":2`},
		{`"revision":1`, `"revision":2`}, {`"resultRevision":1`, `"resultRevision":2`}, {"review_ready", "parsing"}, {"failed", "queued"},
		{`"incomingRevision":null`, `"incomingRevision":2`}, {`"publishedRevision":null`, `"publishedRevision":1`},
		{`"metadataSyncPending":false`, `"metadataSyncPending":true`}, {`"confirmed":false`, `"confirmed":true`}, {`"autoPublish":false`, `"autoPublish":true`},
	} {
		m.state = strings.Replace(fixture, pair[0], pair[1], 1)
		if _, err := run(false); err == nil || m.calls != 1 {
			t.Fatalf("unsafe retry for %s", pair[0])
		}
	}
	m.state = fixture
	if _, err := retryBulletinLayout(context.Background(), m, recordingID, strings.Repeat("b", 32), s, 4, false); err == nil || m.calls != 1 {
		t.Fatal("asset mismatch")
	}
	s.Number = 1739
	if _, err := run(false); err == nil || m.calls != 0 {
		t.Fatal("accepted recent issue")
	}
}

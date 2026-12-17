package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestReadingStatusOmitsContent(t *testing.T) {
	var state readingState
	err := json.Unmarshal([]byte(`{"baseRevision":1,"extraction":{"id":"00000000-0000-4000-8000-000000000061"},"local":{"revision":2,"document":{"text":"private"},"reviewIssues":[{"message":"private"}]},"incomingRevision":4,"publishedRevision":1,"layout":{"id":"private","status":"ready","errorCode":"private"}}`), &state)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(state)
	if err != nil || strings.Contains(string(b), "private") || !strings.Contains(string(b), failedHistoryJob) || !strings.Contains(string(b), `"baseRevision":1`) || !strings.Contains(string(b), `"reviewCount":1`) || !strings.Contains(string(b), `"incomingRevision":4`) {
		t.Fatal("incorrect reading status")
	}
}

type historyMock struct{ bulletinMock }

func (m *historyMock) request(_ context.Context, stage, method, path, scope string, body []byte, h http.Header, out any, status ...int) error {
	m.calls++
	var data struct {
		Version int64 `json:"canonicalVersion"`
		Source  struct {
			BulletinSource
			Asset string `json:"assetId"`
		} `json:"historySource"`
	}
	if method != "POST" || !strings.HasSuffix(path, "/online/general/zh-Hant/extractions") || scope != bulletinWrite || h.Get("If-Match") != `"0"` || status[0] != 202 || json.Unmarshal(body, &data) != nil || data.Version != 4 || data.Source.Number != 1730 || data.Source.Asset != strings.Repeat("b", 32) || data.Source.SHA != strings.Repeat("a", 64) || strings.Contains(string(body), "autoPublish") || strings.Contains(string(body), "notifySubscribers") {
		m.t.Fatal("unexpected request")
	}
	return json.Unmarshal([]byte(`{"documentId":"00000000-0000-4000-8000-000000000041","version":1,"job":{"status":"queued"}}`), out)
}
func TestExtractHistoryOnlyFromPinnedPublication(t *testing.T) {
	s := BulletinSource{1730, "2025-01-05", strings.Repeat("a", 64)}
	asset := strings.Repeat("b", 32)
	m := &historyMock{bulletinMock{t: t}}
	if err := json.Unmarshal([]byte(`{"id":"00000000-0000-4000-8000-000000000041","issueNumber":1730,"issueDate":"2025-01-05","version":4,"status":"published","versions":[{"series":"general","locale":"zh-Hant","pdfAssetId":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","status":"published"}]}`), &m.issue); err != nil {
		t.Fatal(err)
	}
	if _, err := extractHistory(context.Background(), m, recordingID, asset, s, 3); err == nil || m.calls != 0 {
		t.Fatal("stale version")
	}
	if _, err := extractHistory(context.Background(), m, recordingID, asset, s, 4); err != nil || m.calls != 1 {
		t.Fatal("create", err)
	}
	s.Number = 1739
	if _, err := extractHistory(context.Background(), m, recordingID, asset, s, 4); err == nil || m.calls != 1 {
		t.Fatal("floor")
	}
}

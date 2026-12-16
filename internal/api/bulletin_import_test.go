package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

func importFixture() string {
	return fmt.Sprintf(`{"dryRun":true,"canonicalVersion":4,"historySource":{"issueNumber":1500,"issueDate":"2022-02-20","assetId":%q,"checksumSha256":%q},"pages":[{},{},{},{}],"components":[{"text":"private"},{},{},{},{},{}],"provenance":[{}]}`, pdfAssetID, strings.Repeat("a", 64))
}

func TestParseHistoryImport(t *testing.T) {
	raw := importFixture()
	for _, x := range []string{
		raw + "{}", raw + "\xff", strings.Repeat(" ", MaxHistoryDraftBytes) + raw,
		strings.Replace(raw, "true", "false", 1), strings.Replace(raw, "dryRun", "DryRun", 1),
		strings.Replace(raw, `"dryRun"`, `"dryRun":true,"dryRun"`, 1),
		strings.Replace(raw, `"dryRun"`, `"autoPublish":false,"dryRun"`, 1),
		strings.Replace(raw, `"dryRun"`, `"planHash":"secret","dryRun"`, 1),
		strings.Replace(raw, `"assetId"`, `"assetId":"x","assetId"`, 1),
		strings.Replace(raw, "1500", "1739", 1),
		strings.Replace(raw, `"dryRun"`, `"historyFailedJobId":null,"dryRun"`, 1),
	} {
		if _, err := ParseHistoryImport([]byte(x), true, ""); !errors.Is(err, auth.ErrInvalidAuthInput) {
			t.Fatal("unsafe draft")
		}
	}
	for _, test := range []struct {
		dry  bool
		plan string
	}{{false, ""}, {false, strings.Repeat("X", 64)}, {true, strings.Repeat("a", 64)}} {
		if _, err := ParseHistoryImport([]byte(raw), test.dry, test.plan); !errors.Is(err, auth.ErrInvalidAuthInput) {
			t.Fatal("unsafe mode")
		}
	}
}

type importMock struct {
	historyRetryMock
	plan, failed string
}

func (m *importMock) request(_ context.Context, stage, method, path, scope string, body []byte, h http.Header, out any, status ...int) error {
	m.calls++
	base := bulletinPath + "/" + recordingID
	if m.calls == 1 && path == base+"/assets/"+pdfAssetID && method == "GET" && scope == bulletinRead {
		return json.Unmarshal([]byte(m.asset), out)
	}
	match := `"0"`
	if m.failed != "" {
		match = `"1"`
	}
	expected := []int{200}
	if m.plan != "" {
		expected = append(expected, 202)
	}
	if m.calls != 2 || method != "POST" || scope != bulletinWrite || path != base+"/online/general/zh-Hant/history-imports" || h.Get("If-Match") != match || !reflect.DeepEqual(status, expected) {
		m.t.Fatal("unexpected request")
	}
	var req map[string]any
	if json.Unmarshal(body, &req) != nil || req["dryRun"] != (m.plan == "") || !strings.Contains(string(body), "private") || req["autoPublish"] != nil || req["notifySubscribers"] != nil {
		m.t.Fatal("unexpected import intent")
	}
	for key, want := range map[string]string{"planHash": m.plan, "historyFailedJobId": m.failed} {
		if want == "" && req[key] != nil || want != "" && req[key] != want {
			m.t.Fatal("wrong source binding")
		}
	}
	return json.Unmarshal([]byte(m.response), out)
}
func TestImportHistory(t *testing.T) {
	m := &importMock{}
	m.t = t
	m.issue = Bulletin{ID: recordingID, Number: 1500, Date: "2022-02-20", Version: 4, Status: "published", Versions: []bulletinEdition{{Series: "general", Locale: "zh-Hant", Asset: pdfAssetID, Status: "published"}}}
	sha := strings.Repeat("a", 64)
	m.asset = fmt.Sprintf(`{"id":%q,"uploadStatus":"completed","scanStatus":"clean","processingStatus":"ready","checksumSha256":%q}`, pdfAssetID, sha)
	digest := strings.Repeat("d", 64)
	run := func(want bool) {
		m.calls = 0
		raw := importFixture()
		if m.failed != "" {
			raw = `{"historyFailedJobId":"` + m.failed + `",` + raw[1:]
		}
		in, err := ParseHistoryImport([]byte(raw), m.plan == "", m.plan)
		if err != nil {
			t.Fatal(err)
		}
		result, err := importHistory(context.Background(), m, recordingID, in)
		if (err == nil) != want {
			t.Fatal("unexpected result", err)
		}
		b, _ := json.Marshal(result)
		if strings.Contains(string(b), "private") || !want && result != nil {
			t.Fatal("private data disclosed")
		}
	}
	m.response = fmt.Sprintf(`{"dryRun":true,"replay":false,"planHash":%q,"text":"private"}`, digest)
	run(true)
	m.issue.Version++
	run(false)
	if m.calls != 0 {
		t.Fatal("stale source submitted")
	}
	m.issue.Version--
	m.failed = failedHistoryJob
	m.response = fmt.Sprintf(`{"dryRun":true,"replay":false,"documentId":%q,"planHash":%q}`, retryDocumentID, digest)
	run(true)
	m.plan = digest
	run(false)
	m.response = fmt.Sprintf(`{"dryRun":false,"replay":false,"planHash":%q,"documentId":%q,"version":2,"revision":1,"layoutJobId":%q,"text":"private"}`, digest, retryDocumentID, newHistoryJob)
	run(true)
	m.response = strings.Replace(m.response, `"replay":false`, `"replay":true`, 1)
	run(true)
	m.response = strings.Replace(m.response, digest, sha, 1)
	run(false)
}

func TestHistoryImportHTTPStatuses(t *testing.T) {
	for _, tc := range []struct {
		code    int
		allowed []int
		ok      bool
	}{
		{202, []int{200, 202}, true}, {200, []int{200, 202}, true},
		{201, []int{200, 202}, false}, {202, nil, false}, {200, nil, true},
		{200, []int{202}, false}, {202, []int{202}, true},
	} {
		resp := &http.Response{StatusCode: tc.code, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"data":{"dryRun":false,"replay":false}}`))}
		var receipt historyImportReceipt
		err := decodeResponse(resp, &receipt, tc.allowed...)
		if (err == nil) != tc.ok || (tc.ok && receipt.DryRun == nil) {
			t.Errorf("HTTP %d allowed %v: %v", tc.code, tc.allowed, err)
		}
	}
}

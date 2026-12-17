package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/auth"
)

func extractorFixture() string {
	return fmt.Sprintf(`{"historyExtractorDraft":{"documentId":%q,"version":3,"baseRevision":1,"localRevision":2,"extractionJobId":%q,"layoutJobId":%q},`, retryDocumentID, failedHistoryJob, originalLayout) + importFixture()[1:]
}

func TestExtractorDraftConditions(t *testing.T) {
	raw := extractorFixture()
	for _, change := range [][2]string{
		{"historyExtractorDraft", "HistoryExtractorDraft"},
		{`"documentId"`, `"documentId":null,"documentId"`},
		{`"documentId"`, `"localVersion":2,"documentId"`},
		{`"version":3`, `"version":1`},
		{`"version":3`, `"version":9223372036854775807`},
		{`"localRevision":2`, `"localRevision":9223372036854775807`},
		{`"version":3`, `"version":"3"`},
		{`"baseRevision":1`, `"baseRevision":2`},
		{`"localRevision":2`, `"localRevision":1`},
		{`"layoutJobId"`, `"layoutJobID"`},
		{originalLayout, failedHistoryJob}, {failedHistoryJob, "x"}, {retryDocumentID, "00000000-0000-0000-0000-000000000000"},
		{`"dryRun"`, `"historyFailedJobId":"` + failedHistoryJob + `","dryRun"`},
		{`"dryRun"`, `"historyExtractorDraft":null,"dryRun"`},
	} {
		if _, err := ParseHistoryImport([]byte(strings.Replace(raw, change[0], change[1], 1)), true, ""); !errors.Is(err, auth.ErrInvalidAuthInput) {
			t.Errorf("accepted invalid condition %q", change[0])
		}
	}
	for _, bad := range []string{"null", "{}", "[]"} {
		if _, err := ParseHistoryImport([]byte(`{"historyExtractorDraft":`+bad+","+importFixture()[1:]), true, ""); !errors.Is(err, auth.ErrInvalidAuthInput) {
			t.Error("empty condition")
		}
	}
}

// The test service token can only have recording scopes. Check the human
// bulletin scope before exercising the real client against the TLS fixture.
type extractorTransport struct{ *Client }

func (c extractorTransport) request(ctx context.Context, stage, method, path, scope string, body []byte, h http.Header, out any, codes ...int) error {
	if scope != bulletinWrite {
		return auth.ErrPermissionDenied
	}
	return c.Client.request(ctx, stage, method, path, "cms:recordings:read", body, h, out, codes...)
}

func TestExtractorImportWireAndReceipt(t *testing.T) {
	digest := strings.Repeat("d", 64)
	preview := fmt.Sprintf(`{"dryRun":true,"replay":false,"planHash":%q,"documentId":%q,"version":3,"revision":2}`, digest, retryDocumentID)
	saved := fmt.Sprintf(`{"dryRun":false,"replay":false,"planHash":%q,"documentId":%q,"version":4,"revision":3,"layoutJobId":%q}`, digest, retryDocumentID, newHistoryJob)
	for _, tc := range []struct {
		name     string
		dry      bool
		status   int
		response string
		ok       bool
	}{
		{"preview", true, 200, preview, true}, {"saved", false, 202, saved, true},
		{"receipt", false, 200, strings.Replace(saved, `"replay":false`, `"replay":true`, 1), true},
		{"preview-job", true, 200, `{"layoutJobId":"` + newHistoryJob + `",` + preview[1:], false},
		{"preview-version", true, 200, strings.Replace(preview, `"version":3`, `"version":4`, 1), false},
		{"preview-revision", true, 200, strings.Replace(preview, `"revision":2`, `"revision":1`, 1), false},
		{"preview-doc", true, 200, strings.Replace(preview, retryDocumentID, recordingID, 1), false},
		{"saved-version", false, 202, strings.Replace(saved, `"version":4`, `"version":3`, 1), false},
		{"saved-revision", false, 202, strings.Replace(saved, `"revision":3`, `"revision":2`, 1), false},
		{"saved-doc", false, 202, strings.Replace(saved, retryDocumentID, recordingID, 1), false},
		{"old-layout", false, 202, strings.Replace(saved, newHistoryJob, originalLayout, 1), false},
		{"wrong-plan", false, 202, strings.Replace(saved, digest, strings.Repeat("a", 64), 1), false},
		{"unauthorized", false, 401, "{}", false}, {"conflict", false, 412, "{}", false}, {"unavailable", false, 503, "{}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := digest
			if tc.dry {
				plan = ""
			}
			in, err := ParseHistoryImport([]byte(extractorFixture()), tc.dry, plan)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			c, grants := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Method != "POST" || r.URL.Path != bulletinPath+"/"+recordingID+"/online/general/zh-Hant/history-imports" || r.Header.Get("If-Match") != `"3"` {
					t.Error("wrong conditional request")
				}
				var req struct {
					CanonicalVersion              int
					HistoryExtractorDraft         extractorDraft
					Pages, Components, Provenance []json.RawMessage
					PlanHash                      string
					DryRun                        bool
				}
				body, e := io.ReadAll(r.Body)
				if e != nil || json.Unmarshal(body, &req) != nil || req.CanonicalVersion != 4 || req.HistoryExtractorDraft != *in.extractor || len(req.Pages) != 4 || len(req.Components) != 6 || len(req.Provenance) != 1 || req.PlanHash != plan || req.DryRun != tc.dry {
					t.Error("missing bindings")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				fmt.Fprintf(w, `{"data":%s}`, tc.response)
			}, false)
			_, err = submitHistoryImport(t.Context(), extractorTransport{c}, recordingID, in, false)
			if (err == nil) != tc.ok || calls != 1 || *grants != 1 {
				t.Fatalf("unexpected submission %v calls=%d grants=%d", err, calls, *grants)
			}
			if !tc.dry {
				retry := ImportLayoutRetry{DocumentID: retryDocumentID, LayoutJobID: originalLayout, HistoryPlanHash: plan, DryRun: true}
				if _, err = retryImportedLayout(t.Context(), c, recordingID, in, retry); !errors.Is(err, auth.ErrInvalidAuthInput) || calls != 1 {
					t.Fatal("accepted as initial import retry")
				}
			}
		})
	}
}

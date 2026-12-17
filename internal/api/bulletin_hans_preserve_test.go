package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type preserveMock struct {
	*hansMock
	change      func(int, string, map[string]any)
	badWorkflow bool
}

func preservedFixture(t *testing.T) (*preserveMock, HansOriginal, []byte) {
	m, in, data := newHansMock(t)
	in.PreserveHistoricalReading = true
	m.issue.Versions[0].Title = "Original"
	m.issue.Versions = append(m.issue.Versions, bulletinEdition{Title: "Title", Subtitle: "Sub", Series: "general", Locale: "zh-Hans", Status: "draft", Revision: 2})
	return &preserveMock{hansMock: m}, in, data
}
func (m *preserveMock) request(ctx context.Context, stage, method, path, scope string, raw []byte, h http.Header, out any, status ...int) error {
	var req map[string]any
	if method == "POST" {
		if json.Unmarshal(raw, &req) != nil || req["series"] != "general" || req["locale"] != "zh-Hans" {
			m.t.Fatal("edition")
		}
		if stage == "bulletin_session" {
			if _, ok := req["preserveHistoricalReading"]; ok {
				m.t.Fatal("unexpected session intent")
			}
		} else if req["preserveHistoricalReading"] != true || req["notifySubscribers"] != false || h.Get("If-Match") != fmt.Sprintf(`"%d"`, m.issue.Version) || req["historySource"] != nil || req["onlineVersion"] != nil {
			m.t.Fatal("write intent")
		}
	}
	v := &m.issue.Versions[1]
	switch stage {
	case "bulletin_complete":
		if scope != bulletinWrite || req["title"] != v.Title || req["subtitle"] != v.Subtitle || req["autoPublish"] != false || req["checksumSha256"] != m.sha || h.Get("Idempotency-Key") == "" {
			m.t.Fatal("upload input")
		}
		m.writes++
		m.issue.Version++
		v.Revision++
		m.issue.Status = "draft"
		v.Asset = hansID
		v.FileName = "1730-zh-Hans.pdf"
		*out.(*Bulletin) = m.issue
		return nil
	case "bulletin_publish":
		if scope != bulletinPublish || len(req) != 4 {
			m.t.Fatal("publication intent")
		}
		m.writes++
		m.issue.Version++
		v.Revision++
		m.issue.Status = "published"
		v.Status = "published"
		ver := m.issue.Version
		if m.badWorkflow {
			ver++
		}
		return json.Unmarshal([]byte(fmt.Sprintf(`{"id":%q,"status":"waiting_asset_scan","aggregateVersion":%d}`, newHistoryJob, ver)), out)
	case "bulletin_reading":
		m.reads++
		if method != "GET" || scope != bulletinRead {
			m.t.Fatal("read")
		}
		doc := newHistoryJob
		if strings.HasSuffix(path, "zh-Hant") {
			v = &m.issue.Versions[0]
			doc = retryDocumentID
		}
		meta := publicationMetadata{v.Title, v.Subtitle, m.issue.Date, m.issue.Number}
		content := strings.Repeat("a", 64)
		state := map[string]any{
			"canonicalVersion": m.issue.Version, "issueId": recordingID, "series": "general", "contentLocale": v.Locale, "pdfStatus": v.Status,
			"canonicalMetadata": meta, "publishedMetadata": meta, "draftStatus": "published", "metadataSyncPending": false, "confirmed": false,
			"documentId": doc, "version": 7, "publishedRevision": 3,
			"local": map[string]any{"revision": 3, "document": map[string]any{"issueId": recordingID, "series": "general", "contentLocale": v.Locale, "pages": []struct{}{{}}, "layoutManifest": map[string]any{"contentHash": content, "layoutValidationHash": strings.Repeat("b", 64)}}},
		}
		if v.Locale == "zh-Hans" {
			state["conversion"] = map[string]string{"status": "review_ready"}
			state["derivation"] = map[string]any{"stale": false, "sourceDocumentId": retryDocumentID, "sourceRevision": 3, "sourceContentHash": content}
		}
		if m.change != nil {
			m.change(m.reads, v.Locale, state)
		}
		data, _ := json.Marshal(state)
		return json.Unmarshal(data, out)
	default:
		return m.hansMock.request(ctx, stage, method, path, scope, raw, h, out, status...)
	}
}

func TestPreserveHistoricalReading(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "PUT" || r.Header.Get("Authorization") != "" {
			t.Error("unsafe transfer")
		}
		w.WriteHeader(201)
	}))
	defer server.Close()
	old := http.DefaultTransport
	u, _ := url.Parse(server.URL)
	http.DefaultTransport = reroute{server.Client().Transport, u}
	defer func() { http.DefaultTransport = old }()
	m, in, data := preservedFixture(t)
	upload := func(dry bool) (hansResult, error) { return uploadHans(t.Context(), m, in, data, "Title", "Sub", dry) }
	if r, e := upload(true); e != nil || !r.DryRun || m.writes != 0 || r.Reading == nil {
		t.Fatal("preview", e)
	}
	r, e := upload(false)
	if e != nil || !r.Preserve || m.writes != 2 || m.reads != 8 || r.Issue.Version != 5 || r.Asset != hansID || r.Reading.Hans.Confirmed {
		t.Fatal("attach", e)
	}
	in.Version = r.Issue.Version
	if _, e = upload(false); e == nil || m.writes != 2 {
		t.Fatal("replacement")
	}
	pub := func(dry bool) (hansResult, error) { return publishHans(t.Context(), m, in, hansID, dry) }
	if q, e := pub(true); e != nil || !q.DryRun || m.writes != 2 || *q.Reading != *r.Reading {
		t.Fatal("publish preview", e)
	}
	q, e := pub(false)
	if e != nil || q.Notify || m.writes != 3 || m.reads != 14 || q.Issue.Version != 6 || *q.Reading != *r.Reading || q.Issue.Status != "published" {
		t.Fatal("publish", e)
	}
	j, _ := json.Marshal(q)
	if strings.Contains(string(j), "Original") || strings.Contains(string(j), "Title") || strings.Contains(string(j), "Sub\"") {
		t.Fatal("leaked metadata")
	}
	for _, tc := range []struct{ at, writes int }{{3, 1}, {5, 2}, {9, 3}} {
		m, in, data = preservedFixture(t)
		m.change = func(i int, _ string, s map[string]any) {
			if i == tc.at {
				s["version"] = 8
			}
		}
		_, err := upload(false)
		if err == nil {
			in.Version++
			_, err = pub(false)
		}
		if err == nil || m.writes != tc.writes {
			t.Fatal("stale", tc.at, m.writes)
		}
	}
}

func TestPreserveHistoricalReadingGuards(t *testing.T) {
	for k, v := range map[string]any{"canonicalVersion": 3, "issueId": newHistoryJob, "series": "children", "contentLocale": "en", "pdfStatus": "unpublished", "draftStatus": "ready", "publishedRevision": 2, "publishedMetadata": nil, "confirmed": nil, "metadataSyncPending": true, "incomingRevision": 2, "conversion": nil, "derivation": nil, "layout": map[string]string{"status": "queued"}, "documentId": retryDocumentID, "local": nil} {
		t.Run(k, func(t *testing.T) {
			m, in, data := preservedFixture(t)
			m.change = func(_ int, l string, s map[string]any) {
				if l == "zh-Hans" {
					s[k] = v
				}
			}
			if _, e := uploadHans(t.Context(), m, in, data, "Title", "Sub", false); e == nil || m.writes != 0 {
				t.Fatal("unsafe read")
			}
		})
	}
	for _, key := range []string{"flag", "title", "subtitle", "series", "file", "asset", "revision", "number"} {
		m, in, data := preservedFixture(t)
		v := &m.issue.Versions[1]
		switch key {
		case "flag":
			in.PreserveHistoricalReading = false
		case "title":
			v.Title += " "
		case "subtitle":
			v.Subtitle = ""
		case "series":
			v.Series = "children"
		case "file":
			v.FileName = "old.pdf"
		case "asset":
			v.Asset = hansID
		case "revision":
			v.Revision = 0
		case "number":
			in.Number = 1739
			m.issue.Number = 1739
		}
		if _, e := uploadHans(t.Context(), m, in, data, "Title", "Sub", false); e == nil || m.writes != 0 {
			t.Fatal(key)
		}
	}
}

func TestHansWritesNotReplayed(t *testing.T) {
	for _, stage := range []string{"bulletin_session", "bulletin_complete", "bulletin_publish"} {
		t.Run(stage, func(t *testing.T) {
			count := 0
			c, grants := apiFixture(t, func(w http.ResponseWriter, r *http.Request) { count++; w.WriteHeader(401) }, false)
			e := c.request(t.Context(), stage, "POST", bulletinPath, "cms:recordings:read", []byte("{}"), nil, nil)
			if e == nil || count != 1 || *grants != 1 {
				t.Fatal("write replay")
			}
		})
	}
}

func TestPreservePublicationChecks(t *testing.T) {
	for _, fault := range []string{"scan", "workflow", "hash", "confirmed", "stale", "metadata", "revision"} {
		t.Run(fault, func(t *testing.T) {
			m, in, _ := preservedFixture(t)
			m.issue.Status = "draft"
			m.issue.Versions[1].Asset = hansID
			m.issue.Versions[1].Revision = 3
			m.issue.Versions[1].FileName = "1730-zh-Hans.pdf"
			if fault == "scan" {
				m.scan = "pending"
			}
			if fault == "workflow" {
				m.badWorkflow = true
			}
			m.change = func(i int, l string, s map[string]any) {
				if l != "zh-Hans" {
					return
				}
				if fault == "stale" {
					s["derivation"].(map[string]any)["stale"] = true
				}
				if i == 4 {
					switch fault {
					case "hash":
						s["local"].(map[string]any)["document"].(map[string]any)["layoutManifest"].(map[string]any)["contentHash"] = strings.Repeat("c", 64)
					case "confirmed":
						s["confirmed"] = true
					case "metadata":
						s["publishedMetadata"] = nil
					case "revision":
						s["publishedRevision"] = 4
					}
				}
			}
			want := 1
			if fault == "scan" || fault == "stale" {
				want = 0
			}
			if _, err := publishHans(t.Context(), m, in, hansID, false); err == nil || m.writes != want {
				t.Fatal("unexpected response", m.writes)
			}
		})
	}
}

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

type releaseMock struct {
	bulletinMock
	scopes []string
	read   string
	path   string
	body   string
	result string
}

func (m *releaseMock) RequireScopes(s ...string) error {
	if !slices.Equal(m.scopes, s) {
		m.t.Fatal("missing required scopes")
	}
	return nil
}
func (m *releaseMock) request(_ context.Context, stage, method, path, scope string, raw []byte, header http.Header, out any, status ...int) error {
	m.calls++
	path = strings.TrimPrefix(path, bulletinPath+"/"+recordingID+"/online/general/")
	if method == "GET" {
		if stage != "bulletin_reading" || scope != bulletinRead || path != strings.TrimSuffix(m.path, "/confirm") || m.calls != 1 {
			m.t.Fatal("unexpected preflight")
		}
		return json.Unmarshal([]byte(m.read), out)
	}
	if method != "POST" || path != m.path || scope != m.scopes[1] || header.Get("If-Match") != `"7"` || !slices.Equal(status, []int{200}) || string(raw) != m.body {
		m.t.Fatal("unexpected write")
	}
	return json.Unmarshal([]byte(m.result), out)
}

func TestConfirmHistoryEvidence(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for _, locale := range []string{"zh-Hant", "zh-Hans"} {
		input := HistoryConfirmation{locale, 7, 3, 2, hash, 4}
		m := &releaseMock{bulletinMock: bulletinMock{t: t}, scopes: []string{bulletinRead, bulletinWrite}, path: locale + "/confirm",
			body:   fmt.Sprintf(`{"canonicalVersion":3,"revision":2,"layoutValidationHash":"%s","pageCount":4,"acceptedIssues":[]}`, hash),
			result: fmt.Sprintf(`{"documentId":"%s","version":8,"revision":2}`, recordingID)}
		read := fmt.Sprintf(`{"issueId":"%[1]s","documentId":"%[1]s","series":"general","contentLocale":"%[2]s","canonicalMetadata":{"issueNumber":1500},"canonicalVersion":3,"version":7,"local":{"revision":2,"reviewIssues":[],"document":{"issueId":"%[1]s","series":"general","contentLocale":"%[2]s","layoutManifest":{"layoutValidationHash":"%[3]s"},"pages":[{"text":"private"},{},{},{}]}}}`, recordingID, locale, hash)
		var state readingState
		if err := json.Unmarshal([]byte(read), &state); err != nil {
			t.Fatal(err)
		}
		status, err := json.Marshal(state)
		if err != nil || strings.Contains(string(status), "private") || !strings.Contains(string(status), hash) || !strings.Contains(string(status), `"pageCount":4`) {
			t.Fatal("bad proof summary")
		}
		for _, change := range [][2]string{{"1500", "1739"}, {`"version":7`, `"version":8`}, {`"canonicalVersion":3`, `"canonicalVersion":4`}, {`"revision":2`, `"revision":1`}, {hash, strings.Repeat("b", 64)}, {"{},{},{}", "{},{}"}, {"[]", "[{}]"}, {"[]", "null"}, {`"version":7`, `"version":7,"incomingRevision":4`}} {
			m.read = strings.Replace(read, change[0], change[1], 1)
			m.calls = 0
			if _, err := confirmHistory(t.Context(), m, recordingID, input); err == nil || m.calls != 1 {
				t.Fatal("unsafe preflight", change)
			}
		}
		m.read = read
		m.calls = 0
		if _, err := confirmHistory(t.Context(), m, recordingID, input); err != nil || m.calls != 2 {
			t.Fatal(err)
		}
		m.calls = 0
		m.result = strings.Replace(m.result, `"version":8`, `"version":7`, 1)
		if _, err := confirmHistory(t.Context(), m, recordingID, input); err != ErrInvalidResponse {
			t.Fatal("wrong receipt")
		}
	}
}

func TestReleaseHistoryPlanBinding(t *testing.T) {
	sha, plan := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for _, action := range []string{"convert", "publish", "withdraw"} {
		for _, dry := range []bool{true, false} {
			target := int64(5)
			if action == "convert" {
				target = 0
			}
			in := HistoryRelease{Action: action, Version: 7, CanonicalVersion: 3, TargetVersion: target, SourceChecksum: sha, DryRun: dry}
			extra := ""
			if !dry {
				in.PlanHash = plan
				extra = `,"planHash":"` + plan + `"`
			}
			m := &releaseMock{bulletinMock: bulletinMock{t: t}, scopes: []string{bulletinWrite, bulletinPublish}, path: "zh-Hant/history-releases",
				body:   fmt.Sprintf(`{"action":"%s","canonicalVersion":3,"targetVersion":%d,"sourceChecksum":"%s","dryRun":%t%s}`, action, target, sha, dry, extra),
				result: fmt.Sprintf(`{"action":"%s","dryRun":%t,"planHash":"%s","sourceRevision":2,"targetRevision":%d}`, action, dry, plan, target)}
			if _, err := releaseHistory(t.Context(), m, recordingID, in); err != nil || m.calls != 1 {
				t.Fatal(err)
			}
			good := m.result
			for _, bad := range []string{strings.Replace(good, action, "other", 1), strings.Replace(good, fmt.Sprint(dry), fmt.Sprint(!dry), 1), strings.Replace(good, "targetRevision", "other", 1), strings.Replace(good, plan, "bad", 1)} {
				m.result = bad
				if _, err := releaseHistory(t.Context(), m, recordingID, in); err != ErrInvalidResponse {
					t.Fatal("wrong receipt")
				}
			}
			if !dry {
				m.result = strings.Replace(good, plan, sha, 1)
				if _, err := releaseHistory(t.Context(), m, recordingID, in); err != ErrInvalidResponse {
					t.Fatal("wrong plan")
				}
			}
			in.DryRun = !dry
			m.calls = 0
			if _, err := releaseHistory(t.Context(), m, recordingID, in); err == nil || m.calls != 0 {
				t.Fatal("unsafe mode")
			}
		}
	}
}

func TestDelegatedHistoryReview(t *testing.T) {
	source, plan := strings.Repeat("a", 64), strings.Repeat("b", 64)
	content, layout, digest := strings.Repeat("c", 64), strings.Repeat("d", 64), strings.Repeat("e", 64)
	for _, locale := range []string{"zh-Hant", "zh-Hans"} {
		for _, dry := range []bool{true, false} {
			target, revision, hansRevision := int64(0), int64(2), int64(0)
			if locale == "zh-Hans" {
				target, revision, hansRevision = 8, 3, 3
			}
			review := HistoryReview{locale, revision, content, layout, 4, digest}
			in := HistoryRelease{Action: "review", Version: 7, CanonicalVersion: 3, TargetVersion: target, SourceChecksum: source, DryRun: dry, Review: &review}
			extra := ""
			if !dry {
				in.PlanHash = plan
				extra = `,"planHash":"` + plan + `"`
			}
			m := &releaseMock{bulletinMock: bulletinMock{t: t}, scopes: []string{bulletinWrite, bulletinPublish}, path: "zh-Hant/history-releases",
				body:   fmt.Sprintf(`{"action":"review","canonicalVersion":3,"targetVersion":%d,"sourceChecksum":"%s","dryRun":%t%s,"review":{"locale":"%s","revision":%d,"contentHash":"%s","layoutValidationHash":"%s","pageCount":4,"reviewDigest":"%s"}}`, target, source, dry, extra, locale, revision, content, layout, digest),
				result: fmt.Sprintf(`{"action":"review","dryRun":%t,"planHash":"%s","sourceRevision":2,"targetRevision":%d}`, dry, plan, hansRevision)}
			out, err := releaseHistory(t.Context(), m, recordingID, in)
			if err != nil || m.calls != 1 {
				t.Fatal(err)
			}
			b, _ := json.Marshal(out)
			if strings.Contains(string(b), digest) {
				t.Fatal("private evidence leaked")
			}
			if locale == "zh-Hant" {
				m.result = strings.Replace(m.result, `"sourceRevision":2`, `"sourceRevision":1`, 1)
			} else {
				m.result = strings.Replace(m.result, `"targetRevision":3`, `"targetRevision":2`, 1)
			}
			if _, err := releaseHistory(t.Context(), m, recordingID, in); err != ErrInvalidResponse {
				t.Fatal("wrong review receipt")
			}
			for _, modify := range []func(*HistoryRelease){
				func(i *HistoryRelease) { i.Review = nil },
				func(i *HistoryRelease) { i.Action = "convert" },
				func(i *HistoryRelease) { i.Review.Locale = "en" },
				func(i *HistoryRelease) { i.Review.Locale = "zh-Hans"; i.TargetVersion = 0 },
				func(i *HistoryRelease) { i.Review.Revision = 0 },
				func(i *HistoryRelease) { i.Review.PageCount = 0 },
				func(i *HistoryRelease) { i.Review.PageCount = 81 },
				func(i *HistoryRelease) { i.Review.ContentHash = "" },
				func(i *HistoryRelease) { i.Review.LayoutValidationHash = "" },
				func(i *HistoryRelease) { i.Review.ReviewDigest = strings.ToUpper(digest) },
				func(i *HistoryRelease) { i.DryRun = !dry },
			} {
				copyIn := in
				copyReview := review
				copyIn.Review = &copyReview
				modify(&copyIn)
				m.calls = 0
				if _, err := releaseHistory(t.Context(), m, recordingID, copyIn); err == nil || m.calls != 0 {
					t.Fatal("unsafe delegated review")
				}
			}
		}
	}
}

func TestReadingOnlyProjectsValidContentHash(t *testing.T) {
	valid := strings.Repeat("c", 64)
	for _, digest := range []string{valid, "private"} {
		var rev readingRevision
		raw := fmt.Sprintf(`{"document":{"layoutManifest":{"contentHash":%q},"text":"private"}}`, digest)
		if err := json.Unmarshal([]byte(raw), &rev); err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(rev)
		if err != nil || strings.Contains(string(out), "private") || strings.Contains(string(out), valid) != (digest == valid) {
			t.Fatal("bad content projection")
		}
	}
}

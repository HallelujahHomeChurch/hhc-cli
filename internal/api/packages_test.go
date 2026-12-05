package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/HallelujahHomeChurch/hhc-cli/internal/media"
)

func TestPackageControlRejectsUnboundOrIncompleteReady(t *testing.T) {
	const pkg = "0123456789abcdef0123456789abcdef"
	for _, state := range []string{"ready", "invented"} {
		t.Run(state, func(t *testing.T) {
			client, _ := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"data":{"packageId":%q,"sessionId":%q,"recordingId":%q,"state":%q,"expiresAt":%q}}`, pkg, pkg, recordingID, state, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
			}, false)
			if _, err := client.PackageStatus(context.Background(), recordingID, pkg, ""); !errors.Is(err, ErrInvalidResponse) {
				t.Fatalf("accepted invalid state: %v", err)
			}
		})
	}
}

func TestPackageControlAcceptsAuthoritativeRetentionWithoutResettingUpload(t *testing.T) {
	const pkg = "0123456789abcdef0123456789abcdef"
	uploaded := time.Now().UTC().Add(-time.Hour)
	ready := uploaded.Add(30 * time.Minute)
	for _, days := range []int{1, 14, 30, 60, 365} {
		client, _ := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"packageId": pkg, "sessionId": pkg, "recordingId": recordingID, "state": "ready", "expiresAt": uploaded.Add(time.Hour), "uploadedAt": uploaded, "readyAt": ready, "mediaExpiresAt": uploaded.Add(time.Duration(days) * 24 * time.Hour), "retentionRevision": 2}})
		}, false)
		if _, err := client.PackageStatus(context.Background(), recordingID, pkg, ""); err != nil {
			t.Fatalf("%d days rejected: %v", days, err)
		}
	}
}

func TestSignPackageBindsRequestedObjectsAndRedactsCapabilities(t *testing.T) {
	const pkg = "0123456789abcdef0123456789abcdef"
	for _, path := range []string{"master.m3u8", "720p/index.m3u8"} {
		t.Run(path, func(t *testing.T) {
			client, _ := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != packagePath(recordingID, pkg)+"/sign" {
					t.Error("wrong sign route")
				}
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprintf(w, `{"data":[{"path":%q,"url":"https://fixture.invalid/private-secret","method":"PUT","headers":{"Content-Type":["application/octet-stream"]}}]}`, path)
			}, false, "cms:recordings:write")
			value, err := client.SignPackage(context.Background(), recordingID, pkg, []string{"master.m3u8"})
			if path != "master.m3u8" {
				if !errors.Is(err, ErrInvalidResponse) {
					t.Fatalf("accepted other object: %v", err)
				}
				return
			}
			if err != nil || len(value) != 1 {
				t.Fatalf("sign failed: %v", err)
			}
			encoded, _ := json.Marshal(value)
			if strings.Contains(string(encoded), "private-secret") || strings.Contains(fmt.Sprintf("%+v", value), "private-secret") {
				t.Fatal("capability leaked")
			}
		})
	}
}

func TestSign480PackageObject(t *testing.T) {
	const pkg = "0123456789abcdef0123456789abcdef"
	client, _ := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":[{"path":"480p/init.mp4","url":"https://fixture.invalid/private-secret","method":"PUT","headers":{"Content-Type":["application/octet-stream"]}}]}`)
	}, false, "cms:recordings:write")
	value, err := client.SignPackage(context.Background(), recordingID, pkg, []string{"480p/init.mp4"})
	if err != nil || len(value) != 1 || value[0].Path != "480p/init.mp4" {
		t.Fatalf("480 sign: %v", err)
	}
}

func TestPublishKeepsOriginalPreconditionAndReportsManualUnpublish(t *testing.T) {
	client, _ := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/admin/recordings/"+recordingID+"/publish" || r.Header.Get("If-Match") != `"4"` || r.Header.Get("Idempotency-Key") != "operation:publish" {
			t.Error("lost publish intent")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"data":{"receipt":{"operationKey":"operation:publish","actorType":"service","actorId":"00000000-0000-4000-8000-000000000011","recordingId":%q,"packageId":"0123456789abcdef0123456789abcdef","expectedVersion":4,"publishedVersion":5,"publishedAt":"2026-10-01T00:00:00Z"},"current":{"id":%q,"status":"draft","version":6},"outcome":"state_changed"}}`, recordingID, recordingID)
	}, false, "cms:recordings:publish")
	value, err := client.PublishRecording(context.Background(), recordingID, 4, "operation:publish")
	if err != nil || value.Outcome != "state_changed" {
		t.Fatalf("replayed publication: %+v %v", value, err)
	}
}

func packageInventory() media.RecordingPackageInventory {
	inv := media.RecordingPackageInventory{SchemaVersion: 1, PresetVersion: "hls-v1", InventoryDigest: "b29d5b3efa97e926f585b0c62a480d45465730f16edd8059d4fb16792629e58b", Renditions: []media.RecordingRendition{{Name: "720p", Width: 1280, Height: 720, FrameRate: 30, VideoBitrate: 1500000, AudioBitrate: 128000, DurationSeconds: 5, SegmentCount: 1}}}
	for n, path := range []string{"master.m3u8", "720p/index.m3u8", "720p/init.mp4", "720p/seg-000000.m4s"} {
		inv.Objects = append(inv.Objects, media.RecordingPackageObject{Path: path, SizeBytes: 100, SHA256: strings.Repeat(string(rune('a'+n)), 64)})
	}
	return inv
}

func TestPackageControlUsesDurableKeysAndDoesNotTreatAcceptedAsReady(t *testing.T) {
	const pkg = "0123456789abcdef0123456789abcdef"
	expiry := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	calls := 0
	client, _ := apiFixture(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer token-1" || r.Header.Get("Cookie") != "" {
			t.Error("wrong credential boundary")
		}
		switch calls {
		case 1:
			if r.URL.Path != "/api/admin/recordings" || r.Method != "POST" || r.Header.Get("Idempotency-Key") != "operation:create" {
				t.Error("wrong creation contract")
			}
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"data":{"id":%q,"title":"Gathering","status":"draft","version":1}}`, recordingID)
		case 2:
			var inv media.RecordingPackageInventory
			if json.NewDecoder(r.Body).Decode(&inv) != nil || inv.InventoryDigest != packageInventory().InventoryDigest || r.Header.Get("Idempotency-Key") != "operation:package" {
				t.Error("wrong package intent")
			}
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"data":{"packageId":%q,"sessionId":%q,"recordingId":%q,"state":"uploading","expiresAt":%q,"inventory":{"inventoryDigest":%q}}}`, pkg, pkg, recordingID, expiry, inv.InventoryDigest)
		case 3:
			if r.Method != "GET" || r.URL.Query().Get("limit") != "1000" || r.URL.Query().Get("cursor") != "720p/init.mp4" {
				t.Error("wrong paging")
			}
			fmt.Fprintf(w, `{"data":{"packageId":%q,"sessionId":%q,"recordingId":%q,"state":"uploading","expiresAt":%q,"confirmedObjects":["master.m3u8"],"nextCursor":""}}`, pkg, pkg, recordingID, expiry)
		case 4:
			if !strings.HasSuffix(r.URL.Path, "/complete") || r.Method != "POST" {
				t.Error("wrong completion")
			}
			w.WriteHeader(202)
			fmt.Fprintf(w, `{"data":{"packageId":%q,"sessionId":%q,"recordingId":%q,"state":"freezing","expiresAt":%q}}`, pkg, pkg, recordingID, expiry)
		default:
			t.Error("unexpected retry")
		}
	}, false, "cms:recordings:read", "cms:recordings:write")
	ctx := context.Background()
	if _, err := client.CreateRecording(ctx, "Gathering", "operation:create"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CreatePackage(ctx, recordingID, packageInventory(), "operation:package"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.PackageStatus(ctx, recordingID, pkg, "720p/init.mp4"); err != nil {
		t.Fatal(err)
	}
	value, err := client.CompletePackage(ctx, recordingID, pkg)
	if err != nil || value.State != "freezing" || calls != 4 {
		t.Fatalf("completion: %+v %v", value, err)
	}
}

func TestPermanentReadyRequiresExplicitConsistentAuthority(t *testing.T) {
	now := time.Now().UTC()
	id := "0123456789abcdef0123456789abcdef"
	ready := Package{PackageID: id, SessionID: id, RecordingID: recordingID, State: "ready", ExpiresAt: now.Add(time.Hour), ReadyAt: &now, UploadedAt: &now, RetentionVersion: 1, RetentionRevision: 1, PermanentRetention: true}
	if !validPackage(ready, recordingID, id) {
		t.Fatal("valid permanent result rejected")
	}
	for name, mutate := range map[string]func(*Package){
		"missing-override-version": func(v *Package) { v.RetentionVersion = 0 },
		"missing-marker":           func(v *Package) { v.PermanentRetention = false },
		"mixed-expiry":             func(v *Package) { v.MediaExpiresAt = &now },
		"missing-upload":           func(v *Package) { v.UploadedAt = nil },
		"missing-revision":         func(v *Package) { v.RetentionRevision = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			v := ready
			mutate(&v)
			if validPackage(v, recordingID, id) {
				t.Fatal("contradictory ready result accepted")
			}
		})
	}
}

func TestFinitePeriodAfterRemovingPermanentRetention(t *testing.T) {
	const pkg = "0123456789abcdef0123456789abcdef"
	now := time.Now().UTC()
	uploaded := now.AddDate(-2, 0, 0)
	ready := uploaded.Add(time.Hour)
	expiry := now.Add(30 * 24 * time.Hour)
	p := Package{PackageID: pkg, SessionID: pkg, RecordingID: recordingID, State: "ready", ExpiresAt: uploaded.Add(time.Hour), UploadedAt: &uploaded, ReadyAt: &ready, MediaExpiresAt: &expiry, RetentionRevision: 1, RetentionVersion: 2}
	if !validPackage(p, recordingID, pkg) {
		t.Fatal("rejected reset finite period for an old upload")
	}
	p.RetentionVersion = 0
	if validPackage(p, recordingID, pkg) {
		t.Fatal("accepted extended expiry without a versioned override")
	}
	p.RetentionVersion = 2
	expiry = now.Add(366 * 24 * time.Hour)
	if validPackage(p, recordingID, pkg) {
		t.Fatal("accepted finite expiry beyond the policy maximum")
	}
}

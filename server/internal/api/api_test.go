package api_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"veredacam/server/internal/api"
	"veredacam/server/internal/auth"
	"veredacam/server/internal/config"
	"veredacam/server/internal/store"
	"veredacam/server/internal/ws"
)

func newTestServer(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open sqlite memory: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	hash, err := auth.HashPassword("supersecret123")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	if err := st.EnsureOwner(hash); err != nil {
		t.Fatalf("ensure owner: %v", err)
	}

	tmpDir := t.TempDir()
	cfg := config.Config{
		DataDir:          tmpDir,
		RecordingsDir:    filepath.Join(tmpDir, "grabaciones"),
		MediaMTXRTSPHost: "192.168.1.42",
		MediaMTXRTSPPort: "8554",
		MediaMTXWHEPURL:  "http://127.0.0.1:8889",
		DetectorSecret:   "test-det-secret",
		AllowedOrigins:   []string{"http://127.0.0.1:8080"},
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := ws.NewHub(st, logger)
	srv, err := api.New(cfg, st, hub, nil, nil, logger)
	if err != nil {
		t.Fatalf("new api: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st
}

func TestAuthPairingControlAndMediaMTXHook(t *testing.T) {
	ts, _ := newTestServer(t)

	// 1. Unauthenticated /api/cameras must fail with 401
	resp, err := http.Get(ts.URL + "/api/cameras")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// 2. Owner login
	loginResp, err := http.Post(ts.URL+"/api/auth/login", "application/json", bytes.NewBufferString(`{"password":"supersecret123"}`))
	if err != nil {
		t.Fatal(err)
	}
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 login, got %d", loginResp.StatusCode)
	}
	cookies := loginResp.Cookies()
	_ = loginResp.Body.Close()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie")
	}

	doAuthed := func(method, path, body string) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// 3. Create pairing code
	r := doAuthed(http.MethodPost, "/api/pairing-codes", `{}`)
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 pairing code, got %d", r.StatusCode)
	}
	var pairCode struct {
		Code      string `json:"code"`
		QRDataURL string `json:"qrDataUrl"`
	}
	_ = json.NewDecoder(r.Body).Decode(&pairCode)
	_ = r.Body.Close()
	if len(pairCode.Code) != 6 {
		t.Fatalf("expected 6-char code, got %q", pairCode.Code)
	}
	if len(pairCode.QRDataURL) < 40 || pairCode.QRDataURL[:22] != "data:image/png;base64," {
		t.Fatalf("expected base64 PNG qrDataUrl, got %q", pairCode.QRDataURL)
	}

	// 4. Camera redeems pairing code
	redeemResp, err := http.Post(
		ts.URL+"/api/cameras/pair",
		"application/json",
		bytes.NewBufferString(`{"code":"`+pairCode.Code+`","name":"TCL Vereda"}`),
	)
	if err != nil {
		t.Fatal(err)
	}
	if redeemResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 pair redeem, got %d", redeemResp.StatusCode)
	}
	var paired struct {
		CameraID string `json:"cameraId"`
		Token    string `json:"token"`
	}
	_ = json.NewDecoder(redeemResp.Body).Decode(&paired)
	_ = redeemResp.Body.Close()
	if paired.CameraID == "" || paired.Token == "" {
		t.Fatalf("expected cameraId and token, got %+v", paired)
	}

	// 5. Reusing pairing code must fail
	reuseResp, _ := http.Post(
		ts.URL+"/api/cameras/pair",
		"application/json",
		bytes.NewBufferString(`{"code":"`+pairCode.Code+`"}`),
	)
	if reuseResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on reused code, got %d", reuseResp.StatusCode)
	}
	_ = reuseResp.Body.Close()

	// 6. MediaMTX publish hook: valid token -> 200, wrong token -> 401
	mtxOK, _ := http.Post(
		ts.URL+"/internal/mediamtx-auth",
		"application/json",
		bytes.NewBufferString(`{"user":"`+paired.CameraID+`","password":"`+paired.Token+`","action":"publish","path":"cam/`+paired.CameraID+`","ip":"192.168.1.55"}`),
	)
	if mtxOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 mediamtx publish auth, got %d", mtxOK.StatusCode)
	}
	_ = mtxOK.Body.Close()

	mtxBad, _ := http.Post(
		ts.URL+"/internal/mediamtx-auth",
		"application/json",
		bytes.NewBufferString(`{"user":"`+paired.CameraID+`","password":"wrong","action":"publish","path":"cam/`+paired.CameraID+`","ip":"192.168.1.55"}`),
	)
	if mtxBad.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 mediamtx bad token, got %d", mtxBad.StatusCode)
	}
	_ = mtxBad.Body.Close()

	// 7. Rename + Settings + Control endpoints
	ren := doAuthed(http.MethodPatch, "/api/cameras/"+paired.CameraID, `{"name":"Porton Principal"}`)
	if ren.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 rename, got %d", ren.StatusCode)
	}
	_ = ren.Body.Close()

	upd := doAuthed(http.MethodPatch, "/api/cameras/"+paired.CameraID+"/settings", `{"resolution":"1080p","orientationMode":"270"}`)
	if upd.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 settings update, got %d", upd.StatusCode)
	}
	_ = upd.Body.Close()

	ctrl := doAuthed(http.MethodPost, "/api/cameras/"+paired.CameraID+"/control", `{"action":"zoom","value":2.0}`)
	if ctrl.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 camera control, got %d", ctrl.StatusCode)
	}
	_ = ctrl.Body.Close()

	// 8. Viewer WebSocket with disallowed Origin must be rejected with 403
	wsReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/ws/viewer", nil)
	wsReq.Header.Set("Origin", "http://evil.example")
	for _, c := range cookies {
		wsReq.AddCookie(c)
	}
	wsResp, err := http.DefaultClient.Do(wsReq)
	if err != nil {
		t.Fatal(err)
	}
	if wsResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bad Origin, got %d", wsResp.StatusCode)
	}
	_ = wsResp.Body.Close()

	// 9. ROI settings patch + Internal Event idempotency + Events list/photo/delete
	roiResp := doAuthed(http.MethodPatch, "/api/cameras/"+paired.CameraID+"/settings", `{"roi":[0.1,0.2,0.9,0.95],"heightRatioMin":0.18}`)
	if roiResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 roi patch, got %d", roiResp.StatusCode)
	}
	_ = roiResp.Body.Close()

	imgPath := filepath.Join(t.TempDir(), "test.jpg")
	img := image.NewRGBA(image.Rect(0, 0, 640, 360))
	img.Set(0, 0, color.RGBA{R: 200, A: 255})
	f, _ := os.Create(imgPath)
	_ = jpeg.Encode(f, img, nil)
	_ = f.Close()

	evPayload, _ := json.Marshal(map[string]any{
		"eventId":     "evt-uuid-001",
		"cameraId":    paired.CameraID,
		"ts":          "2026-12-19T20:15:00Z",
		"kind":        "person_close",
		"score":       0.86,
		"heightRatio": 0.34,
		"bbox":        []float64{0.2, 0.2, 0.5, 0.54},
		"trackId":     1,
		"photoPath":   imgPath,
		"durationSec": 18.5,
	})
	postEv := func() *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/internal/events", bytes.NewReader(evPayload))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Detector-Secret", "test-det-secret")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r1 := postEv()
	if r1.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on first event, got %d", r1.StatusCode)
	}
	_ = r1.Body.Close()

	r2 := postEv()
	if r2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deduped on duplicate event, got %d", r2.StatusCode)
	}
	_ = r2.Body.Close()

	listEv := doAuthed(http.MethodGet, "/api/events?camera="+paired.CameraID, "")
	if listEv.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 list events, got %d", listEv.StatusCode)
	}
	var evList struct {
		Events []store.Event `json:"events"`
	}
	_ = json.NewDecoder(listEv.Body).Decode(&evList)
	_ = listEv.Body.Close()
	if len(evList.Events) != 1 {
		t.Fatalf("expected 1 deduplicated event, got %d", len(evList.Events))
	}

	delEv := doAuthed(http.MethodDelete, "/api/events/evt-uuid-001", "")
	if delEv.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 delete event, got %d", delEv.StatusCode)
	}
	_ = delEv.Body.Close()
}

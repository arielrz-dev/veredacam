package api

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	qrcode "github.com/skip2/go-qrcode"

	"veredacam/server/internal/auth"
	"veredacam/server/internal/config"
	"veredacam/server/internal/notify"
	"veredacam/server/internal/store"
	"veredacam/server/internal/ws"
)

type Server struct {
	cfg          config.Config
	store        *store.Store
	hub          *ws.Hub
	tg           *notify.TelegramNotifier
	log          *slog.Logger
	loginLimiter *auth.RateLimiter
	pairLimiter  *auth.RateLimiter
	whepProxy    *httputil.ReverseProxy
	staticFS     fs.FS
}

func New(cfg config.Config, st *store.Store, hub *ws.Hub, tg *notify.TelegramNotifier, staticFS fs.FS, logger *slog.Logger) (*Server, error) {
	whepTarget, err := url.Parse(cfg.MediaMTXWHEPURL)
	if err != nil {
		return nil, err
	}
	proxy := httputil.NewSingleHostReverseProxy(whepTarget)
	origDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		origDirector(req)
		req.Host = whepTarget.Host
	}

	return &Server{
		cfg:          cfg,
		store:        st,
		hub:          hub,
		tg:           tg,
		log:          logger,
		loginLimiter: auth.NewRateLimiter(5, time.Minute),
		pairLimiter:  auth.NewRateLimiter(10, time.Minute),
		whepProxy:    proxy,
		staticFS:     staticFS,
	}, nil
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Owner auth
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", s.requireSession(s.handleLogout))
	mux.HandleFunc("GET /api/auth/me", s.requireSession(s.handleMe))

	// Pairing
	mux.HandleFunc("POST /api/pairing-codes", s.requireSession(s.handleCreatePairingCode))
	mux.HandleFunc("POST /api/cameras/pair", s.handleRedeemPairingCode)

	// Cameras & remote controls
	mux.HandleFunc("GET /api/cameras", s.requireSession(s.handleListCameras))
	mux.HandleFunc("PATCH /api/cameras/{id}", s.requireSession(s.handleRenameCamera))
	mux.HandleFunc("PATCH /api/cameras/{id}/settings", s.requireSession(s.handleUpdateCameraSettings))
	mux.HandleFunc("POST /api/cameras/{id}/control", s.requireSession(s.handleCameraControl))
	mux.HandleFunc("DELETE /api/cameras/{id}", s.requireSession(s.handleDeleteCamera))

	// Events & Recordings
	mux.HandleFunc("GET /api/events", s.requireSession(s.handleListEvents))
	mux.HandleFunc("GET /api/events/{id}/photo", s.requireSession(s.handleEventPhoto))
	mux.HandleFunc("GET /api/events/{id}/thumb", s.requireSession(s.handleEventThumb))
	mux.HandleFunc("GET /api/events/{id}/clip", s.requireSession(s.handleEventClip))
	mux.HandleFunc("DELETE /api/events/{id}", s.requireSession(s.handleDeleteEvent))

	// WebSockets
	mux.HandleFunc("GET /ws/camera", s.handleCameraWS)
	mux.HandleFunc("GET /ws/viewer", s.requireSession(s.handleViewerWS))

	// Authenticated WHEP proxy to local MediaMTX (:8889/cam/{id}/whep)
	mux.HandleFunc("/whep/", s.requireSession(s.handleWHEPProxy))

	// Internal loopback hooks (MediaMTX + Python Detector)
	mux.HandleFunc("POST /internal/mediamtx-auth", s.handleMediaMTXAuth)
	mux.HandleFunc("GET /internal/detector/config", s.requireDetector(s.handleDetectorConfig))
	mux.HandleFunc("POST /internal/events", s.requireDetector(s.handleInternalEvent))

	// Embedded PC web viewer (2x1 / 2x2 grid)
	if s.staticFS != nil {
		mux.Handle("/", http.FileServer(http.FS(s.staticFS)))
	}

	return s.securityHeaders(mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ts": time.Now().UTC().Format(time.RFC3339)})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.loginLimiter.Allow(auth.ClientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "demasiados intentos, espera un minuto")
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "json invalido")
		return
	}
	hash, err := s.store.GetOwnerPasswordHash()
	if err != nil || !auth.VerifyPassword(req.Password, hash) {
		writeError(w, http.StatusUnauthorized, "credenciales invalidas")
		return
	}

	raw, idHash, err := auth.GenerateToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error generando sesion")
		return
	}
	expires := time.Now().UTC().Add(auth.SessionTTL)
	if err := s.store.CreateSession(idHash, expires); err != nil {
		writeError(w, http.StatusInternalServerError, "error guardando sesion")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    raw,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
		_ = s.store.DeleteSession(auth.HashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"lanHost":       s.cfg.MediaMTXRTSPHost,
	})
}

func (s *Server) handleCreatePairingCode(w http.ResponseWriter, _ *http.Request) {
	code, err := auth.GeneratePairingCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error generando codigo")
		return
	}
	expires := time.Now().UTC().Add(auth.PairingCodeTTL)
	if err := s.store.CreatePairingCode(code, expires); err != nil {
		writeError(w, http.StatusInternalServerError, "error guardando codigo")
		return
	}
	serverURL := "http://" + s.cfg.MediaMTXRTSPHost + ":8080"
	qrPayloadBytes, _ := json.Marshal(map[string]any{
		"v":         1,
		"serverUrl": serverURL,
		"code":      code,
	})
	qrDataURL := ""
	if pngBytes, err := qrcode.Encode(string(qrPayloadBytes), qrcode.Medium, 260); err == nil {
		qrDataURL = "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"code":      code,
		"expiresAt": expires.Format(time.RFC3339),
		"serverUrl": serverURL,
		"qrDataUrl": qrDataURL,
	})
}

func (s *Server) handleRedeemPairingCode(w http.ResponseWriter, r *http.Request) {
	if !s.pairLimiter.Allow(auth.ClientIP(r)) {
		writeError(w, http.StatusTooManyRequests, "demasiados intentos")
		return
	}
	var req struct {
		Code string `json:"code"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "json invalido")
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.Code))
	if len(code) != 6 {
		writeError(w, http.StatusBadRequest, "codigo de 6 caracteres requerido")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "Camara " + code[:3]
	}

	camID, err := auth.GenerateCameraID()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error interno")
		return
	}
	rawToken, tokenHash, err := auth.GenerateToken(32)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error interno")
		return
	}

	cam, err := s.store.RedeemPairingCode(code, camID, name, tokenHash)
	if errors.Is(err, store.ErrInvalid) {
		writeError(w, http.StatusUnauthorized, "codigo invalido o vencido")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error emparejando camara")
		return
	}

	s.hub.BroadcastToViewers(ws.Envelope{
		Type:     "camera_status",
		CameraID: cam.ID,
		Camera:   cam,
	})

	rtspURL := "rtsp://" + s.cfg.MediaMTXRTSPHost + ":" + s.cfg.MediaMTXRTSPPort + "/cam/" + cam.ID
	wsURL := "ws://" + r.Host + "/ws/camera"
	writeJSON(w, http.StatusOK, map[string]any{
		"cameraId": cam.ID,
		"name":     cam.Name,
		"token":    rawToken,
		"rtspUrl":  rtspURL,
		"wsUrl":    wsURL,
		"settings": cam.Settings,
	})
}

func (s *Server) handleListCameras(w http.ResponseWriter, _ *http.Request) {
	list, err := s.store.ListCameras()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error listando camaras")
		return
	}
	if list == nil {
		list = []store.Camera{}
	}
	for i := range list {
		list[i].Online = s.hub.IsCameraOnline(list[i].ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": list})
}

func (s *Server) handleRenameCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "json invalido")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 64 {
		writeError(w, http.StatusBadRequest, "nombre invalido")
		return
	}
	if err := s.store.RenameCamera(id, name); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "camara no encontrada")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "error renombrando camara")
		return
	}
	if cam, err := s.store.GetCameraByID(id); err == nil {
		cam.Online = s.hub.IsCameraOnline(id)
		s.hub.BroadcastToViewers(ws.Envelope{Type: "camera_status", CameraID: id, Camera: cam})
		writeJSON(w, http.StatusOK, cam)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUpdateCameraSettings(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cam, err := s.store.GetCameraByID(id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "camara no encontrada")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error cargando camara")
		return
	}

	var patch map[string]any
	if err := json.NewDecoder(io.LimitReader(r.Body, 16384)).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "json invalido")
		return
	}

	st := cam.Settings
	if v, ok := patch["resolution"].(string); ok && (v == "480p" || v == "720p" || v == "1080p") {
		st.Resolution = v
		switch v {
		case "480p":
			st.BitrateKbps = 900
		case "720p":
			st.BitrateKbps = 1800
		case "1080p":
			st.BitrateKbps = 3000
		}
	}
	if v, ok := patch["fps"].(float64); ok && v >= 5 && v <= 30 {
		st.FPS = int(v)
	}
	if v, ok := patch["bitrateKbps"].(float64); ok && v >= 400 && v <= 6000 {
		st.BitrateKbps = int(v)
	}
	if v, ok := patch["orientationMode"].(string); ok {
		switch v {
		case "auto", "0", "90", "180", "270":
			st.OrientationMode = v
		}
	}
	if v, ok := patch["audioEnabled"].(bool); ok {
		st.AudioEnabled = v
	}
	if v, ok := patch["autoFocus"].(bool); ok {
		st.AutoFocus = v
	}
	if v, ok := patch["zoom"].(float64); ok && v >= 1.0 && v <= 10.0 {
		st.Zoom = v
	}
	if v, ok := patch["exposure"].(float64); ok && v >= -24 && v <= 24 {
		st.Exposure = int(v)
	}
	if v, ok := patch["lantern"].(bool); ok {
		st.Lantern = v
	}
	if v, ok := patch["detectFps"].(float64); ok && v >= 1 && v <= 10 {
		st.DetectFPS = int(v)
	}
	if v, ok := patch["scoreThreshold"].(float64); ok && v >= 0.2 && v <= 0.9 {
		st.ScoreThreshold = v
	}
	if v, ok := patch["heightRatioMin"].(float64); ok && v >= 0.05 && v <= 0.95 {
		st.HeightRatioMin = v
	}
	if v, ok := patch["widthRatioMin"].(float64); ok && v >= 0.05 && v <= 0.95 {
		st.WidthRatioMin = v
	}
	if v, ok := patch["cooldownSec"].(float64); ok && v >= 3 && v <= 300 {
		st.CooldownSec = int(v)
	}
	if rawROI, ok := patch["roi"].([]any); ok && len(rawROI) == 4 {
		var r4 [4]float64
		valid := true
		for i := 0; i < 4; i++ {
			f, ok := rawROI[i].(float64)
			if !ok || f < 0 || f > 1 {
				valid = false
				break
			}
			r4[i] = f
		}
		if valid && r4[2] > r4[0] && r4[3] > r4[1] {
			st.ROI = r4
		}
	}

	if err := s.store.UpdateCameraSettings(id, st); err != nil {
		writeError(w, http.StatusInternalServerError, "error guardando ajustes")
		return
	}

	pushed := s.hub.SendToCamera(id, ws.Envelope{
		Type:     "camera_settings",
		CameraID: id,
		Settings: &st,
	})
	cam.Settings = st
	cam.Online = s.hub.IsCameraOnline(id)
	s.hub.BroadcastToViewers(ws.Envelope{Type: "camera_status", CameraID: id, Camera: cam})

	writeJSON(w, http.StatusOK, map[string]any{"settings": st, "pushed": pushed})
}

func (s *Server) handleCameraControl(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	cam, err := s.store.GetCameraByID(id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "camara no encontrada")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error interno")
		return
	}

	var cmd ws.ControlCommand
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&cmd); err != nil {
		writeError(w, http.StatusBadRequest, "json invalido")
		return
	}
	switch cmd.Action {
	case "zoom":
		if v, ok := cmd.Value.(float64); ok {
			cam.Settings.Zoom = v
			_ = s.store.UpdateCameraSettings(id, cam.Settings)
		}
	case "exposure":
		if v, ok := cmd.Value.(float64); ok {
			cam.Settings.Exposure = int(v)
			_ = s.store.UpdateCameraSettings(id, cam.Settings)
		}
	case "lantern":
		if v, ok := cmd.Value.(bool); ok {
			cam.Settings.Lantern = v
			_ = s.store.UpdateCameraSettings(id, cam.Settings)
		}
	case "autofocus":
		if v, ok := cmd.Value.(bool); ok {
			cam.Settings.AutoFocus = v
			_ = s.store.UpdateCameraSettings(id, cam.Settings)
		}
	case "pause":
		if v, ok := cmd.Value.(bool); ok {
			cam.Settings.Paused = v
			_ = s.store.UpdateCameraSettings(id, cam.Settings)
		}
	case "soft_restart":
		// no settings mutation needed
	default:
		writeError(w, http.StatusBadRequest, "accion de control no soportada")
		return
	}

	delivered := s.hub.SendToCamera(id, ws.Envelope{
		Type:     "camera_control",
		CameraID: id,
		Control:  &cmd,
	})
	cam.Online = s.hub.IsCameraOnline(id)
	s.hub.BroadcastToViewers(ws.Envelope{Type: "camera_status", CameraID: id, Camera: cam})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "delivered": delivered})
}

func (s *Server) handleDeleteCamera(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteCamera(id); errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "camara no encontrada")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, "error eliminando camara")
		return
	}
	s.hub.BroadcastToViewers(ws.Envelope{Type: "camera_deleted", CameraID: id})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleCameraWS(w http.ResponseWriter, r *http.Request) {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	token := strings.TrimPrefix(authHeader, "Bearer ")
	if token == "" || token == authHeader {
		writeError(w, http.StatusUnauthorized, "token requerido")
		return
	}
	cam, err := s.store.GetCameraByTokenHash(auth.HashToken(token))
	if err != nil {
		writeError(w, http.StatusUnauthorized, "token invalido")
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Native Android OkHttp client does not send a browser Origin header
	})
	if err != nil {
		s.log.Warn("camera ws accept error", "err", err)
		return
	}
	s.hub.ServeCamera(r.Context(), cam.ID, conn)
}

func (s *Server) handleViewerWS(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if !auth.IsOriginAllowed(origin, s.cfg.AllowedOrigins) {
		writeError(w, http.StatusForbidden, "origen WebSocket no permitido")
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Validated explicitly above against cfg.AllowedOrigins
	})
	if err != nil {
		s.log.Warn("viewer ws accept error", "err", err)
		return
	}
	s.hub.ServeViewer(r.Context(), conn)
}

func (s *Server) handleWHEPProxy(w http.ResponseWriter, r *http.Request) {
	// /whep/{cameraId} or /whep/{cameraId}/{sessionId} -> /cam/{cameraId}/whep[/sessionId]
	rest := strings.TrimPrefix(r.URL.Path, "/whep/")
	parts := strings.SplitN(rest, "/", 2)
	camID := strings.TrimSpace(parts[0])
	if camID == "" || strings.Contains(camID, "..") {
		writeError(w, http.StatusBadRequest, "cameraId invalido")
		return
	}
	if _, err := s.store.GetCameraByID(camID); err != nil {
		writeError(w, http.StatusNotFound, "camara no encontrada")
		return
	}

	targetPath := "/cam/" + camID + "/whep"
	if len(parts) == 2 && parts[1] != "" {
		targetPath += "/" + parts[1]
	}
	r.URL.Path = targetPath
	s.whepProxy.ServeHTTP(w, r)
}

func (s *Server) handleMediaMTXAuth(w http.ResponseWriter, r *http.Request) {
	if !auth.IsLoopbackRequest(r) {
		writeError(w, http.StatusForbidden, "solo loopback")
		return
	}
	var req struct {
		User     string `json:"user"`
		Password string `json:"password"`
		IP       string `json:"ip"`
		Action   string `json:"action"`
		Path     string `json:"path"`
		Protocol string `json:"protocol"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	switch req.Action {
	case "publish":
		camID := strings.TrimPrefix(req.Path, "cam/")
		if camID == "" || camID == req.Path || req.Password == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		cam, err := s.store.GetCameraByTokenHash(auth.HashToken(req.Password))
		if err != nil || cam.ID != camID || (req.User != "" && req.User != camID) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)

	case "read":
		// Reads come from loopback (our authenticated Go WHEP proxy or local Python detector).
		if req.IP == "127.0.0.1" || req.IP == "::1" || req.IP == "" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)

	default:
		w.WriteHeader(http.StatusUnauthorized)
	}
}

func (s *Server) requireSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(auth.SessionCookieName)
		if err != nil || c.Value == "" {
			writeError(w, http.StatusUnauthorized, "sesion requerida")
			return
		}
		valid, err := s.store.ValidateSession(auth.HashToken(c.Value))
		if err != nil || !valid {
			writeError(w, http.StatusUnauthorized, "sesion invalida o vencida")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireDetector(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !auth.IsLoopbackRequest(r) {
			writeError(w, http.StatusForbidden, "solo loopback")
			return
		}
		got := r.Header.Get("X-Detector-Secret")
		if subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.DetectorSecret)) != 1 {
			writeError(w, http.StatusUnauthorized, "secreto de detector invalido")
			return
		}
		next(w, r)
	}
}

func (s *Server) handleDetectorConfig(w http.ResponseWriter, _ *http.Request) {
	list, err := s.store.ListCameras()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error listando camaras")
		return
	}
	type detCam struct {
		ID              string                   `json:"id"`
		Name            string                   `json:"name"`
		Online          bool                     `json:"online"`
		StreamState     string                   `json:"streamState"`
		RTSPLoopbackURL string                   `json:"rtspLoopbackUrl"`
		Settings        store.CameraSettings     `json:"settings"`
		Capabilities    store.CameraCapabilities `json:"capabilities"`
	}
	cams := make([]detCam, 0, len(list))
	for _, c := range list {
		cams = append(cams, detCam{
			ID:              c.ID,
			Name:            c.Name,
			Online:          s.hub.IsCameraOnline(c.ID),
			StreamState:     c.StreamState,
			RTSPLoopbackURL: "rtsp://127.0.0.1:" + s.cfg.MediaMTXRTSPPort + "/cam/" + c.ID,
			Settings:        c.Settings,
			Capabilities:    c.Capabilities,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"recordingsDir": s.cfg.RecordingsDir,
		"cameras":       cams,
	})
}

func (s *Server) handleInternalEvent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		EventID      string     `json:"eventId"`
		CameraID     string     `json:"cameraId"`
		TS           string     `json:"ts"`
		Kind         string     `json:"kind"`
		Score        float64    `json:"score"`
		HeightRatio  float64    `json:"heightRatio"`
		EstDistanceM *float64   `json:"estDistanceM,omitempty"`
		BBox         [4]float64 `json:"bbox"`
		TrackID      int        `json:"trackId"`
		PhotoPath    string     `json:"photoPath"`
		ClipPath     string     `json:"clipPath"`
		DurationSec  float64    `json:"durationSec"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 32768)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "json invalido")
		return
	}
	if req.EventID == "" || req.CameraID == "" || req.PhotoPath == "" {
		writeError(w, http.StatusBadRequest, "eventId, cameraId y photoPath son obligatorios")
		return
	}
	cam, err := s.store.GetCameraByID(req.CameraID)
	if err != nil {
		writeError(w, http.StatusNotFound, "camara no encontrada")
		return
	}
	ts, err := time.Parse(time.RFC3339, req.TS)
	if err != nil {
		ts = time.Now().UTC()
	}
	if req.Kind == "" {
		req.Kind = "person_close"
	}

	thumbDir := filepath.Join(s.cfg.DataDir, "thumbs")
	_ = os.MkdirAll(thumbDir, 0o755)
	thumbPath := filepath.Join(thumbDir, req.EventID+"_t.jpg")
	if err := generateThumbnail(req.PhotoPath, thumbPath, 320); err != nil {
		thumbPath = req.PhotoPath
	}

	ev := store.Event{
		ID:           req.EventID,
		CameraID:     req.CameraID,
		CameraName:   cam.Name,
		TS:           ts,
		Kind:         req.Kind,
		Score:        req.Score,
		HeightRatio:  req.HeightRatio,
		EstDistanceM: req.EstDistanceM,
		BBox:         req.BBox,
		TrackID:      req.TrackID,
		PhotoPath:    req.PhotoPath,
		ThumbPath:    thumbPath,
		ClipPath:     req.ClipPath,
		HasClip:      req.ClipPath != "",
		DurationSec:  req.DurationSec,
	}

	inserted, err := s.store.InsertEventIdempotent(ev)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error guardando evento")
		return
	}
	if !inserted {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deduped": true, "event": ev})
		return
	}

	s.hub.BroadcastToViewers(ws.Envelope{
		Type:     "event_new",
		CameraID: cam.ID,
		Event:    &ev,
	})

	if s.tg != nil && s.tg.Enabled() {
		caption := fmt.Sprintf("Persona detectada en %s (%s · %.0f%%)", cam.Name, ts.Local().Format("15:04:05"), req.Score*100)
		s.tg.SendPhotoAsync(req.PhotoPath, caption, func() {
			_ = s.store.MarkEventNotified(ev.ID, time.Now().UTC())
		})
	}

	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "deduped": false, "event": ev})
}

func (s *Server) handleListEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cameraID := strings.TrimSpace(q.Get("camera"))
	before := strings.TrimSpace(q.Get("before"))
	limit := 50
	if lStr := q.Get("limit"); lStr != "" {
		if n, err := strconv.Atoi(lStr); err == nil && n > 0 && n <= 200 {
			limit = n
		}
	}
	list, err := s.store.ListEvents(cameraID, before, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error listando eventos")
		return
	}
	if list == nil {
		list = []store.Event{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"events":        list,
		"recordingsDir": s.cfg.RecordingsDir,
	})
}

func (s *Server) handleEventPhoto(w http.ResponseWriter, r *http.Request) {
	ev, err := s.store.GetEvent(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "evento no encontrado")
		return
	}
	http.ServeFile(w, r, ev.PhotoPath)
}

func (s *Server) handleEventThumb(w http.ResponseWriter, r *http.Request) {
	ev, err := s.store.GetEvent(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "evento no encontrado")
		return
	}
	p := ev.ThumbPath
	if p == "" {
		p = ev.PhotoPath
	}
	http.ServeFile(w, r, p)
}

func (s *Server) handleEventClip(w http.ResponseWriter, r *http.Request) {
	ev, err := s.store.GetEvent(r.PathValue("id"))
	if err != nil || ev.ClipPath == "" {
		writeError(w, http.StatusNotFound, "clip no encontrado")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	http.ServeFile(w, r, ev.ClipPath)
}

func (s *Server) handleDeleteEvent(w http.ResponseWriter, r *http.Request) {
	ev, err := s.store.DeleteEvent(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "evento no encontrado")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "error eliminando evento")
		return
	}
	RemoveEventFiles(*ev)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func RemoveEventFiles(ev store.Event) {
	for _, p := range []string{ev.PhotoPath, ev.ThumbPath, ev.ClipPath} {
		if p != "" {
			_ = os.Remove(p)
		}
	}
}

func generateThumbnail(srcPath, dstPath string, targetW int) error {
	f, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return err
	}
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return errors.New("empty image")
	}
	if sw <= targetW {
		out, err := os.Create(dstPath)
		if err != nil {
			return err
		}
		defer out.Close()
		return jpeg.Encode(out, img, &jpeg.Options{Quality: 80})
	}
	th := (sh * targetW) / sw
	if th < 1 {
		th = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, targetW, th))
	for y := 0; y < th; y++ {
		sy := b.Min.Y + (y*sh)/th
		for x := 0; x < targetW; x++ {
			sx := b.Min.X + (x*sw)/targetW
			dst.Set(x, y, img.At(sx, sy))
		}
	}
	out, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer out.Close()
	return jpeg.Encode(out, dst, &jpeg.Options{Quality: 78})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

package ws

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"

	"veredacam/server/internal/store"
)

type Envelope struct {
	Type             string                    `json:"type"`
	CameraID         string                    `json:"cameraId,omitempty"`
	AppVersion       string                    `json:"appVersion,omitempty"`
	DeviceModel      string                    `json:"deviceModel,omitempty"`
	HardwareLevel    string                    `json:"hardwareLevel,omitempty"`
	ZoomMin          float64                   `json:"zoomMin,omitempty"`
	ZoomMax          float64                   `json:"zoomMax,omitempty"`
	ExposureMin      int                       `json:"exposureMin,omitempty"`
	ExposureMax      int                       `json:"exposureMax,omitempty"`
	FocalLengthMm    float64                   `json:"focalLengthMm,omitempty"`
	SensorHeightMm   float64                   `json:"sensorHeightMm,omitempty"`
	BatteryPct       int                       `json:"batteryPct,omitempty"`
	BatteryTempC     float64                   `json:"batteryTempC,omitempty"`
	IsCharging       bool                      `json:"isCharging,omitempty"`
	StreamState      string                    `json:"streamState,omitempty"`
	OrientationLabel string                    `json:"orientationLabel,omitempty"`
	LiveKbps         int64                     `json:"liveKbps,omitempty"`
	StreamGen        int64                     `json:"streamGen,omitempty"`
	Zoom             *float64                  `json:"zoom,omitempty"`
	Exposure         *int                      `json:"exposure,omitempty"`
	Lantern          *bool                     `json:"lantern,omitempty"`
	AutoFocus        *bool                     `json:"autoFocus,omitempty"`
	Settings         *store.CameraSettings     `json:"settings,omitempty"`
	Control          *ControlCommand           `json:"control,omitempty"`
	Camera           *store.Camera             `json:"camera,omitempty"`
	Capabilities     *store.CameraCapabilities `json:"capabilities,omitempty"`
	Event            *store.Event              `json:"event,omitempty"`
}

type ControlCommand struct {
	Action string `json:"action"` // "zoom", "exposure", "lantern", "autofocus", "soft_restart"
	Value  any    `json:"value,omitempty"`
}

type clientConn struct {
	conn *websocket.Conn
	send chan []byte
}

type Hub struct {
	store *store.Store
	log   *slog.Logger

	mu      sync.RWMutex
	cameras map[string]*clientConn
	viewers map[*clientConn]struct{}
	gens    map[string]int64
}

func NewHub(st *store.Store, logger *slog.Logger) *Hub {
	return &Hub{
		store:   st,
		log:     logger,
		cameras: make(map[string]*clientConn),
		viewers: make(map[*clientConn]struct{}),
		gens:    make(map[string]int64),
	}
}

func (h *Hub) IsCameraOnline(cameraID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := h.cameras[cameraID]
	return ok
}

func (h *Hub) CameraStreamGen(cameraID string) int64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.gens[cameraID]
}

func (h *Hub) ServeCamera(ctx context.Context, cameraID string, conn *websocket.Conn) {
	c := &clientConn{conn: conn, send: make(chan []byte, 32)}

	h.mu.Lock()
	if prev, ok := h.cameras[cameraID]; ok {
		close(prev.send)
		_ = prev.conn.Close(websocket.StatusGoingAway, "replaced by new connection")
	}
	h.cameras[cameraID] = c
	h.mu.Unlock()

	h.log.Info("camera ws connected", "cameraId", cameraID)
	defer func() {
		h.mu.Lock()
		if cur, ok := h.cameras[cameraID]; ok && cur == c {
			delete(h.cameras, cameraID)
		}
		h.mu.Unlock()
		close(c.send)
		_ = conn.Close(websocket.StatusNormalClosure, "")
		_ = h.store.SetCameraStreamState(cameraID, "OFFLINE")
		h.log.Info("camera ws disconnected", "cameraId", cameraID)
		h.broadcastCameraStatus(cameraID)
	}()

	// Push current persisted settings on connect so the phone aligns immediately.
	if cam, err := h.store.GetCameraByID(cameraID); err == nil {
		_ = h.SendToCamera(cameraID, Envelope{
			Type:     "camera_settings",
			CameraID: cameraID,
			Settings: &cam.Settings,
		})
	}
	h.broadcastCameraStatus(cameraID)

	go h.writePump(ctx, c)

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg Envelope
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		h.handleCameraMessage(cameraID, msg)
	}
}

func (h *Hub) handleCameraMessage(cameraID string, msg Envelope) {
	switch msg.Type {
	case "hello":
		caps := store.CameraCapabilities{
			DeviceModel:    msg.DeviceModel,
			AppVersion:     msg.AppVersion,
			HardwareLevel:  msg.HardwareLevel,
			ZoomMin:        msg.ZoomMin,
			ZoomMax:        msg.ZoomMax,
			ExposureMin:    msg.ExposureMin,
			ExposureMax:    msg.ExposureMax,
			FocalLengthMm:  msg.FocalLengthMm,
			SensorHeightMm: msg.SensorHeightMm,
		}
		if caps.ZoomMax <= 0 {
			caps.ZoomMin = 1.0
			caps.ZoomMax = 4.0
		}
		_ = h.store.UpdateCameraCapabilities(cameraID, caps)
		_ = h.store.UpdateCameraTelemetry(
			cameraID, msg.BatteryPct, msg.BatteryTempC, msg.IsCharging,
			msg.StreamState, msg.OrientationLabel, msg.LiveKbps,
		)
		if msg.StreamGen > 0 {
			h.mu.Lock()
			h.gens[cameraID] = msg.StreamGen
			h.mu.Unlock()
		}
		h.broadcastCameraStatus(cameraID)

	case "heartbeat", "stream_online":
		_ = h.store.UpdateCameraTelemetry(
			cameraID, msg.BatteryPct, msg.BatteryTempC, msg.IsCharging,
			msg.StreamState, msg.OrientationLabel, msg.LiveKbps,
		)
		if msg.StreamGen > 0 {
			h.mu.Lock()
			h.gens[cameraID] = msg.StreamGen
			h.mu.Unlock()
		}
		h.broadcastCameraStatus(cameraID)
	}
}

func (h *Hub) ServeViewer(ctx context.Context, conn *websocket.Conn) {
	c := &clientConn{conn: conn, send: make(chan []byte, 64)}
	h.mu.Lock()
	h.viewers[c] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.mu.Lock()
		delete(h.viewers, c)
		h.mu.Unlock()
		close(c.send)
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}()

	go h.writePump(ctx, c)

	for {
		if _, _, err := conn.Read(ctx); err != nil {
			return
		}
	}
}

func (h *Hub) SendToCamera(cameraID string, msg Envelope) bool {
	b, err := json.Marshal(msg)
	if err != nil {
		return false
	}
	h.mu.RLock()
	c, ok := h.cameras[cameraID]
	h.mu.RUnlock()
	if !ok {
		return false
	}
	select {
	case c.send <- b:
		return true
	default:
		return false
	}
}

func (h *Hub) BroadcastToViewers(msg Envelope) {
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for v := range h.viewers {
		select {
		case v.send <- b:
		default:
		}
	}
}

func (h *Hub) broadcastCameraStatus(cameraID string) {
	cam, err := h.store.GetCameraByID(cameraID)
	if err != nil {
		return
	}
	cam.Online = h.IsCameraOnline(cameraID)
	h.BroadcastToViewers(Envelope{
		Type:      "camera_status",
		CameraID:  cameraID,
		StreamGen: h.CameraStreamGen(cameraID),
		Camera:    cam,
	})
}

func (h *Hub) writePump(ctx context.Context, c *clientConn) {
	pingTicker := time.NewTicker(25 * time.Second)
	defer pingTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-c.send:
			if !ok {
				return
			}
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := c.conn.Write(wctx, websocket.MessageText, msg)
			cancel()
			if err != nil {
				return
			}
		case <-pingTicker.C:
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := c.conn.Ping(pctx)
			cancel()
			if err != nil {
				return
			}
		}
	}
}

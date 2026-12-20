package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid or expired")
)

type CameraSettings struct {
	Resolution      string  `json:"resolution"`       // "480p", "720p", "1080p"
	FPS             int     `json:"fps"`              // 10..30
	BitrateKbps     int     `json:"bitrateKbps"`      // 600..4000
	OrientationMode string  `json:"orientationMode"`  // "auto", "0", "90", "180", "270"
	AudioEnabled    bool    `json:"audioEnabled"`
	AutoFocus       bool    `json:"autoFocus"`
	Zoom            float64 `json:"zoom"`
	Exposure        int     `json:"exposure"`
	Lantern         bool    `json:"lantern"`
	Paused          bool    `json:"paused"`
	// Detection parameters (used in Phase 2+)
	DetectFPS        int        `json:"detectFps"`
	ScoreThreshold   float64    `json:"scoreThreshold"`
	HeightRatioMin   float64    `json:"heightRatioMin"`
	WidthRatioMin    float64    `json:"widthRatioMin"`
	CooldownSec      int        `json:"cooldownSec"`
	ROI              [4]float64 `json:"roi"` // [x1, y1, x2, y2] normalized
}

func DefaultCameraSettings() CameraSettings {
	return CameraSettings{
		Resolution:      "720p",
		FPS:             10,
		BitrateKbps:     1800,
		OrientationMode: "auto",
		AudioEnabled:    true,
		AutoFocus:       true,
		Zoom:            1.0,
		Exposure:        0,
		Lantern:         false,
		DetectFPS:       3,
		ScoreThreshold:  0.45,
		HeightRatioMin:  0.20,
		WidthRatioMin:   0.15,
		CooldownSec:     15,
		ROI:             [4]float64{0, 0, 1, 1},
	}
}

type CameraCapabilities struct {
	DeviceModel    string  `json:"deviceModel,omitempty"`
	AppVersion     string  `json:"appVersion,omitempty"`
	HardwareLevel  string  `json:"hardwareLevel,omitempty"`
	ZoomMin        float64 `json:"zoomMin"`
	ZoomMax        float64 `json:"zoomMax"`
	ExposureMin    int     `json:"exposureMin"`
	ExposureMax    int     `json:"exposureMax"`
	FocalLengthMm  float64 `json:"focalLengthMm,omitempty"`
	SensorHeightMm float64 `json:"sensorHeightMm,omitempty"`
}

type Camera struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	TokenHash      string             `json:"-"`
	Settings       CameraSettings     `json:"settings"`
	Capabilities   CameraCapabilities `json:"capabilities"`
	CreatedAt      time.Time          `json:"createdAt"`
	LastSeenAt     *time.Time         `json:"lastSeenAt,omitempty"`
	BatteryPct     int                `json:"batteryPct"`
	BatteryTempC   float64            `json:"batteryTempC"`
	IsCharging     bool               `json:"isCharging"`
	StreamState    string             `json:"streamState"`
	OrientationLbl string             `json:"orientationLabel"`
	LiveKbps       int64              `json:"liveKbps"`
	Online         bool               `json:"online"`
}

type Event struct {
	ID           string     `json:"id"`
	CameraID     string     `json:"cameraId"`
	CameraName   string     `json:"cameraName,omitempty"`
	TS           time.Time  `json:"ts"`
	Kind         string     `json:"kind"`
	Score        float64    `json:"score"`
	HeightRatio  float64    `json:"heightRatio"`
	EstDistanceM *float64   `json:"estDistanceM,omitempty"`
	BBox         [4]float64 `json:"bbox"`
	TrackID      int        `json:"trackId"`
	PhotoPath    string     `json:"-"`
	ThumbPath    string     `json:"-"`
	ClipPath     string     `json:"-"`
	HasClip      bool       `json:"hasClip"`
	DurationSec  float64    `json:"durationSec"`
	NotifiedAt   *time.Time `json:"notifiedAt,omitempty"`
}

type Store struct {
	db *sql.DB
}

func Open(dsn string) (*Store, error) {
	if dsn != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dsn), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON;`); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS owner (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	password_hash TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
	id_hash TEXT PRIMARY KEY,
	created_at TEXT NOT NULL,
	expires_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS pairing_codes (
	code TEXT PRIMARY KEY,
	expires_at TEXT NOT NULL,
	used_at TEXT
);

CREATE TABLE IF NOT EXISTS cameras (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	token_hash TEXT NOT NULL UNIQUE,
	settings_json TEXT NOT NULL,
	lens_meta_json TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	last_seen_at TEXT,
	battery_pct INTEGER NOT NULL DEFAULT -1,
	battery_temp_c REAL NOT NULL DEFAULT 0,
	is_charging INTEGER NOT NULL DEFAULT 0,
	stream_state TEXT NOT NULL DEFAULT 'OFFLINE',
	orientation_label TEXT NOT NULL DEFAULT 'Auto',
	live_kbps INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS events (
	id TEXT PRIMARY KEY,
	camera_id TEXT NOT NULL,
	ts TEXT NOT NULL,
	kind TEXT NOT NULL,
	score REAL NOT NULL,
	height_ratio REAL NOT NULL,
	est_distance_m REAL,
	bbox_json TEXT NOT NULL,
	track_id INTEGER NOT NULL,
	photo_path TEXT NOT NULL,
	thumb_path TEXT NOT NULL,
	clip_path TEXT NOT NULL DEFAULT '',
	duration_sec REAL NOT NULL DEFAULT 0,
	notified_at TEXT,
	FOREIGN KEY(camera_id) REFERENCES cameras(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_events_camera_ts ON events(camera_id, ts DESC);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// Idempotent schema migrations for existing Phase 1 databases.
	_, _ = s.db.Exec(`ALTER TABLE events ADD COLUMN clip_path TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE events ADD COLUMN duration_sec REAL NOT NULL DEFAULT 0`)
	return nil
}

func (s *Store) EnsureOwner(passwordHash string) error {
	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM owner`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	_, err := s.db.Exec(
		`INSERT INTO owner (id, password_hash, created_at) VALUES (1, ?, ?)`,
		passwordHash, time.Now().UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) SetOwnerPassword(passwordHash string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.Exec(
		`INSERT INTO owner (id, password_hash, created_at) VALUES (1, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET password_hash = excluded.password_hash`,
		passwordHash, now,
	)
	return err
}

func (s *Store) GetOwnerPasswordHash() (string, error) {
	var h string
	err := s.db.QueryRow(`SELECT password_hash FROM owner WHERE id = 1`).Scan(&h)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return h, err
}

func (s *Store) CreateSession(idHash string, expiresAt time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO sessions (id_hash, created_at, expires_at) VALUES (?, ?, ?)`,
		idHash, time.Now().UTC().Format(time.RFC3339), expiresAt.UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) ValidateSession(idHash string) (bool, error) {
	var expStr string
	err := s.db.QueryRow(`SELECT expires_at FROM sessions WHERE id_hash = ?`, idHash).Scan(&expStr)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil || time.Now().UTC().After(exp) {
		_, _ = s.db.Exec(`DELETE FROM sessions WHERE id_hash = ?`, idHash)
		return false, nil
	}
	return true, nil
}

func (s *Store) DeleteSession(idHash string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE id_hash = ?`, idHash)
	return err
}

func (s *Store) CreatePairingCode(code string, expiresAt time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO pairing_codes (code, expires_at) VALUES (?, ?)`,
		code, expiresAt.UTC().Format(time.RFC3339),
	)
	return err
}

func (s *Store) RedeemPairingCode(code, cameraID, name, tokenHash string) (*Camera, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var expStr string
	var usedAt sql.NullString
	err = tx.QueryRow(`SELECT expires_at, used_at FROM pairing_codes WHERE code = ?`, code).Scan(&expStr, &usedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvalid
	}
	if err != nil {
		return nil, err
	}
	if usedAt.Valid {
		return nil, ErrInvalid
	}
	exp, err := time.Parse(time.RFC3339, expStr)
	if err != nil || time.Now().UTC().After(exp) {
		return nil, ErrInvalid
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	if _, err := tx.Exec(`UPDATE pairing_codes SET used_at = ? WHERE code = ?`, nowStr, code); err != nil {
		return nil, err
	}

	def := DefaultCameraSettings()
	settingsBytes, err := json.Marshal(def)
	if err != nil {
		return nil, err
	}
	caps := CameraCapabilities{ZoomMin: 1.0, ZoomMax: 4.0, ExposureMin: -6, ExposureMax: 6}
	capsBytes, err := json.Marshal(caps)
	if err != nil {
		return nil, err
	}

	if _, err := tx.Exec(
		`INSERT INTO cameras (id, name, token_hash, settings_json, lens_meta_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		cameraID, name, tokenHash, string(settingsBytes), string(capsBytes), nowStr,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Camera{
		ID:           cameraID,
		Name:         name,
		TokenHash:    tokenHash,
		Settings:     def,
		Capabilities: caps,
		CreatedAt:    now,
		BatteryPct:   -1,
		StreamState:  "OFFLINE",
	}, nil
}

func (s *Store) GetCameraByTokenHash(tokenHash string) (*Camera, error) {
	row := s.db.QueryRow(cameraSelectSQL+` WHERE token_hash = ?`, tokenHash)
	return scanCamera(row)
}

func (s *Store) GetCameraByID(id string) (*Camera, error) {
	row := s.db.QueryRow(cameraSelectSQL+` WHERE id = ?`, id)
	return scanCamera(row)
}

func (s *Store) ListCameras() ([]Camera, error) {
	rows, err := s.db.Query(cameraSelectSQL + ` ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []Camera
	for rows.Next() {
		c, err := scanCamera(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, *c)
	}
	return list, rows.Err()
}

func (s *Store) RenameCamera(id, name string) error {
	res, err := s.db.Exec(`UPDATE cameras SET name = ? WHERE id = ?`, name, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateCameraSettings(id string, settings CameraSettings) error {
	b, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE cameras SET settings_json = ? WHERE id = ?`, string(b), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateCameraCapabilities(id string, caps CameraCapabilities) error {
	b, err := json.Marshal(caps)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`UPDATE cameras SET lens_meta_json = ? WHERE id = ?`, string(b), id)
	return err
}

func (s *Store) UpdateCameraTelemetry(id string, batPct int, tempC float64, charging bool, streamState, orientLabel string, liveKbps int64) error {
	cInt := 0
	if charging {
		cInt = 1
	}
	_, err := s.db.Exec(
		`UPDATE cameras
		 SET last_seen_at = ?, battery_pct = ?, battery_temp_c = ?, is_charging = ?,
		     stream_state = ?, orientation_label = ?, live_kbps = ?
		 WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339), batPct, tempC, cInt, streamState, orientLabel, liveKbps, id,
	)
	return err
}

func (s *Store) DeleteCamera(id string) error {
	res, err := s.db.Exec(`DELETE FROM cameras WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetCameraStreamState(id, state string) error {
	_, err := s.db.Exec(`UPDATE cameras SET stream_state = ?, live_kbps = 0 WHERE id = ?`, state, id)
	return err
}

func (s *Store) InsertEventIdempotent(ev Event) (bool, error) {
	bboxBytes, err := json.Marshal(ev.BBox)
	if err != nil {
		return false, err
	}
	var dist any
	if ev.EstDistanceM != nil {
		dist = *ev.EstDistanceM
	}
	res, err := s.db.Exec(
		`INSERT OR IGNORE INTO events
		 (id, camera_id, ts, kind, score, height_ratio, est_distance_m, bbox_json, track_id, photo_path, thumb_path, clip_path, duration_sec)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, ev.CameraID, ev.TS.UTC().Format(time.RFC3339), ev.Kind,
		ev.Score, ev.HeightRatio, dist, string(bboxBytes), ev.TrackID,
		ev.PhotoPath, ev.ThumbPath, ev.ClipPath, ev.DurationSec,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) MarkEventNotified(id string, at time.Time) error {
	_, err := s.db.Exec(`UPDATE events SET notified_at = ? WHERE id = ?`, at.UTC().Format(time.RFC3339), id)
	return err
}

func (s *Store) GetEvent(id string) (*Event, error) {
	row := s.db.QueryRow(eventSelectSQL+` WHERE e.id = ?`, id)
	return scanEvent(row)
}

func (s *Store) ListEvents(cameraID, beforeTS string, limit int) ([]Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	query := eventSelectSQL + ` WHERE 1=1`
	var args []any
	if cameraID != "" {
		query += ` AND e.camera_id = ?`
		args = append(args, cameraID)
	}
	if beforeTS != "" {
		query += ` AND e.ts < ?`
		args = append(args, beforeTS)
	}
	query += ` ORDER BY e.ts DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Event
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

func (s *Store) DeleteEvent(id string) (*Event, error) {
	ev, err := s.GetEvent(id)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM events WHERE id = ?`, id); err != nil {
		return nil, err
	}
	return ev, nil
}

func (s *Store) DeleteOldEvents(olderThan time.Time) ([]Event, error) {
	cutoff := olderThan.UTC().Format(time.RFC3339)
	rows, err := s.db.Query(eventSelectSQL+` WHERE e.ts < ?`, cutoff)
	if err != nil {
		return nil, err
	}
	var old []Event
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		old = append(old, *ev)
	}
	_ = rows.Close()
	if len(old) > 0 {
		if _, err := s.db.Exec(`DELETE FROM events WHERE ts < ?`, cutoff); err != nil {
			return nil, err
		}
	}
	return old, nil
}

const eventSelectSQL = `
SELECT e.id, e.camera_id, COALESCE(c.name, e.camera_id), e.ts, e.kind, e.score,
       e.height_ratio, e.est_distance_m, e.bbox_json, e.track_id,
       e.photo_path, e.thumb_path, e.clip_path, e.duration_sec, e.notified_at
FROM events e
LEFT JOIN cameras c ON c.id = e.camera_id`

func scanEvent(sc scanner) (*Event, error) {
	var ev Event
	var tsStr, bboxJSON string
	var dist sql.NullFloat64
	var notifiedStr sql.NullString

	err := sc.Scan(
		&ev.ID, &ev.CameraID, &ev.CameraName, &tsStr, &ev.Kind, &ev.Score,
		&ev.HeightRatio, &dist, &bboxJSON, &ev.TrackID,
		&ev.PhotoPath, &ev.ThumbPath, &ev.ClipPath, &ev.DurationSec, &notifiedStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if t, err := time.Parse(time.RFC3339, tsStr); err == nil {
		ev.TS = t
	}
	if dist.Valid {
		v := dist.Float64
		ev.EstDistanceM = &v
	}
	_ = json.Unmarshal([]byte(bboxJSON), &ev.BBox)
	ev.HasClip = ev.ClipPath != ""
	if notifiedStr.Valid {
		if t, err := time.Parse(time.RFC3339, notifiedStr.String); err == nil {
			ev.NotifiedAt = &t
		}
	}
	return &ev, nil
}

const cameraSelectSQL = `
SELECT id, name, token_hash, settings_json, lens_meta_json, created_at,
       last_seen_at, battery_pct, battery_temp_c, is_charging, stream_state,
       orientation_label, live_kbps
FROM cameras`

type scanner interface {
	Scan(dest ...any) error
}

func scanCamera(sc scanner) (*Camera, error) {
	var c Camera
	var settingsJSON, capsJSON, createdStr string
	var lastSeenStr sql.NullString
	var chargingInt int

	err := sc.Scan(
		&c.ID, &c.Name, &c.TokenHash, &settingsJSON, &capsJSON, &createdStr,
		&lastSeenStr, &c.BatteryPct, &c.BatteryTempC, &chargingInt, &c.StreamState,
		&c.OrientationLbl, &c.LiveKbps,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.IsCharging = chargingInt != 0
	c.Settings = DefaultCameraSettings()
	_ = json.Unmarshal([]byte(settingsJSON), &c.Settings)
	c.Capabilities = CameraCapabilities{ZoomMin: 1.0, ZoomMax: 4.0, ExposureMin: -6, ExposureMax: 6}
	_ = json.Unmarshal([]byte(capsJSON), &c.Capabilities)
	if t, err := time.Parse(time.RFC3339, createdStr); err == nil {
		c.CreatedAt = t
	}
	if lastSeenStr.Valid {
		if t, err := time.Parse(time.RFC3339, lastSeenStr.String); err == nil {
			c.LastSeenAt = &t
		}
	}
	return &c, nil
}

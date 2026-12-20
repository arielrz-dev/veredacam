# Diagramas del Sistema (UML 2.5 y Modelo de Datos) — Veredacam

Versión del software: `v1.1.0`  
Notación: **Mermaid** (compatible con GitHub, VS Code y visores Markdown estándar)

Este documento reúne las vistas estructurales, de datos y de comportamiento de **Veredacam**, reflejando fielmente las tablas SQLite, las clases/estructuras implementadas y los intercambios reales de mensajes entre subsistemas.

---

## 1. Modelo Entidad-Relación (Base de datos SQLite)

La base de datos `veredacam.db` opera en modo `WAL` (`PRAGMA journal_mode=WAL`) con integridad referencial habilitada (`PRAGMA foreign_keys=ON`). Las credenciales del dueño, sesiones y tokens de cámaras nunca se persisten en texto plano.

```mermaid
erDiagram
    OWNER {
        INTEGER id PK "CHECK id = 1 (singleton)"
        TEXT password_hash "Hash argon2id m=64MB t=3 p=2"
        TEXT created_at "RFC3339 UTC"
    }

    SESSIONS {
        TEXT id_hash PK "SHA-256 hex de cookie HttpOnly"
        TEXT created_at "RFC3339 UTC"
        TEXT expires_at "RFC3339 UTC TTL 30 dias"
    }

    PAIRING_CODES {
        TEXT code PK "6 caracteres alfabeto sin ambiguedad"
        TEXT expires_at "RFC3339 UTC TTL 10 min"
        TEXT used_at "Nullable RFC3339 consumo unico"
    }

    CAMERAS {
        TEXT id PK "Formato cam_xxxxxxxx"
        TEXT name "Nombre legible editable"
        TEXT token_hash UK "SHA-256 hex de token 32 bytes"
        TEXT settings_json "JSON de CameraSettings y ROI"
        TEXT lens_meta_json "JSON de CameraCapabilities"
        TEXT created_at "RFC3339 UTC"
        TEXT last_seen_at "Nullable RFC3339"
        INTEGER battery_pct "0..100 o -1 si desconocido"
        REAL battery_temp_c "Temperatura bateria en Celsius"
        INTEGER is_charging "Booleano 0 o 1"
        TEXT stream_state "OFFLINE STREAMING PAUSED etc"
        TEXT orientation_label "Auto Vertical Horizontal"
        INTEGER live_kbps "Bitrate en vivo reportado"
    }

    EVENTS {
        TEXT id PK "UUID v4 generado por detector"
        TEXT camera_id FK "Referencias cameras.id CASCADE"
        TEXT ts "RFC3339 UTC"
        TEXT kind "person_close"
        REAL score "Confianza YOLOX 0.0..1.0"
        REAL height_ratio "Alto bbox normalizado"
        REAL est_distance_m "Nullable distancia estimada"
        TEXT bbox_json "JSON x1 y1 x2 y2 normalizado"
        INTEGER track_id "ID de IoUTracker"
        TEXT photo_path "Ruta absoluta JPG mejor cuadro"
        TEXT thumb_path "Ruta absoluta miniatura 320px"
        TEXT clip_path "Ruta absoluta MP4 remuxado"
        REAL duration_sec "Duracion clip en segundos"
        TEXT notified_at "Nullable timestamp envio Telegram"
    }

    CAMERAS ||--o{ EVENTS : "genera (ON DELETE CASCADE)"
```

### Notas de diseño del esquema
- **Singleton `owner`:** la restricción `CHECK (id = 1)` garantiza a nivel de motor SQLite un modelo de propietario único por instancia local.
- **Índice compuesto:** `CREATE INDEX idx_events_camera_ts ON events(camera_id, ts DESC)` optimiza el paginado por cursor (`before`) y el filtrado por cámara en `GET /api/events`.
- **Idempotencia:** la clave primaria `events.id` permite usar `INSERT OR IGNORE` en `InsertEventIdempotent`, absorbiendo reintentos del detector sin duplicar registros ni alertas.
- **JSON embebido:** `settings_json` y `lens_meta_json` agrupan atributos de configuración y telemetría óptica de baja cardinalidad que se leen y actualizan de forma atómica con la cámara.

---

## 2. Diagramas de Secuencia (Flujos de Mensajes)

### 2.1 Emparejamiento por código QR y autenticación de stream RTSP

```mermaid
sequenceDiagram
    autonumber
    actor Owner as Dueno (Visor PC)
    participant Go as Servidor Go (:8080)
    participant DB as SQLite (WAL)
    participant App as App Android (Kotlin)
    participant KS as Android Keystore
    participant MTX as MediaMTX (:8554)

    Owner->>Go: POST /api/pairing-codes (Cookie sesion)
    Go->>DB: INSERT pairing_codes (code 6 chars, TTL 10m)
    Go-->>Owner: 201 Created {code, serverUrl, qrDataUrl PNG}

    Owner->>App: Escanea codigo QR con camara (ZXing offline)
    App->>Go: POST /api/cameras/pair {code, name}
    Go->>DB: Transaccion: valida expiracion, marca used_at, INSERT cameras (token_hash SHA-256)
    Go-->>Owner: WS /ws/viewer -> {type: "camera_status", camera}
    Go-->>App: 200 OK {cameraId, token, rtspUrl, wsUrl, settings}

    App->>KS: Cifra token con AES-256-GCM y guarda credenciales

    par Canal de control bidireccional
        App->>Go: GET /ws/camera (Authorization: Bearer token)
        Go->>DB: Busca camara por SHA-256(token)
        Go-->>App: 101 Switching Protocols + {type: "camera_settings", settings}
        App->>Go: {type: "hello", capabilities, battery, streamState, streamGen}
    and Publicacion de video y audio (solo saliente)
        App->>MTX: RTSP ANNOUNCE/RECORD rtsp://IP:8554/cam/{cameraId} (user=cameraId, pass=token)
        MTX->>Go: POST /internal/mediamtx-auth (127.0.0.1) {action: "publish", path, user, password}
        Go->>DB: Valida SHA-256(password) == token_hash y path == cam/{cameraId}
        Go-->>MTX: 200 OK
        MTX-->>App: 200 OK (stream H.264 + Opus activo)
    end
```

### 2.2 Visualización en vivo WebRTC/WHEP y reconexión rápida ante rotación

```mermaid
sequenceDiagram
    autonumber
    participant App as CameraSpikeService (Android)
    participant MTX as MediaMTX (:8554 / :8889)
    participant Go as Servidor Go (:8080)
    participant Tile as CameraTile (Navegador PC)

    Tile->>Go: POST /whep/{cameraId} (SDP Offer + Cookie sesion)
    Go->>MTX: Proxy interno POST 127.0.0.1:8889/cam/{cameraId}/whep
    MTX->>Go: POST /internal/mediamtx-auth {action: "read", ip: "127.0.0.1"}
    Go-->>MTX: 200 OK
    MTX-->>Go: 201 Created (SDP Answer)
    Go-->>Tile: 201 Created (SDP Answer)
    MTX-->>Tile: Media WebRTC (DTLS-SRTP UDP :8189, ~300ms latencia)

    Note over App: El usuario gira fisicamente el telefono (OrientationEventListener debounce 900ms)
    App->>App: Incrementa streamGeneration (N -> N+1)
    App->>MTX: Detiene RtspStream anterior (callbacks viejos de gen N son ignorados)
    App->>App: Reconfigura Camera2Source + setOrientationConfig(rotacion, isPortrait)
    App->>MTX: Inicia nuevo RtspStream (gen N+1)
    MTX-->>App: onConnectionSuccess (gen N+1)
    App->>Go: WS /ws/camera -> {type: "stream_online", streamGen: N+1, orientationLabel}
    Go->>Tile: WS /ws/viewer -> {type: "camera_status", streamGen: N+1, camera}
    Note over Tile: Detecta streamGen mayor al actual y renegocia WHEP en ~150ms
    Tile->>Go: POST /whep/{cameraId} (nuevo SDP Offer)
    Go->>MTX: Proxy WHEP
    MTX-->>Tile: Nuevo SDP Answer + video reencuadrado sin estiramiento
```

### 2.3 Controles remotos en caliente y modo Standby (`pause`)

```mermaid
sequenceDiagram
    autonumber
    actor Owner as Dueno (Visor PC)
    participant Tile as CameraTile (JS)
    participant Go as Servidor Go
    participant DB as SQLite
    participant App as CameraSpikeService (Android)

    Owner->>Tile: Mueve slider Zoom / Brillo o pulsa Linterna / Pausar
    Tile->>Go: POST /api/cameras/{id}/control {action, value}
    Go->>DB: Actualiza campo correspondiente en settings_json
    Go->>App: WS /ws/camera -> {type: "camera_control", control: {action, value}}
    Go->>Tile: WS /ws/viewer -> {type: "camera_status", camera}
    Go-->>Tile: 200 OK {ok: true, delivered: true}

    alt action es zoom / exposure / lantern / autofocus
        App->>App: Aplica cambio en vivo sobre Camera2Source sin cortar RTSP
    else action es pause (value = true)
        App->>App: Detiene RtspStream y libera sensor/encoder (mantiene WS vivo)
        App->>Go: {type: "heartbeat", streamState: "PAUSED", liveKbps: 0}
        Go->>Tile: {type: "camera_status", camera con streamState: "PAUSED"}
    else action es pause (value = false)
        App->>App: Reinicia RtspStream e incrementa streamGeneration
        App->>Go: {type: "stream_online", streamState: "STREAMING", streamGen: N+1}
        Go->>Tile: {type: "camera_status", camera con streamState: "STREAMING"}
    end
```

### 2.4 Detección de personas, grabación con pre-buffer de 5 s e ingesta idempotente

```mermaid
sequenceDiagram
    autonumber
    participant MTX as MediaMTX (127.0.0.1:8554)
    participant Worker as CameraWorker (Python)
    participant Ring as PreBufferRing (RAM 5s)
    participant Pipe as MotionGate + YOLOX + EventPipeline
    participant Disk as Disco PC (Desktop/grabaciones_camara_v1)
    participant Go as Servidor Go (:8080)
    participant Tile as Visor Web
    participant TG as Telegram API (Opcional)

    loop Cada paquete demuxado RTSP TCP
        MTX-->>Worker: Paquete raw H.264 / Opus
        Worker->>Ring: push(BufferedPacket) recorta en frontera keyframe IDR
        alt Toca muestreo de inferencia (3 fps)
            Worker->>Pipe: should_infer(frame_rgb) [MotionGate 64x36]
            opt Movimiento detectado o heartbeat 2s
                Pipe->>Pipe: YoloxPersonDetector.detect(frame_rgb) [ONNX CPU]
                Pipe->>Pipe: EventPipeline.step() [ROI + ProximityRule + IoUTracker + 2/3 hits]
                opt Evento confirmado (started_event = true)
                    Worker->>Ring: snapshot_from_keyframe() [ultimos 5s H.264+Opus]
                    Worker->>Worker: Acumula paquetes post-evento (15s, ext hasta 30s)
                end
                opt Ventana de grabacion cerrada (finished_event)
                    Worker->>Disk: Guarda mejor captura JPG (mayor score * height_ratio)
                    Worker->>Disk: write_mp4_remux() -> .tmp.mp4 -> rename atomico .mp4 (faststart)
                    Worker->>Go: POST /internal/events (X-Detector-Secret, eventId UUID)
                    Go->>Go: Genera miniatura 320px + INSERT OR IGNORE en SQLite
                    Go->>Tile: WS /ws/viewer -> {type: "event_new", event}
                    opt Telegram configurado
                        Go--)TG: sendPhoto asincrono + actualiza notified_at
                    end
                    Go-->>Worker: 201 Created {ok: true, deduped: false}
                end
            end
        end
    end
```

---

## 3. Diagramas de Clases y Estructuras por Subsistema

### 3.1 Subsistema Android (`android-camera/app/src/main/java/ar/veredacam`)

```mermaid
classDiagram
    direction TB

    class MainActivity {
        +onCreate(savedInstanceState)
        -requestPermissionsIfNeeded()
        -launchQrScanner()
    }

    class CameraSpikeService {
        -rtspStream: RtspStream
        -controlWs: ControlWsClient
        -wakeLock: PowerManager.WakeLock
        -wifiLock: WifiManager.WifiLock
        -streamGeneration: Long
        -remoteSettings: RemoteCameraSettings
        -isThermallyThrottled: Boolean
        -isThermallyPaused: Boolean
        -isRemotePaused: Boolean
        +onStartCommand(intent, flags, startId): Int
        +onDestroy()
        +onSettingsReceived(settings: RemoteCameraSettings)
        +onControlCommand(action: String, value: Any?)
        -startStreaming()
        -restartStreamingWithSettings()
        -applyThermalPolicy(tempC: Double)
        -createConnectChecker(gen: Long)
    }

    class ControlWsCallbacks {
        <<interface>>
        +onConnected()
        +onDisconnected()
        +onSettingsReceived(settings: RemoteCameraSettings)
        +onControlCommand(action: String, value: Any?)
    }

    class ControlWsClient {
        -httpClient: OkHttpClient
        -webSocket: WebSocket?
        -retryDelayMs: Long
        +pair(serverUrl: String, code: String, name: String): PairedCredentials
        +connect(wsUrl: String, token: String)
        +sendHello(payload: JSONObject)
        +sendHeartbeat(payload: JSONObject)
        +sendStreamOnline(payload: JSONObject)
        +close()
    }

    class RemoteCameraSettings {
        +resolution: String
        +fps: Int
        +bitrateKbps: Int
        +orientationMode: String
        +audioEnabled: Boolean
        +autoFocus: Boolean
        +zoom: Float
        +exposure: Int
        +lantern: Boolean
        +paused: Boolean
    }

    class CameraCredentialsStore {
        <<object>>
        +save(context: Context, creds: PairedCredentials)
        +load(context: Context): PairedCredentials?
        +clear(context: Context)
    }

    class PairedCredentials {
        +cameraId: String
        +name: String
        +token: String
        +rtspUrl: String
        +wsUrl: String
    }

    class HardwareProbe {
        <<object>>
        +probeCamera(context: Context): CameraHardwareInfo
        +readBattery(context: Context): BatteryTelemetry
    }

    class BatteryTelemetry {
        +levelPct: Int
        +tempC: Double
        +isCharging: Boolean
    }

    class CameraHardwareInfo {
        +deviceModel: String
        +hardwareLevel: String
        +focalLengthMm: Float
        +sensorHeightMm: Float
        +zoomMin: Float
        +zoomMax: Float
    }

    class SpikeState {
        <<object>>
        +state: StateFlow~SpikeSnapshot~
        +update(transform)
    }

    class SpikeSnapshot {
        +status: StreamStatus
        +batteryPct: Int
        +batteryTempC: Double
        +liveKbps: Long
        +orientationLabel: String
        +lastError: String?
    }

    class StreamStatus {
        <<enumeration>>
        IDLE
        CONNECTING
        STREAMING
        RECONNECTING
        PAUSED
        THERMAL_THROTTLED
        THERMAL_PAUSED
        ERROR
    }

    class BootReceiver {
        +onReceive(context: Context, intent: Intent)
    }

    CameraSpikeService ..|> ControlWsCallbacks
    CameraSpikeService --> ControlWsClient : usa
    CameraSpikeService --> RemoteCameraSettings : aplica
    CameraSpikeService --> CameraCredentialsStore : carga token
    CameraSpikeService --> HardwareProbe : sondea HW y bateria
    CameraSpikeService --> SpikeState : publica estado
    MainActivity --> SpikeState : observa UI
    MainActivity --> CameraSpikeService : inicia y detiene
    MainActivity --> CameraCredentialsStore : lee y guarda
    BootReceiver --> CameraSpikeService : autoarranque
    CameraCredentialsStore ..> PairedCredentials : serializa
    HardwareProbe ..> BatteryTelemetry : retorna
    HardwareProbe ..> CameraHardwareInfo : retorna
    SpikeState *-- SpikeSnapshot
    SpikeSnapshot --> StreamStatus
```

### 3.2 Subsistema Servidor de Control Go (`server/internal/`)

```mermaid
classDiagram
    direction TB

    class Server {
        -cfg: Config
        -store: Store
        -hub: Hub
        -tg: TelegramNotifier
        -loginLimiter: RateLimiter
        -pairLimiter: RateLimiter
        -whepProxy: ReverseProxy
        +Handler(): http.Handler
        -handleLogin(w, r)
        -handleCreatePairingCode(w, r)
        -handleRedeemPairingCode(w, r)
        -handleUpdateCameraSettings(w, r)
        -handleCameraControl(w, r)
        -handleWHEPProxy(w, r)
        -handleMediaMTXAuth(w, r)
        -handleDetectorConfig(w, r)
        -handleInternalEvent(w, r)
    }

    class Config {
        +ListenAddr: String
        +DataDir: String
        +RecordingsDir: String
        +MediaMTXRTSPHost: String
        +MediaMTXRTSPPort: String
        +MediaMTXWHEPURL: String
        +DetectorSecret: String
        +AllowedOrigins: String[]
        +CookieSecure: Boolean
        +RetentionDays: Int
    }

    class Store {
        -db: sql.DB
        +Open(dsn: String): Store
        +EnsureOwner(passwordHash: String)
        +CreateSession(idHash: String, expiresAt: Time)
        +ValidateSession(idHash: String): Boolean
        +CreatePairingCode(code: String, expiresAt: Time)
        +RedeemPairingCode(code, camID, name, tokenHash): Camera
        +ListCameras(): Camera[]
        +UpdateCameraSettings(id: String, st: CameraSettings)
        +UpdateCameraTelemetry(id, pct, temp, charging, state, orient, kbps)
        +InsertEventIdempotent(ev: Event): Boolean
        +ListEvents(camID, before, limit): Event[]
        +PruneOldEvents(olderThan: Time): Event[]
    }

    class Hub {
        -store: Store
        -cameras: Map~String, clientConn~
        -viewers: Set~clientConn~
        -gens: Map~String, Int64~
        +ServeCamera(ctx, cameraID, conn)
        +ServeViewer(ctx, conn)
        +SendToCamera(cameraID, msg: Envelope): Boolean
        +BroadcastToViewers(msg: Envelope)
        +IsCameraOnline(cameraID: String): Boolean
        +CameraStreamGen(cameraID: String): Int64
    }

    class Envelope {
        +Type: String
        +CameraID: String
        +StreamGen: Int64
        +Settings: CameraSettings?
        +Control: ControlCommand?
        +Camera: Camera?
        +Event: Event?
    }

    class ControlCommand {
        +Action: String
        +Value: Any
    }

    class Camera {
        +ID: String
        +Name: String
        +Settings: CameraSettings
        +Capabilities: CameraCapabilities
        +BatteryPct: Int
        +BatteryTempC: Float64
        +StreamState: String
        +Online: Boolean
    }

    class CameraSettings {
        +Resolution: String
        +FPS: Int
        +BitrateKbps: Int
        +OrientationMode: String
        +Zoom: Float64
        +Exposure: Int
        +Lantern: Boolean
        +Paused: Boolean
        +ROI: Float64[4]
        +ScoreThreshold: Float64
        +CooldownSec: Int
    }

    class Event {
        +ID: String
        +CameraID: String
        +TS: Time
        +Kind: String
        +Score: Float64
        +BBox: Float64[4]
        +HasClip: Boolean
        +DurationSec: Float64
    }

    class RateLimiter {
        -max: Int
        -window: Duration
        +Allow(key: String): Boolean
    }

    class TelegramNotifier {
        -botToken: String
        -chatID: String
        +Enabled(): Boolean
        +SendPhotoAsync(path, caption, onSent)
    }

    Server --> Config
    Server --> Store
    Server --> Hub
    Server --> RateLimiter
    Server --> TelegramNotifier
    Hub --> Store
    Hub ..> Envelope
    Envelope --> ControlCommand
    Store ..> Camera
    Store ..> Event
    Camera *-- CameraSettings
```

### 3.3 Subsistema Detector de Personas y Grabador Python (`detector/`)

```mermaid
classDiagram
    direction TB

    class CameraWorker {
        -camera_id: str
        -rtsp_url: str
        -detector: YoloxPersonDetector
        -motion_gate: MotionGate
        -pipeline: EventPipeline
        -prebuffer: PreBufferRing
        -recording_packets: list~BufferedPacket~
        +run()
        +update_camera(cam_cfg: dict)
        +stop()
        -_finalize_event(ev: ActiveEventState)
        -_post_event(payload: dict)
    }

    class YoloxPersonDetector {
        -session: InferenceSession
        -input_size: tuple~int, int~
        -score_threshold: float
        +detect(rgb_frame: ndarray): list~Detection~
        -_preprocess(rgb_frame): tuple
        -_postprocess(outputs, ratio): list~Detection~
    }

    class MotionGate {
        +threshold: float
        +heartbeat_sec: float
        -_prev: ndarray
        +should_infer(rgb_frame: ndarray, now_ts: float): bool
    }

    class EventPipeline {
        +cfg: DetectorConfig
        +rule: ProximityRule
        +tracker: IoUTracker
        +active_event: ActiveEventState
        +update_config(cfg: DetectorConfig)
        +step(detections, now_ts, frame_rgb): PipelineOutput
    }

    class DetectorConfig {
        +roi: tuple~float, float, float, float~
        +score_threshold: float
        +height_ratio_min: float
        +width_ratio_min: float
        +confirm_hits: int
        +confirm_window: int
        +cooldown_sec: float
        +max_events_per_hour: int
        +post_record_sec: float
        +max_clip_sec: float
    }

    class ProximityRule {
        +filter(detections: list~Detection~, cfg: DetectorConfig): list~Detection~
    }

    class IoUTracker {
        +iou_threshold: float
        +ttl_sec: float
        -_tracks: dict~int, _Track~
        +update(detections, now_ts): list~tuple~
    }

    class Detection {
        +x1: float
        +y1: float
        +x2: float
        +y2: float
        +score: float
        +width_ratio(): float
        +height_ratio(): float
    }

    class ActiveEventState {
        +started_ts: float
        +end_ts: float
        +track_id: int
        +best_detection: Detection
        +best_quality: float
        +best_frame: ndarray
    }

    class PreBufferRing {
        +max_seconds: float
        -_packets: deque~BufferedPacket~
        +push(pkt: BufferedPacket)
        +snapshot_from_keyframe(): list~BufferedPacket~
        +clear()
    }

    class BufferedPacket {
        +is_video: bool
        +is_keyframe: bool
        +wall_ts: float
        +pts: int
        +dts: int
        +time_base: Fraction
        +data: bytes
    }

    CameraWorker --> YoloxPersonDetector : ejecuta inferencia
    CameraWorker --> MotionGate : filtra reposo
    CameraWorker --> EventPipeline : decide eventos
    CameraWorker --> PreBufferRing : retiene 5s H.264/Opus
    EventPipeline *-- DetectorConfig
    EventPipeline *-- ProximityRule
    EventPipeline *-- IoUTracker
    EventPipeline o-- ActiveEventState
    YoloxPersonDetector ..> Detection : produce
    PreBufferRing *-- BufferedPacket
```

### 3.4 Subsistema Visor Web (`viewer/app.js`)

```mermaid
classDiagram
    direction TB

    class ViewerAppState {
        +cameras: Map~String, CameraTile~
        +ws: WebSocket
        +activeTab: String
        +gridLayout: String
        +initSession()
        +connectViewerWS()
        +syncCameras()
        +loadEvents()
        +openPairingModal()
    }

    class CameraTile {
        +camera: Object
        +pc: RTCPeerConnection
        +lastStreamGen: Number
        +roiEditing: Boolean
        +el: HTMLElement
        +update(cam: Object, streamGen: Number)
        +connectWHEP()
        +disconnectWHEP()
        +sendControl(action: String, value: Any)
        +patchSettings(patch: Object)
        +setupRoiEditor()
        +takeLocalSnapshot()
        +destroy()
    }

    ViewerAppState "1" *-- "0..*" CameraTile : administra tiles aislados
```

---

## 4. Diagrama de Estados del Servicio Android (`StreamStatus`)

El servicio en primer plano `CameraSpikeService` modela explícitamente los estados de red, ahorro energético remoto y protección térmica para operar 24/7 sin intervención manual.

```mermaid
stateDiagram-v2
    [*] --> IDLE : Servicio creado

    IDLE --> CONNECTING : Usuario pulsa Iniciar o BootReceiver
    CONNECTING --> STREAMING : RTSP onConnectionSuccess
    CONNECTING --> RECONNECTING : Error de red o timeout
    CONNECTING --> ERROR : Error fatal de permisos o credenciales

    STREAMING --> RECONNECTING : Perdida Wi-Fi o desconexion RTSP
    STREAMING --> CONNECTING : Rotacion fisica o cambio resolucion/FPS (streamGen++)
    STREAMING --> PAUSED : Comando remoto pause=true (Standby)
    STREAMING --> THERMAL_THROTTLED : Bateria >= 40 C (baja a 6fps y 50% bitrate)

    THERMAL_THROTTLED --> STREAMING : Bateria <= 38 C (restaura perfil normal)
    THERMAL_THROTTLED --> THERMAL_PAUSED : Bateria >= 44 C (proteccion critica)
    THERMAL_THROTTLED --> PAUSED : Comando remoto pause=true

    THERMAL_PAUSED --> STREAMING : Bateria <= 39 C (reanuda automaticamente)
    THERMAL_PAUSED --> PAUSED : Comando remoto pause=true

    RECONNECTING --> CONNECTING : Backoff exponencial (1s -> 2s -> ... -> 30s)
    RECONNECTING --> PAUSED : Comando remoto pause=true

    PAUSED --> CONNECTING : Comando remoto pause=false (despierta camara)

    STREAMING --> IDLE : Usuario pulsa Detener
    PAUSED --> IDLE : Usuario pulsa Detener
    RECONNECTING --> IDLE : Usuario pulsa Detener
    ERROR --> IDLE : Reconfigurar o desvincular
```

---

## Referencias cruzadas
- Arquitectura general y vista de despliegue: [`ARQUITECTURA.md`](ARQUITECTURA.md)
- Justificación de decisiones de diseño: [`ADR.md`](ADR.md)
- Contratos HTTP, WebSocket y esquemas JSON exactos: [`API_Y_PROTOCOLOS.md`](API_Y_PROTOCOLOS.md)
- Manual de operación, configuración y reporte de pruebas: [`MANUAL_OPERACION_Y_PRUEBAS.md`](MANUAL_OPERACION_Y_PRUEBAS.md)

# Especificación de API, WebSockets y Protocolos — Veredacam

Versión del software: `v1.1.0`  
Base URL por defecto (LAN): `http://<IP_LAN_PC>:8080`  
Base URL interna (loopback): `http://127.0.0.1:8080`

Este documento especifica todos los contratos de comunicación expuestos y consumidos por el servidor de control Go (`server/internal/api/api.go`, `server/internal/ws/hub.go`), el broker multimedia MediaMTX y el detector Python.

---

## 1. Políticas transversales de seguridad y formato

### 1.1 Cabeceras HTTP de seguridad
Todas las respuestas HTTP del servidor incluyen automáticamente:
- `X-Content-Type-Options: nosniff`
- `X-Frame-Options: DENY`
- `Referrer-Policy: no-referrer`
- `Content-Type: application/json; charset=utf-8` (en endpoints JSON)

### 1.2 Mecanismos de autenticación

| Mecanismo | Aplica a | Detalle técnico |
| --- | --- | --- |
| **Cookie de sesión** | Visor web (`/api/*`, `/ws/viewer`, `/whep/*`) | Cookie `veredacam_session` (`HttpOnly`, `SameSite=Strict`, `Secure` configurable), TTL 30 días. Token CSPRNG de 32 bytes almacenado como `SHA-256` en tabla `sessions`. |
| **Bearer Token de cámara** | App Android (`/ws/camera`) | Header `Authorization: Bearer <token_hex_64>`. Token de 32 bytes cifrado en Android Keystore (`AES-256-GCM`) y verificado contra `cameras.token_hash` (`SHA-256`). |
| **Credenciales RTSP** | App Android -> MediaMTX (`:8554`) | URL `rtsp://<cameraId>:<token>@<IP_LAN>:8554/cam/<cameraId>`. MediaMTX delega la validación en `POST /internal/mediamtx-auth`. |
| **Loopback + Secreto** | Detector Python (`/internal/detector/*`, `/internal/events`) | Exige origen `127.0.0.1` o `::1` más header `X-Detector-Secret` comparado con `subtle.ConstantTimeCompare`. |
| **Validación `Origin`** | WebSocket del visor (`/ws/viewer`) | Valida estrictamente el header `Origin` contra la lista `AllowedOrigins` (`localhost`, `127.0.0.1`, IP LAN autodetectada e IP Tailscale si aplica). |

### 1.3 Límites de tasa (Rate Limiting) y errores
- `POST /api/auth/login`: máximo **5 intentos por minuto por IP** (ventana deslizante). Exceso retorna `429 Too Many Requests`.
- `POST /api/cameras/pair`: máximo **10 intentos por minuto por IP**. Exceso retorna `429 Too Many Requests`.
- Formato uniforme de error JSON:
```json
{
  "error": "descripcion legible del error"
}
```

---

## 2. Resumen de endpoints HTTP/REST

| Método | Ruta | Autenticación | Descripción |
| --- | --- | --- | --- |
| `GET` | `/healthz` | Pública | Verificación de estado del servidor |
| `POST` | `/api/auth/login` | Pública (rate limit) | Inicia sesión de dueño (`argon2id`) y emite cookie |
| `POST` | `/api/auth/logout` | Cookie sesión | Revoca sesión en SQLite y limpia cookie |
| `GET` | `/api/auth/me` | Cookie sesión | Verifica sesión activa y devuelve `lanHost` |
| `POST` | `/api/pairing-codes` | Cookie sesión | Genera código de 6 caracteres + PNG QR offline (TTL 10 min) |
| `POST` | `/api/cameras/pair` | Pública (rate limit) | Canjea código de un solo uso y registra la cámara |
| `GET` | `/api/cameras` | Cookie sesión | Lista todas las cámaras con telemetría, estado y ajustes |
| `PATCH` | `/api/cameras/{id}` | Cookie sesión | Renombra una cámara (1–64 caracteres) |
| `PATCH` | `/api/cameras/{id}/settings` | Cookie sesión | Actualiza ajustes de video, detección y ROI; sincroniza por WS |
| `POST` | `/api/cameras/{id}/control` | Cookie sesión | Envía comando de control inmediato (`zoom`, `exposure`, `lantern`, `autofocus`, `pause`, `soft_restart`) |
| `DELETE` | `/api/cameras/{id}` | Cookie sesión | Elimina cámara (en cascada sus eventos) y notifica a visores |
| `GET` | `/api/events` | Cookie sesión | Lista paginada de eventos/grabaciones (`camera`, `before`, `limit`) |
| `GET` | `/api/events/{id}/photo` | Cookie sesión | Sirve imagen JPEG completa del mejor cuadro detectado |
| `GET` | `/api/events/{id}/thumb` | Cookie sesión | Sirve miniatura JPEG de 320 px de ancho |
| `GET` | `/api/events/{id}/clip` | Cookie sesión | Sirve video `video/mp4` con soporte de rangos (`http.ServeFile`) |
| `DELETE` | `/api/events/{id}` | Cookie sesión | Elimina registro en SQLite y archivos `.jpg`, miniatura y `.mp4` |
| `ANY` | `/whep/{cameraId}[/{sessionId}]` | Cookie sesión | Proxy autenticado hacia MediaMTX `127.0.0.1:8889/cam/{cameraId}/whep` |
| `GET` | `/ws/camera` | Bearer Token | Canal WebSocket bidireccional con celular Android |
| `GET` | `/ws/viewer` | Cookie + `Origin` | Canal WebSocket push hacia navegadores del monitor |
| `POST` | `/internal/mediamtx-auth` | Solo loopback | Hook de autorización de MediaMTX (`publish` / `read`) |
| `GET` | `/internal/detector/config` | Loopback + Secret | Entrega lista de cámaras, URLs RTSP locales y ajustes al detector |
| `POST` | `/internal/events` | Loopback + Secret | Registra evento de detección de forma idempotente por `eventId` |

---

## 3. Especificación detallada de endpoints

### 3.1 Salud y Autenticación

#### `GET /healthz`
- **Respuesta `200 OK`:**
```json
{
  "ok": true,
  "ts": "2026-12-19T23:45:00Z"
}
```

#### `POST /api/auth/login`
- **Request:**
```json
{
  "password": "mi-clave-segura"
}
```
- **Respuestas:**
  - `200 OK`: `{"ok": true}` + `Set-Cookie: veredacam_session=...; HttpOnly; SameSite=Strict; Path=/`
  - `400 Bad Request`: JSON inválido.
  - `401 Unauthorized`: credenciales inválidas.
  - `429 Too Many Requests`: límite de 5 intentos/min excedido.

#### `GET /api/auth/me`
- **Respuesta `200 OK`:**
```json
{
  "authenticated": true,
  "lanHost": "192.168.1.40"
}
```

---

### 3.2 Emparejamiento por QR

#### `POST /api/pairing-codes`
Genera un código de 6 caracteres sin caracteres ambiguos (`ABCDEFGHJKLMNPQRSTUVWXYZ23456789`), válido por 10 minutos, y renderiza el PNG del QR en memoria en el servidor sin servicios externos.

- **Payload embebido dentro del código QR:**
```json
{
  "v": 1,
  "serverUrl": "http://192.168.1.40:8080",
  "code": "K7M9P2"
}
```
- **Respuesta `201 Created`:**
```json
{
  "code": "K7M9P2",
  "expiresAt": "2026-12-19T23:55:00Z",
  "serverUrl": "http://192.168.1.40:8080",
  "qrDataUrl": "data:image/png;base64,iVBORw0KGgo..."
}
```

#### `POST /api/cameras/pair`
Canjea el código de un solo uso dentro de una transacción SQLite atómica.

- **Request:**
```json
{
  "code": "K7M9P2",
  "name": "Vereda Frente (TCL)"
}
```
- **Respuesta `200 OK`:**
```json
{
  "cameraId": "cam_a1b2c3d4",
  "name": "Vereda Frente (TCL)",
  "token": "9f8e7d6c5b4a...64_caracteres_hex...",
  "rtspUrl": "rtsp://192.168.1.40:8554/cam/cam_a1b2c3d4",
  "wsUrl": "ws://192.168.1.40:8080/ws/camera",
  "settings": {
    "resolution": "720p",
    "fps": 10,
    "bitrateKbps": 1800,
    "orientationMode": "auto",
    "audioEnabled": true,
    "autoFocus": true,
    "zoom": 1.0,
    "exposure": 0,
    "lantern": false,
    "paused": false,
    "detectFps": 3,
    "scoreThreshold": 0.45,
    "heightRatioMin": 0.2,
    "widthRatioMin": 0.15,
    "cooldownSec": 15,
    "roi": [0, 0, 1, 1]
  }
}
```
- **Errores:** `400` (código no tiene 6 caracteres), `401` (código inexistente, usado o expirado), `429` (rate limit).

---

### 3.3 Gestión de cámaras, ajustes y controles remotos

#### `GET /api/cameras`
- **Respuesta `200 OK`:**
```json
{
  "cameras": [
    {
      "id": "cam_a1b2c3d4",
      "name": "Vereda Frente (TCL)",
      "settings": { "...": "..." },
      "capabilities": {
        "deviceModel": "TCL 6159A",
        "appVersion": "1.1.0",
        "hardwareLevel": "LEVEL_3",
        "zoomMin": 1.0,
        "zoomMax": 4.0,
        "exposureMin": -12,
        "exposureMax": 12,
        "focalLengthMm": 4.25,
        "sensorHeightMm": 3.45
      },
      "createdAt": "2026-12-19T20:00:00Z",
      "lastSeenAt": "2026-12-19T23:50:12Z",
      "batteryPct": 85,
      "batteryTempC": 34.2,
      "isCharging": true,
      "streamState": "STREAMING",
      "orientationLabel": "Horizontal (izq)",
      "liveKbps": 1780,
      "online": true
    }
  ]
}
```

#### `PATCH /api/cameras/{id}/settings`
Aplica un parche parcial (`JSON object`) sobre `CameraSettings`, persiste en SQLite, envía `camera_settings` por `/ws/camera` y difunde `camera_status` a todos los visores.

| Campo | Tipo | Rango / Valores válidos | Efecto adicional |
| --- | --- | --- | --- |
| `resolution` | `string` | `"480p"`, `"720p"`, `"1080p"` | Ajusta bitrate por defecto (`900`, `1800`, `3000` kbps) salvo override explícito |
| `fps` | `int` | `5` .. `30` | Reinicia encoder en cámara |
| `bitrateKbps` | `int` | `400` .. `6000` | Controla ancho de banda H.264 |
| `orientationMode` | `string` | `"auto"`, `"0"`, `"90"`, `"180"`, `"270"` | Reconfigura rotación del encoder y notifica `streamGen` |
| `audioEnabled` | `bool` | `true` / `false` | Activa/silencia micrófono en el stream |
| `autoFocus` | `bool` | `true` / `false` | Autofoco continuo vs foco fijo |
| `zoom` | `float` | `1.0` .. `10.0` | Acotado por `capabilities.zoomMax` en el dispositivo |
| `exposure` | `int` | `-24` .. `24` | Compensación EV (útil de noche) |
| `lantern` | `bool` | `true` / `false` | Flash LED trasero |
| `detectFps` | `int` | `1` .. `10` | Frecuencia de muestreo del detector Python |
| `scoreThreshold` | `float` | `0.20` .. `0.90` | Umbral mínimo de confianza YOLOX |
| `heightRatioMin` | `float` | `0.05` .. `0.95` | Alto mínimo del bounding box normalizado |
| `widthRatioMin` | `float` | `0.05` .. `0.95` | Ancho mínimo del bounding box normalizado |
| `cooldownSec` | `int` | `3` .. `300` | Enfriamiento mínimo entre eventos |
| `roi` | `float[4]` | `[x1, y1, x2, y2]` en `[0,1]` con `x2>x1`, `y2>y1` | Zona de interés normalizada dibujada en el visor |

- **Respuesta `200 OK`:**
```json
{
  "settings": { "...": "..." },
  "pushed": true
}
```

#### `POST /api/cameras/{id}/control`
Envía comandos inmediatos sin reiniciar el stream (excepto `pause` y `soft_restart`).

- **Acciones soportadas (`ControlCommand`):**
  - `{"action": "zoom", "value": 2.4}`
  - `{"action": "exposure", "value": 4}`
  - `{"action": "lantern", "value": true}`
  - `{"action": "autofocus", "value": true}`
  - `{"action": "pause", "value": true}` (activa/desactiva modo Standby remoto)
  - `{"action": "soft_restart"}` (reinicia el pipeline RTSP/Camera2 sin cerrar el servicio)
- **Respuesta `200 OK`:** `{"ok": true, "delivered": true}`

---

### 3.4 Eventos y Grabaciones

#### `GET /api/events`
- **Query params:**
  - `camera` (opcional): filtra por `cameraId`.
  - `before` (opcional): timestamp RFC3339 para paginación hacia atrás.
  - `limit` (opcional): entero `1..200`, por defecto `50`.
- **Respuesta `200 OK`:**
```json
{
  "events": [
    {
      "id": "f4ef33d9450a",
      "cameraId": "cam_a1b2c3d4",
      "cameraName": "Vereda Frente (TCL)",
      "ts": "2026-12-19T23:29:31Z",
      "kind": "person_close",
      "score": 0.86,
      "heightRatio": 0.42,
      "estDistanceM": 3.1,
      "bbox": [0.31, 0.24, 0.52, 0.66],
      "trackId": 4,
      "hasClip": true,
      "durationSec": 19.7
    }
  ],
  "recordingsDir": "C:\\Users\\Home\\Desktop\\grabaciones_camara_v1"
}
```

#### Endpoints binarios de medios de evento
- `GET /api/events/{id}/photo` -> JPEG del mejor cuadro detectado.
- `GET /api/events/{id}/thumb` -> Miniatura JPEG (320 px de ancho, calidad 78).
- `GET /api/events/{id}/clip` -> Video `video/mp4` (`faststart`, soporta `Range` requests para adelantar/retroceder en el navegador).
- `DELETE /api/events/{id}` -> Elimina el registro en SQLite y borra foto, miniatura y `.mp4` del disco.

---

## 4. Proxy WebRTC WHEP (`/whep/{cameraId}`)

El visor nunca accede directamente a MediaMTX (`127.0.0.1:8889`). El servidor Go expone `/whep/{cameraId}` (y `/whep/{cameraId}/{sessionId}` para `PATCH` ICE trickle y `DELETE` teardown) protegido por `requireSession`:

1. Valida cookie `veredacam_session` y existencia de `cameraId` en SQLite (bloquea *path traversal* `..`).
2. Reescribe la ruta a `/cam/{cameraId}/whep[/{sessionId}]` y reenvía mediante `httputil.ReverseProxy` a `http://127.0.0.1:8889`.
3. `POST /whep/{cameraId}` intercambia `application/sdp` (Offer -> `201 Created` Answer) y negocia el flujo WebRTC DTLS-SRTP directamente sobre `UDP :8189`.

---

## 5. Protocolos WebSocket

### 5.1 Canal de Cámara (`GET /ws/camera`)
Autenticado con `Authorization: Bearer <token>`. Si la misma cámara abre una segunda conexión, el Hub cierra la previa con código `1001 Going Away` ("replaced by new connection"). Al desconectarse, el servidor marca `stream_state = 'OFFLINE'` y notifica a los visores.

#### Mensajes del Servidor -> Cámara
- **`camera_settings`** (enviado automáticamente al conectar y tras cada `PATCH /settings`):
```json
{
  "type": "camera_settings",
  "cameraId": "cam_a1b2c3d4",
  "settings": { "resolution": "720p", "fps": 10, "orientationMode": "auto", "paused": false }
}
```
- **`camera_control`** (enviado tras `POST /control`):
```json
{
  "type": "camera_control",
  "cameraId": "cam_a1b2c3d4",
  "control": { "action": "zoom", "value": 2.0 }
}
```

#### Mensajes de la Cámara -> Servidor
- **`hello`** (al abrir conexión): reporta capacidades del hardware (`deviceModel`, `appVersion`, `hardwareLevel`, `zoomMin/Max`, `exposureMin/Max`, `focalLengthMm`, `sensorHeightMm`) y telemetría inicial.
- **`heartbeat`** (cada 15 s) y **`stream_online`** (inmediatamente al iniciar o reiniciar RTSP):
```json
{
  "type": "stream_online",
  "batteryPct": 85,
  "batteryTempC": 34.2,
  "isCharging": true,
  "streamState": "STREAMING",
  "orientationLabel": "Horizontal (izq)",
  "liveKbps": 1790,
  "streamGen": 4
}
```

### 5.2 Canal del Visor (`GET /ws/viewer`)
Autenticado por cookie `veredacam_session` y validación estricta de header `Origin`. Es un canal unidireccional de empuje en tiempo real (Servidor -> Visor):

- **`camera_status`**: `{ "type": "camera_status", "cameraId": "...", "streamGen": 4, "camera": { ... } }`
- **`camera_deleted`**: `{ "type": "camera_deleted", "cameraId": "..." }`
- **`event_new`**: `{ "type": "event_new", "cameraId": "...", "event": { ... } }` (dispara alerta visual toast y actualiza la pestaña Grabaciones).

---

## 6. Protocolos internos (Loopback `127.0.0.1` / `::1`)

### 6.1 Hook de autorización MediaMTX (`POST /internal/mediamtx-auth`)
Configurado en `deploy/mediamtx.yml` (`authMethod: http`, `authHTTPAddress: http://127.0.0.1:8080/internal/mediamtx-auth`).

- **Request de MediaMTX:**
```json
{
  "user": "cam_a1b2c3d4",
  "password": "<token_camara>",
  "ip": "192.168.1.55",
  "action": "publish",
  "path": "cam/cam_a1b2c3d4",
  "protocol": "rtsp"
}
```
- **Reglas de decisión:**
  - `action == "publish"`: exige `path == "cam/" + cameraId`, que `SHA-256(password)` coincida con `cameras.token_hash` y que `user` (si viene informado) coincida con `cameraId`. Retorna `200 OK` o `401 Unauthorized`.
  - `action == "read"`: solo permite `ip == "127.0.0.1"` o `"::1"` (consumidores locales autorizados: proxy WHEP de Go y detector Python). Cualquier lectura externa directa es rechazada con `401 Unauthorized`.
  - Cualquier otra acción: `401 Unauthorized`.

### 6.2 Sincronización del detector (`GET /internal/detector/config`)
Consultado periódicamente (cada 5 s) por `detector/main.py` con `X-Detector-Secret`. Devuelve `recordingsDir` y la lista de cámaras con `rtspLoopbackUrl` (`rtsp://127.0.0.1:8554/cam/{id}`), `online`, `streamState`, `settings` (incluyendo `roi`, `detectFps`, `scoreThreshold`, `cooldownSec`) y `capabilities`.

### 6.3 Ingesta idempotente de eventos (`POST /internal/events`)
Invocado por el detector Python tras guardar la foto `.jpg` y finalizar el remux `.mp4`.

- **Request:**
```json
{
  "eventId": "f4ef33d9450a",
  "cameraId": "cam_a1b2c3d4",
  "ts": "2026-12-19T23:29:31Z",
  "kind": "person_close",
  "score": 0.86,
  "heightRatio": 0.42,
  "estDistanceM": 3.1,
  "bbox": [0.31, 0.24, 0.52, 0.66],
  "trackId": 4,
  "photoPath": "C:\\Users\\Home\\Desktop\\grabaciones_camara_v1\\2026-12-19\\20-29-31_f4ef33d9450a.jpg",
  "clipPath": "C:\\Users\\Home\\Desktop\\grabaciones_camara_v1\\2026-12-19\\20-29-31_f4ef33d9450a.mp4",
  "durationSec": 19.7
}
```
- **Semántica de idempotencia:**
  - Primer envío: crea miniatura 320 px, inserta en SQLite, difunde `event_new` por `/ws/viewer`, dispara Telegram asíncrono (si está habilitado) y responde **`201 Created`** con `{"ok": true, "deduped": false, "event": {...}}`.
  - Reintento con mismo `eventId`: `InsertEventIdempotent` detecta conflicto de `PRIMARY KEY`, no duplica alertas y responde **`200 OK`** con `{"ok": true, "deduped": true, "event": {...}}`.

---

## Referencias cruzadas
- Arquitectura general y seguridad en red: [`ARQUITECTURA.md`](ARQUITECTURA.md)
- Decisiones de diseño y alternativas evaluadas: [`ADR.md`](ADR.md)
- Diagramas de secuencia, clases y modelo ER: [`DIAGRAMAS.md`](DIAGRAMAS.md)
- Manual de operación y reporte de pruebas: [`MANUAL_OPERACION_Y_PRUEBAS.md`](MANUAL_OPERACION_Y_PRUEBAS.md)

# Plan de desarrollo: sistema de cámaras de vigilancia con monitor fijo en PC (Opción B)

> [!IMPORTANT]
> Este documento reemplaza la arquitectura original (detección en el celular + VPS + `coturn`) por la **Opción B (monitor fijo en PC en red local)**: los celulares solo capturan y transmiten H.264 por hardware con la **pantalla apagada**, mientras la PC recibe ambos streams, muestra el **visor 2×1 en vivo**, ejecuta la detección de personas y envía las alertas por Telegram.

## 1. Resumen y alcance

Sistema casero de vigilancia con celulares viejos (**Samsung Galaxy J6+**, **Samsung Galaxy A10** y **TCL 20 B / 6159A**, operando con 2 o 3 cámaras según conveniencia) fijos apuntando a la vereda, conectados por Wi-Fi local a una **PC fija** que funciona como servidor, detector y monitor multicámara en vivo.

### Entra en el MVP
- **App Android "cámara liviana" (Kotlin):** corre 24/7 como servicio en primer plano (`camera|microphone`) con la **pantalla apagada**, codifica H.264 por hardware + audio unidireccional (**Opus** en Android 10/11 con fallback **G.711** en Android 8/9) y envía un único stream saliente hacia la PC, más telemetría de batería y temperatura.
- **Ingesta y distribución en PC (MediaMTX):** recibe los streams de video + audio (2 o 3 cámaras) sin recodificar y los reparte en paralelo al visor PC, a eventuales visores extra en LAN (por ejemplo, abriendo el navegador desde el TCL 20 B) y al detector (RTSP local).
- **Detección de personas y clips en la PC (ONNX Runtime en CPU):** filtro de movimiento, detección de personas (`yolox_tiny.onnx`) con zona de interés configurable y umbral de tamaño ajustable (incluye torso/cabeza o persona agachada), captura JPEG del mejor cuadro y **grabación automática de clips `.mp4` con sonido** (5 s de pre-buffer en RAM + 15 s post-detección, sin recodificar) guardados en `C:\Users\Home\Desktop\grabaciones_camara_v1` (configurable por `VEREDACAM_RECORDINGS_DIR`).
- **Visor web multicámara en la PC:** grilla adaptable en vivo (**2×1** con 2 cámaras, **2×2** con 3 o más), botón **🔊/🔇** independiente por cámara para escuchar el micrófono en tiempo real, **controles remotos en vivo por cámara** (zoom, rotar orientación `0°/90°/180°/270°` o auto, exposición/brillo nocturno, linterna LED, autofoco, resolución y reinicio remoto), estado de batería/temperatura, reconexión independiente, pantalla completa, dibujo de zona de interés sobre el video en vivo e historial de eventos.
- **Servidor de control en Go:** emparejamiento de cámaras, autenticación de MediaMTX y visor, historial en SQLite + disco, ajustes en vivo y alertas por Telegram (`sendPhoto`).

### Queda afuera del MVP (fase posterior)
- Acceso desde fuera de la red local (se resuelve luego con Tailscale o VPS sin reescribir la app ni el visor).
- Grabación continua 24/7 (en el MVP se graban clips automáticos por evento de persona).
- Audio bidireccional (hablar desde la PC hacia el celular).
- Reconocimiento facial y detección de vehículos/animales.
- Almacenamiento en nubes de terceros e iOS.

### Supuestos base
1. Uso personal en red local (LAN): una PC fija prendida durante todo el horario de vigilancia y 2 celulares fijos enchufados en la misma red Wi-Fi.
2. El visor es el navegador de la PC (en modo ventana/app) con las **2 cámaras visibles a la vez**; no se desarrolla app nativa de visor.
3. Costo de infraestructura: **USD 0** (sin VPS, sin dominio y sin `coturn`). Las alertas por Telegram salen desde la PC hacia la API de Telegram.
4. La app Android se instala por APK directo (sideload), sin Google Play.

---

## 2. Hardware y límites

### Celulares (solo captura + codificación H.264 por hardware)

| Dato | Galaxy J6+ | Galaxy A10 | TCL 20 B (`TCL 6159A`) |
| --- | --- | --- | --- |
| Modelos de referencia | SM-J610F / SM-J610G | SM-A105M / SM-A105F | TCL 6159A |
| Último Android oficial | Android 10 (API 29, One UI 2) | Android 11 (API 30, One UI 3.1) | Android 11 (API 30, TCL UI) |
| Chip / CPU | Snapdragon 425 (4× Cortex-A53) | Exynos 7884 (2× A73 + 6× A53) | MediaTek Helio P22 / MT6762D (8× Cortex-A53) |
| RAM / Almacenamiento | 3 GB o 4 GB | 2 GB (límite de RAM) | 4 GB / 64 GB |
| Cámara trasera | 13 MP (1080p@30) | 13 MP (1080p@30) | 50 MP f/1.8 (1080p@30, mejor rendimiento nocturno) |
| Red Wi-Fi | 2,4 GHz (802.11 b/g/n) | 2,4 GHz (802.11 b/g/n) | 2,4 GHz (802.11 b/g/n) |
| Batería | 3300 mAh, no removible | 3400 mAh, no removible | 4000 mAh, USB-C |
| Rol flexible en Opción B | Cámara streamer H.264 HW | Cámara streamer H.264 HW | Cámara (2.ª en reemplazo o 3.ª simultánea) o visor web adicional en LAN |

- **Objetivo de memoria en Android:** menos de **150 MB** residentes en el A10 (el límite real de RAM; el TCL 20 B con 4 GB opera con holgura).
- **Cero copias por CPU:** la cámara escribe directo al `Surface` del encoder H.264 por hardware (`Camera2 -> MediaCodec`).
- **Pantalla apagada:** el servicio en primer plano (`foregroundServiceType="camera|microphone"`) mantiene `PARTIAL_WAKE_LOCK` y `WifiLock` para seguir transmitiendo video y audio con pantalla bloqueada/apagada. En Android 11 (**A10 y TCL 20 B**), el inicio del servicio ocurre siempre con la app visible (un toque) y luego se apaga la pantalla.
- **Sin parches de seguridad:** los celulares **nunca abren puertos**; solo establecen conexiones salientes hacia la IP fija local de la PC.

### PC monitor y servidor

| Componente | Especificación | Rol en el sistema |
| --- | --- | --- |
| CPU | Intel Core i5-7600 (4 núcleos / 4 hilos) | MediaMTX, servidor Go, SQLite e inferencia ONNX Runtime (CPU) para 2 cámaras |
| GPU | Sapphire Radeon RX 6400 (4 GB) | Decodificación H.264 por hardware y renderizado fluido de los 2 `<video>` en el navegador |
| RAM | 16 GB | Amplio margen para todos los servicios y el navegador 2×1 |
| Sistema operativo | Windows | Ejecuta los servicios locales (nativos o Docker) y el visor web |

> [!WARNING]
> **Reglas de hardware para la RX 6400:**
> 1. **Nunca recodificar video en la PC:** la RX 6400 (Navi 24) no incluye codificador de video por hardware. Los celulares envían H.264 listo y MediaMTX únicamente reempaqueta sin transcodificar.
> 2. **Inferencia en CPU, no en ROCm:** la RX 6400 no tiene soporte oficial de ROCm. Para 2 cámaras a 3–5 fps con filtro de movimiento, **ONNX Runtime en CPU** corre holgado (~10–25 % de CPU en actividad) y sin fricción de drivers.

---

## 3. Arquitectura (Opción B)

Cada celular emite **un único stream H.264 saliente** hacia la PC (evitando duplicar carga en Wi-Fi y CPU del teléfono). La PC concentra todo el procesamiento pesado y sirve el visor 2×1 local.

```mermaid
flowchart LR
    cam1["Galaxy J6+ (pantalla apagada, H.264 HW)"]
    cam2["Galaxy A10 (pantalla apagada, H.264 HW)"]

    subgraph PC["PC Monitor y Servidor (IP fija LAN)"]
        mtx["MediaMTX (sin recodificar)"]
        det["Detector Python (ONNX Runtime CPU)"]
        srv["Servidor Go (API, WS, SQLite, Telegram)"]
        ui["Visor Web 2x1 (Navegador PC, RX 6400 decode)"]
    end

    tg["Telegram Bot API"]

    cam1 -->|"RTSP push TCP (saliente)"| mtx
    cam2 -->|"RTSP push TCP (saliente)"| mtx
    cam1 <-->|"WS telemetria y control"| srv
    cam2 <-->|"WS telemetria y control"| srv

    mtx -->|"Auth hook loopback"| srv
    mtx -->|"RTSP loopback"| det
    mtx -->|"WebRTC local (WHEP)"| ui

    det -->|"POST evento + JPEG (loopback)"| srv
    srv <-->|"HTTP + WS estado y eventos"| ui
    srv -->|"HTTPS sendPhoto"| tg
```

### Flujo clave
1. **Video en vivo 2×1:** ambos celulares publican en MediaMTX (`/cam/<camera_id>`). El visor web en la PC abre 2 conexiones WebRTC locales (WHEP) independientes contra MediaMTX y renderiza ambas cámaras lado a lado con latencia menor a 500 ms.
2. **Detección centralizada:** el detector Python lee ambos streams desde MediaMTX en `127.0.0.1`, aplica filtro de movimiento, corre ONNX Runtime solo cuando hay movimiento, valida cercanía + zona de interés + `trackId` y sube la mejor captura JPEG (con `eventId` UUID) al servidor Go.
3. **Alertas y control:** el servidor Go persiste el evento en SQLite, genera miniatura de 320 px, notifica al visor 2×1 por WebSocket y envía la foto a Telegram.

---

## 4. Stack tecnológico

| Capa | Elección | Motivo | Descartado |
| --- | --- | --- | --- |
| App cámara | Kotlin + Jetpack Compose (UI mínima), `minSdk 26` | Control total de `Camera2`, `ForegroundService` y `WakeLock` | Flutter / React Native |
| Streaming saliente (Android) | `Camera2` + `MediaCodec` H.264 por hardware -> RTSP push por TCP (`RootEncoder`, Apache-2.0, versión fija en Fase 0) | Conexión 100 % saliente, sin `libwebrtc` pesado en el A10, cero copias YUV a `Bitmap` | WebRTC directo desde celular (sobrecarga innecesaria en LAN cuando la PC debe leer cuadros) |
| Broker de video (PC) | MediaMTX (binario único Windows, sin transcodificar) | Latencia baja por WHEP al visor + lectura RTSP simultánea para el detector; valida tokens vía HTTP contra Go | Reimplementar servidor RTSP/WebRTC desde cero en Go |
| Detector (PC) | Python 3.11+ (`PyAV` + `onnxruntime` CPU + `Pillow`/`numpy`), modelo **YOLOX-Nano** o **EfficientDet-Lite0/2** en ONNX (licencia Apache-2.0) | Cero problemas de CGO en Windows, inferencia rápida en i5-7600, testeable con videos grabados | YOLO de Ultralytics (licencia AGPL-3.0); inferencia en GPU AMD (ROCm no soportado) |
| Servidor de control (PC) | Go (`net/http` + WebSocket + `modernc.org/sqlite` sin CGO), un binario | Simple de mantener, emparejamiento, auth, historial, Telegram y servicio de archivos del visor | Firebase (facturación/nube innecesaria); VPS + Caddy + `coturn` |
| Visor 2×1 (PC) | HTML, CSS y JS vanilla embebidos en el binario Go, abierto en Chrome/Edge en modo app (`--app=...`) | Grilla 2×1 inmediata, decodificación H.264 acelerada por la RX 6400, sin build complejo | App nativa de escritorio; SPA pesada |
| Alertas | Telegram Bot API (`sendPhoto`) desde el servidor Go | Llegan al celular personal sin abrir puertos ni usar Firebase | FCM; envío desde los celulares cámara |

> [!NOTE]
> Todas las versiones exactas (Gradle, `RootEncoder`, MediaMTX, `go.mod`, `requirements.txt` y hash SHA-256 del modelo ONNX) se fijan y documentan en la **Fase 0**.

---

## 5. Detección de personas y captura por cercanía (en la PC)

La lógica de negocio se mantiene idéntica al diseño original, pero corre en el worker Python de la PC sobre los dos streams en paralelo (un worker/proceso ligero o hilo dedicado por cámara).

### Flujo por cámara
1. `FrameReader` (PyAV sobre `rtsp://127.0.0.1:8554/cam/<id>`) decodifica H.264 en tiempo real y entrega cuadros a la tasa de detección configurada (inicial: **4 fps** en i5-7600).
2. `MotionGate` compara una versión en escala de grises de 64×36 px contra el cuadro anterior; si la escena está quieta, omite la inferencia (salvo 1 chequeo de seguridad cada 2 s).
3. `PersonDetector` ejecuta el modelo ONNX (`onnxruntime` CPU) filtrando únicamente la clase `person` (`scoreThreshold = 0.50`, `maxResults = 5`).
4. `ProximityRule`, `Tracker` y `BestShotSelector` deciden si disparar evento y eligen el mejor cuadro dentro de la ventana de captura.
5. `EventPublisher` codifica el mejor cuadro a **resolución completa del stream** (JPEG calidad 85), genera un `eventId` (UUID v4) y envía `POST /internal/events` al servidor Go con cola de reintentos local.

### Parámetros iniciales (configurables por cámara desde el visor)

| Parámetro | Valor inicial | Rango | Efecto |
| --- | --- | --- | --- |
| FPS de detección (PC) | 4 | 1 a 10 | Frecuencia de inferencia por cámara; ajustada en Fase 0 |
| Umbral de confianza | 0,50 | 0,30 a 0,80 | Descarta detecciones débiles (baja a 0,40 en horario nocturno si se activa) |
| Altura relativa mínima | 0,20 | 0,10 a 0,90 | `alto_bbox / alto_cuadro` (ajustable para detectar incluso cabeza+hombros o persona agachada dentro de la ROI) |
| Ancho relativo de "cerca" | 0,35 | 0,20 a 0,80 | Cubre personas recortadas por el borde |
| Confirmación temporal | 2 de 3 | 1 a 5 | Evita disparos por un cuadro aislado |
| Ventana de mejor captura | 1,5 s | 0 a 3 s | Elige el cuadro con mayor `confianza × altura_relativa` |
| Enfriamiento | 20 s | 5 a 300 s | Separación entre eventos de la misma cámara (salvo `trackId` nuevo) |
| Máximo de eventos por hora | 30 | 1 a 200 | Protección contra avalanchas de notificaciones |
| Zona de interés (ROI) | Todo el cuadro | Rectángulo `[x1, y1, x2, y2]` | Solo disparan detecciones cuyo centro cae dentro; editable sobre el vivo en el visor PC |
| Calidad JPEG | 85 | 60 a 95 | Balance tamaño/detalle |
| Filtro de movimiento | Activo | Sí / No | Evita gastar CPU con la vereda quieta |

### Distancia estimada (opcional, informativa)
Se calcula como dato orientativo usando una altura supuesta de 1,7 m y la focal/sensor reportados por el celular en el mensaje `hello`:

$$d \approx \frac{1.7 \cdot f_{px}}{h_{px}}, \qquad f_{px} = \frac{f_{mm} \cdot H_{cuadro}}{H_{sensor}}$$

No interviene en la decisión de disparo.

---

## 6. Visor web 2×1 en PC (requisitos del MVP)

A diferencia del plan original, la vista multicámara es **obligatoria desde la Fase 2**:

- **Grilla 2×1 simultánea:** muestra ambas cámaras en vivo lado a lado (con escalado adaptable si luego se agrega una tercera cámara).
- **Autoplay confiable y control de audio:** ambos elementos `<video>` inician con `autoplay muted playsinline` para que el navegador nunca bloquee la reproducción tras recargar o reconectar; cada recuadro incluye un botón **🔊/🔇** para activar el sonido de una cámara o de varias en simultáneo.
- **Reconexión independiente por cámara:** cada recuadro mantiene su propia sesión WHEP (`PeerConnection`) y su propio ciclo de backoff exponencial (1 s a 30 s). Si se cae el J6+ o reinicia a las 04:00, el A10 no se interrumpe.
- **Barra de estado y control remoto por cámara:** indicador en línea/desconectada, porcentaje de batería, temperatura (°C), FPS/bitrate aproximados, controles en vivo enviados por `/ws/camera` (**zoom**, **rotación `0°/90°/180°/270°` + fijar/auto**, **brillo/exposición**, **linterna LED**, **autofoco**, **resolución `480p/720p/1080p`** y **reinicio remoto**), botón de pantalla completa y botón de captura manual.
- **Tira lateral o inferior de eventos recientes:** muestra en tiempo real las últimas capturas (`event_new` por WebSocket) sin salir de la vista 2×1.
- **Editor visual de Zona de Interés (ROI) en vivo (Fase 3):** superpone un rectángulo arrastrable (SVG/Canvas en coordenadas normalizadas `0..1`) directamente sobre el `<video>` en vivo de cada cámara y guarda vía `PATCH /api/cameras/{id}/settings`.

---

## 7. Modelo de datos y contratos de API

### Tablas SQLite (en la PC)

| Tabla | Columnas principales | Notas |
| --- | --- | --- |
| `owner` | `id`, `password_hash`, `created_at` | Cuenta única (`argon2id`), creada al primer arranque y rotable vía flag CLI `--reset-password` |
| `cameras` | `id`, `name`, `token_hash`, `stream_key_hash`, `settings_json`, `lens_meta_json`, `created_at`, `last_seen_at`, `battery_pct`, `battery_temp_c`, `is_charging`, `stream_state` | `settings_json` guarda parámetros de cámara (resolución, fps, bitrate, orientación) y de detección (umbrales, ROI, horario) |
| `pairing_codes` | `code`, `expires_at`, `used_at` | 6 caracteres, vigencia 10 min, un solo uso |
| `events` | `id` (UUID, PK), `camera_id`, `ts`, `kind`, `score`, `height_ratio`, `est_distance_m`, `bbox_json`, `track_id`, `photo_path`, `thumb_path`, `notified_at` | `id` generado por el detector garantiza **idempotencia** ante reintentos; índice por `(camera_id, ts DESC)` |
| `sessions` | `id_hash`, `created_at`, `expires_at` | Cookie `HttpOnly`, `SameSite=Strict` (vigencia 30 días) |

Grabaciones y fotos en disco: `C:\Users\Home\Desktop\grabaciones_camara_v1\{camera_name}\{YYYY-MM-DD}\{HH-mm-ss}_{event_id}.mp4` y `.jpg` (configurable por `VEREDACAM_RECORDINGS_DIR`), manteniendo SQLite en `data/veredacam.db` y miniaturas en `data/thumbs/`.

### Endpoints REST

| Ruta | Quién llama | Auth | Función |
| --- | --- | --- | --- |
| `POST /api/auth/login` | Visor | Ninguna (rate limit por IP) | Inicia sesión |
| `POST /api/auth/logout` | Visor | Sesión | Cierra sesión |
| `POST /api/pairing-codes` | Visor | Sesión | Genera código de 6 caracteres |
| `POST /api/cameras/pair` | Cámara | Código | Canjea código por `cameraId`, `token` y URL/credenciales RTSP de MediaMTX |
| `GET /api/cameras` | Visor | Sesión | Lista cámaras, telemetría y URLs WHEP |
| `PATCH /api/cameras/{id}` | Visor | Sesión | Renombra la cámara |
| `PATCH /api/cameras/{id}/settings` | Visor | Sesión | Actualiza ajustes de cámara/detección; empuja por WS a cámara y detector |
| `DELETE /api/cameras/{id}` | Visor | Sesión | Desempareja y revoca token |
| `GET /api/events` | Visor | Sesión | Historial paginado por cursor (`camera`, `before`, `limit`) |
| `GET /api/events/{id}/photo` y `/thumb` | Visor | Sesión | Sirve imagen o miniatura |
| `DELETE /api/events/{id}` | Visor | Sesión | Borra evento y archivos |
| `POST /api/cameras/{id}/snapshot` | Visor | Sesión | Solicita captura manual al detector |
| `POST /internal/mediamtx-auth` | MediaMTX | Solo loopback (`127.0.0.1`) | Valida `publish` (token de cámara) y `read` (sesión visor o secreto interno del detector) |
| `POST /internal/events` | Detector | Secreto interno + loopback | Recibe `meta` JSON (con `eventId` UUID) + JPEG; idempotente por `eventId` |
| `GET /internal/detector/config` | Detector | Secreto interno + loopback | Devuelve lista de cámaras y `settings_json` activos |
| `GET /healthz` | Monitoreo | Ninguna | Estado de salud del servidor |

### WebSockets (con validación estricta del header `Origin` en `/ws/viewer`)
- **`/ws/camera` (token de cámara):**
  - Cámara → Servidor: `hello` (versión app, modelo, orientación, focal/sensor), `heartbeat` cada 15 s (batería, temperatura, cargando, estado del stream, bitrate/fps reales), `settings_ack`.
  - Servidor → Cámara: `camera_settings` (resolución, fps, bitrate, orientación `auto/0/90/180/270`, audio), `camera_control` (comandos en caliente sin reiniciar stream: `zoom`, `exposure`, `lantern`, `autofocus`), `soft_restart` (reinicio manual o diario coordinado).
- **`/ws/viewer` (sesión + `Origin` permitido):**
  - Servidor → Visor: `camera_status` (incluye `cameraId`, online/offline, batería, temperatura, estado stream), `event_new` (con `cameraId`, `eventId` y miniatura), `settings_updated`.
- **`/ws/detector` (secreto interno + loopback):**
  - Servidor → Detector: `config_reload` (cuando cambia sensibilidad, ROI o horario desde el visor) y `manual_snapshot` (`cameraId`).

---

## 8. Operación 24/7 en celulares viejos y PC Windows

### En los celulares (Samsung J6+/A10 y TCL 20 B)
- **Pantalla apagada permanente:** tras presionar "Iniciar cámara", el usuario apaga la pantalla con el botón físico; el servicio sigue en primer plano con `PARTIAL_WAKE_LOCK` y `WifiLock`.
- **Bloqueo de orientación y enfoque:** orientación bloqueada por cámara (horizontal por defecto) y enfoque fijado a infinito/manual donde Camera2 lo permita, para evitar "bombeo" de autofoco contra el vidrio.
- **Protección térmica activa (streaming continuo):**
  - A **42 °C o más:** baja automáticamente de 15 fps a **8 fps** y reduce bitrate (ej. 1200 kbps -> 600 kbps) y avisa por Telegram.
  - A **45 °C o más:** pausa la transmisión y el hardware de cámara, mantiene solo el heartbeat y avisa por Telegram; reanuda al bajar de 40 °C.
- **Baterías viejas (2018/2019):** inspección física previa (descartar si tapa o pantalla están levantadas), ventilación sin sol directo y **enchufe inteligente con temporizador** altamente recomendado para ciclar carga (ej. 4 h encendido / 1 h apagado, validando consumo real en Fase 0).
- **Reinicio suave diario a las 04:00 (forzado):** a diferencia del plan original, el reinicio del pipeline de captura/encoder corre igual aunque el visor PC esté conectado; dura ~3 s y el visor reconecta esa cámara solo sin tocar las demás.
- **Ajustes de ahorro de batería (One UI y TCL UI):** `ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`, excluir la app en Samsung ("Aplicaciones que nunca duermen") y en TCL (**Smart Manager / Optimización de batería / Inicio automático**), y desactivar actualizaciones automáticas.

### En la PC monitor (Windows)
- **IP local fija:** configurar reserva DHCP en el router para la MAC de la PC (ej. `192.168.1.50`), para que los celulares siempre apunten a la misma IP sin DNS ni VPS.
- **Energía:** plan de energía en "Alto rendimiento" / suspensión **Nunca**, desactivar suspensión selectiva de adaptador de red y desactivar ahorro de energía de la placa Wi-Fi/Ethernet.
- **Firewall de Windows:** permitir puertos locales (API/visor `8080`, MediaMTX RTSP `8554`) **únicamente en perfil Privado / subred LAN** (`192.168.x.0/24`). Cero reenvío de puertos en el router hacia internet.
- **Arranque automático:** script de inicio o servicios (Task Scheduler al iniciar sesión / NSSM) que levantan MediaMTX, servidor Go, detector Python y abren el navegador en modo app (`--app=http://127.0.0.1:8080`).

---

## 9. Fases de desarrollo y criterios de salida

### Fase 0: preparación y spikes de viabilidad (1 a 2 días)
1. Crear el monorepo `veredacam` con: `android-camera/`, `server/`, `detector/`, `viewer/`, `deploy/` y `docs/`.
2. Fijar versiones exactas de todas las dependencias (Gradle, `RootEncoder`, MediaMTX, Go, Python/ONNX Runtime, modelo ONNX).
3. **Spike Android (J6+, A10 y TCL 20 B):** servicio en primer plano tipo `camera` transmitiendo H.264 por hardware (720p a 15 fps, ~1 Mbps) hacia MediaMTX en la PC **durante 60 minutos con la pantalla apagada**. Medir: RAM en A10, temperatura de batería al minuto 0/30/60, cortes de Wi-Fi, soporte de bloqueo de enfoque y comportamiento tras reinicio en Android 11 (A10 y TCL 20 B).
4. **Spike PC (i5-7600 + RX 6400):** recibir **2 y 3 streams simultáneos** en MediaMTX, reproducirlos juntos en el navegador (confirmando decodificación HW en la RX 6400) y correr el modelo ONNX en CPU a 4 fps por cámara midiendo latencia p95 y % de CPU/RAM.
5. Documentar resultados y decisiones definitivas (resolución 720p vs 480p, bitrate, modelo ONNX elegido y FPS de detección) en `docs/FASE0.md`.

**Criterio de salida:** ambos celulares transmiten 60 min seguidos con pantalla apagada sin superar 42 °C ni 150 MB de RAM en A10; la PC decodifica ambos videos en vivo y corre inferencia a >= 3 fps por cámara usando < 50 % de CPU promedio en el i5-7600.

### Fase 1: app Android cámara liviana + MediaMTX + visor 2×1 en vivo (1 a 2 semanas)
*Entrega valor inmediato: las 2 cámaras funcionando en vivo en la PC con pantalla apagada.*
1. **Servidor Go base:** SQLite con migraciones, autenticación del dueño (`argon2id`), emparejamiento por código de 6 caracteres, `POST /internal/mediamtx-auth`, `GET /api/cameras`, `PATCH /api/cameras/{id}`, `/ws/camera` y `/ws/viewer` (con validación de `Origin`).
2. **MediaMTX:** configuración en `deploy/mediamtx.yml` (RTSP TCP ingest + WHEP local + hook de auth hacia Go).
3. **App Android:** `CameraService` en primer plano (`camera` + `PARTIAL_WAKE_LOCK` + `WifiLock`), `StreamController` (H.264 HW con reconexión exponencial 1 s a 60 s), pantalla de emparejamiento, pantalla mínima (Iniciar/Detener, estado, batería/temp, diagnóstico), protección térmica (42 °C / 45 °C) y heartbeat cada 15 s.
4. **Visor web 2×1:** login, grilla en vivo con **ambas cámaras simultáneas** vía WHEP, reconexión independiente por recuadro, pantalla completa e indicadores de batería/temperatura.

**Criterio de salida:** ver ambas cámaras en vivo a la vez en la PC con pantallas de los celulares apagadas, latencia < 1 s, reconexión automática tras cortar Wi-Fi 1 min en un celular sin afectar al otro, y rechazo de conexiones sin token.

### Fase 2: detección de personas en PC + clips `.mp4` con pre-buffer + alertas (1 a 2 semanas)
1. **Detector Python (`detector/`):** módulos puros con pruebas unitarias (`MotionGate`, `ProximityRule`, `Tracker`, `BestShotSelector`, `EventPipeline`) + lector PyAV sobre interfaz `FrameSource` (para probar con videos grabados) + adaptador ONNX Runtime CPU (`yolox_tiny.onnx`) + **anillo en RAM de 5 s** de paquetes H.264/Opus crudos para exportar clips `.mp4` (5 s antes + 15 s después, tope 30 s, sin recodificar) a `C:\Users\Home\Desktop\grabaciones_camara_v1`.
2. **Ingesta idempotente en Go:** `POST /internal/events` (deduplicación por `eventId` UUID), guardado en disco, miniaturas de 320 px, evento `event_new` al visor 2×1 y reenvío por Telegram (`sendPhoto` con cola y reintentos).
3. **Alerta de cámara caída:** aviso por Telegram si una cámara pierde heartbeat o stream por más de 5 minutos.
4. **Pruebas con video grabado** de la vereda real (20 pasadas cercanas, 20 lejanas, 10 min sin personas).

**Criterio de salida:** >= 95 % de captura en pasadas a menos de 2 m; <= 3 falsos positivos por hora sin personas; foto llega a Telegram en < 5 s; cero eventos duplicados al simular fallos de red/reintentos.

### Fase 3: historial, ajustes en vivo y editor de ROI en el visor 2×1 (1 semana)
1. **API de eventos y ajustes:** `GET /api/events` (cursor), borrado de eventos/archivos, `PATCH /api/cameras/{id}/settings` (propagación por WS a cámara y detector) y `POST /api/cameras/{id}/snapshot`.
2. **Visor 2×1 completo:** pestaña/panel de historial de eventos con filtro por cámara y ampliación, captura manual desde cada recuadro y **editor visual de zona de interés (ROI) dibujado sobre el video en vivo**.
3. **Retención automática:** tarea diaria en Go que borra eventos con más de 30 días o cuando se supera el tope de disco (inicial: 10 GB en la PC).

**Criterio de salida:** dibujar una nueva ROI o cambiar sensibilidad desde el visor aplica en el detector en < 5 s; historial muestra capturas de ambas cámaras; borrado limpia DB y disco.

### Fase 4: endurecimiento y operación 24/7 (1 semana)
1. Reinicio suave diario (04:00) en celulares + verificación de reconexión limpia en visor 2×1 y detector.
2. Logs rotativos en Android, Go y Python + pantalla de diagnóstico en la app.
3. Scripts de arranque automático en Windows (`deploy/`) + backup diario de SQLite y fotos.
4. **Prueba de resistencia de 72 horas** con ambos celulares (pantalla apagada) y PC monitoreando 24/7, incluyendo cortes de Wi-Fi simulados de 1 y 10 minutos.
5. Protocolo de pruebas de campo diurno y nocturno en la vereda real (`docs/CAMPO-<fecha>.md`).

**Criterio de salida:** 72 horas continuas sin intervención manual; RAM estable (variación < 20 %) en A10, J6+ y PC; lista de seguridad local verificada.

### Fase 5 (opcional): mejoras futuras
1. Acceso remoto seguro desde fuera de casa instalando **Tailscale** en la PC y en tu celular personal (sin abrir puertos en el router ni pagar VPS).
2. Clips cortos de video (5–10 s, pre-buffer en RAM de la PC aprovechando los 16 GB).
3. Audio bidireccional (hablar hacia la vereda) y categorías adicionales de detección (vehículos, bicicletas).

---

## 10. Riesgos y mitigaciones

| Riesgo | Impacto | Mitigación | Fase |
| --- | --- | --- | --- |
| Sobrecalentamiento por streaming H.264 continuo 24/7 | Degradación o hinchazón de batería | Pantalla apagada, H.264 HW sin copias CPU, freno térmico 42 °C/45 °C, ventilación y enchufe temporizado | Fase 0 y montaje |
| Samsung One UI mata el servicio con pantalla apagada | Caída de stream | Exclusión de batería, lista "nunca duermen", `PARTIAL_WAKE_LOCK`, alerta Telegram a los 5 min | Fases 0 y 1 |
| Android 11 bloquea reabrir cámara tras reinicio en A10 | Cámara caída tras corte de luz | Aviso inmediato por Telegram + arranque manual con un toque; validar `soft_restart` sin cerrar servicio en Fase 0 | Fase 0 |
| Wi-Fi 2,4 GHz inestable en J6+ | Microcortes en el vivo | Bitrate acotado (600–1200 kbps), RTSP sobre TCP, reconexión independiente por cámara | Fases 0 y 1 |
| Windows suspende la PC o la placa de red | Se detiene detección y visor | Plan de energía sin suspensión, desactivar ahorro de energía del NIC, prueba de 72 h | Fase 4 |
| Autofoco "bombea" por reflejos en el vidrio | Video borroso y falsos positivos | Lente pegada al vidrio con aro oscuro, bloqueo de enfoque a infinito/manual | Fase 0 y montaje |
| Falsos positivos de noche o por carteles/ramas | Avisos molestos | ROI dibujada sobre el vivo, confirmación 2 de 3, perfil de confianza nocturno y calibración de campo | Fases 2 y 4 |

---

## 11. Reglas y prompts actualizados para Antigravity

### Reglas del workspace (`.agents/rules/veredacam.md`)

```markdown
# Reglas del proyecto veredacam (Opción B - Monitor fijo en PC)

- Idioma: código, identificadores y nombres técnicos en inglés; documentación técnica y textos de interfaz en español claro.
- Fuente de verdad: `docs/PLAN.md`. No cambiar arquitectura, contratos, versiones ni umbrales sin avisar y actualizar el plan.
- Arquitectura Opción B: los celulares SOLO capturan y transmiten H.264 por hardware (con pantalla apagada) y reportan telemetría. Toda la detección de personas, historial, ROI y alertas Telegram corren en la PC.
- Sin VPS ni coturn en el MVP: todo corre en LAN sobre la PC monitor (i5-7600 + RX 6400 + 16 GB RAM).
- Sin recodificación en PC: MediaMTX reempaqueta H.264 sin transcodificar (la RX 6400 no tiene encoder HW).
- Inferencia en PC: ONNX Runtime en CPU con modelo de licencia permisiva (Apache-2.0, nunca AGPL-3.0). No configurar ROCm.
- Android: Kotlin, Jetpack Compose, `minSdk 26`, sin MediaPipe, sin Firebase ni analítica. Versiones fijas. Objetivo RAM < 150 MB en A10.
- Visor PC: grilla 2x1 simultánea en el MVP, `muted autoplay playsinline`, reconexión independiente por cámara.
- Seguridad: cero puertos abiertos en los celulares; validación de header `Origin` en `/ws/viewer`; idempotencia por `eventId` UUID; secretos solo en `.env` fuera de git.
- Pruebas: módulos puros de detección testeables sin video en vivo; servidor Go probado con `go test` y SQLite en memoria.
```

### Prompts por fase

**Fase 0:**
> Lee `docs/PLAN.md` completo y `.agents/rules/veredacam.md`. Ejecuta la Fase 0 en modo Planning: muestra primero el Implementation Plan y espera mi aprobación. Objetivo: crear el monorepo (`android-camera/`, `server/`, `detector/`, `viewer/`, `deploy/`, `docs/`), fijar versiones exactas y ejecutar los dos spikes de viabilidad (60 min de streaming H.264 HW con pantalla apagada en J6+ y A10 hacia MediaMTX; y 2 streams simultáneos en la PC con visor 2×1 + benchmark de ONNX Runtime CPU en el i5-7600). Documenta los resultados en `docs/FASE0.md`. No avances a la Fase 1.

**Fase 1:**
> Fase 0 aprobada con los resultados de `docs/FASE0.md`. Implementa la Fase 1: configuración de MediaMTX (`deploy/mediamtx.yml`), servidor Go base (auth, emparejamiento, auth hook loopback de MediaMTX, WebSockets `/ws/camera` y `/ws/viewer` con validación de `Origin`), app Android liviana (`CameraService` con pantalla apagada, H.264 HW, reconexión y telemetría/protección térmica) y visor web **2×1 en vivo** vía WHEP con reconexión independiente por cámara. Compila, corre pruebas y entrega un Walkthrough contra el criterio de salida de la Fase 1.

**Fase 2:**
> Fase 1 aprobada. Implementa la Fase 2: worker detector en `detector/` (Python + PyAV sobre interfaz `FrameSource` + ONNX Runtime CPU + módulos puros `MotionGate`, `ProximityRule`, `Tracker`, `BestShotSelector` y `EventPipeline` con pruebas unitarias), ingesta idempotente `POST /internal/events` por `eventId` UUID en el servidor Go, miniaturas de 320 px, eventos en tiempo real al visor 2×1 y alertas por Telegram (`sendPhoto` + alerta de cámara caída > 5 min). Entrega Walkthrough contra el criterio de salida de la Fase 2.

**Fase 3:**
> Fase 2 aprobada. Implementa la Fase 3: historial paginado de eventos con filtros y borrado, captura manual desde cada recuadro, ajustes remotos por WebSocket hacia cámara y detector, editor visual de Zona de Interés (ROI) dibujado sobre el video en vivo en el visor 2×1 y tarea diaria de retención en disco. Entrega Walkthrough contra el criterio de salida de la Fase 3.

**Fase 4:**
> Fase 3 aprobada. Implementa la Fase 4: reinicio suave diario (04:00) con reconexión transparente en visor y detector, logs rotativos y diagnóstico en la app, scripts de arranque automático y backup diario para Windows en `deploy/`, y checklist de seguridad local. Prepara el script y la planilla para la prueba de resistencia de 72 horas sin ejecutarla.

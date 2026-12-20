# Documento de Arquitectura de Software (SAD) — Veredacam

Versión del software: `v1.1.0`  
Estándares de referencia: **arc42**, **C4 Model** e **IEEE 1016 (Software Design Description)**

---

## 1. Introducción y objetivos del sistema

**Veredacam** es un sistema de videovigilancia multicámara 100 % local diseñado para reutilizar teléfonos Android antiguos (Android 8.0+ / API 26+) como cámaras IP de bajo consumo con pantalla apagada, delegando la visualización simultánea, el procesamiento de inteligencia artificial (detección de personas), la grabación de clips `.mp4` y las notificaciones a una PC doméstica en la misma red Wi-Fi.

### 1.1 Problema que resuelve
1. Evita la compra de cámaras IP propietarias y el pago de suscripciones mensuales en la nube.
2. Protege la privacidad del hogar: ningún stream de video ni grabación sale hacia servidores de terceros.
3. Resuelve el problema físico real de vigilancia de frente/vereda: detectar personas (incluso parcialmente visibles o agachadas) dentro de una zona delimitada y guardar automáticamente un clip con **5 segundos previos** y sonido para identificar el hecho completo.
4. Supera las limitaciones térmicas, de CPU y de RAM de celulares antiguos de gama de entrada (ej. Samsung Galaxy J6+ 2018, Galaxy A10 2019, TCL 20 B 2021).

### 1.2 Requisitos Funcionales (RF)

| ID | Requisito Funcional | Subsistema responsable |
| --- | --- | --- |
| RF-01 | Transmitir video H.264 por hardware y audio unidireccional (Opus / G.711) con la pantalla del celular apagada 24/7. | `android-camera` |
| RF-02 | Emparejar nuevas cámaras en segundos escaneando un código QR offline (o código manual de 6 caracteres). | `server`, `viewer`, `android-camera` |
| RF-03 | Mostrar 1, 2 o más cámaras simultáneamente en un mismo monitor PC con audio independiente y reconexión aislada. | `viewer`, `server`, `MediaMTX` |
| RF-04 | Controlar remotamente cada cámara en vivo desde el navegador: zoom, brillo/exposición, orientación (`Auto/0°/90°/180°/270°`), linterna LED, autofoco, resolución/FPS, reinicio y Standby (`⏸/▶`). | `viewer`, `server`, `android-camera` |
| RF-05 | Detectar personas dentro de una Zona de Interés (ROI) dibujada visualmente sobre el video en vivo. | `detector`, `viewer`, `server` |
| RF-06 | Grabar automáticamente clips `.mp4` con sonido (5 s de pre-buffer + 15 s post-evento, hasta 30 s) y mejor captura `.jpg` en `Escritorio\grabaciones_camara_v1`. | `detector`, `server` |
| RF-07 | Consultar, reproducir, descargar y eliminar eventos desde el visor, con retención automática (30 días) y alertas opcionales por Telegram. | `server`, `viewer` |
| RF-08 | Permitir acceso remoto cifrado desde fuera del hogar sin abrir puertos en el router (Tailscale opcional). | `deploy`, `server`, `MediaMTX` |

### 1.3 Requisitos No Funcionales (RNF) y metas de calidad

| Atributo | Meta cuantificable | Estado verificado |
| --- | --- | --- |
| **Latencia de video en vivo** | `< 1,0 s` en red local LAN | Verificado (`~300 ms` vía WHEP local) |
| **Consumo de RAM en Android** | `< 150 MB PSS` en equipos de 2–4 GB RAM | Verificado (`86,6 MB PSS` en TCL 20 B) |
| **Estabilidad térmica en celulares** | Operación continua `< 40 °C`, degradación automática a `40 °C` y pausa a `44 °C` | Verificado (`30,2 °C` en J6+ tras 11 h continuas; `36,4 °C` en TCL a 10 fps) |
| **Consumo de CPU en PC** | `< 50 %` promedio en Intel i5-7600 con 2–3 cámaras | Verificado (`1,7 %` reposo; `19,9 %` 2 cám. / `27,5 %` 3 cám. en actividad) |
| **Cero transcodificación en PC** | `0 %` recodificación de video (compatible con GPU sin encoder HW como AMD RX 6400) | Verificado (remux puro en MediaMTX y PyAV) |
| **Seguridad en LAN** | 0 puertos abiertos en celulares, 0 puertos en router, auth `argon2id` + Keystore AES-GCM | Verificado (tests automatizados + reglas Firewall) |
| **Portabilidad / Distribución** | Instaladores autocontenidos Windows (sin Go/Python) y Android (APK firmado) | Verificado (GitHub Release `v1.1.0`) |

---

## 2. Vista de Contexto (C4 — Nivel 1)

```mermaid
flowchart TB
    owner["Dueño / Operador (PC Monitor o Celular personal)"]
    phones["Celulares Android reciclados (J6+, A10, TCL 20 B)"]
    system["Sistema Veredacam (PC Windows Local)"]
    tg["Telegram Bot API (Opcional)"]
    ts["Red VPN Tailscale (Opcional)"]

    owner -->|"Visualiza en vivo, controla camaras, dibuja ROI y revisa clips"| system
    phones -->|"Envian video H.264 + audio Opus/G.711 y telemetria (solo saliente)"| system
    system -->|"Comandos remotos por WebSocket"| phones
    system -.->|"Alertas opcionales sendPhoto HTTPS"| tg
    owner -.->|"Acceso remoto cifrado WireGuard desde 4G"| ts
    ts -.->|"Trafico permitido solo 100.64.0.0/10"| system
```

---

## 3. Vista de Contenedores y Despliegue (C4 — Nivel 2)

El sistema separa explícitamente el **plano de medios** (MediaMTX + PyAV), el **plano de control y persistencia** (Servidor Go + SQLite) y el **plano de inferencia** (Worker Python + ONNX Runtime), todos ejecutándose como procesos de usuario sin privilegios de Administrador sobre Windows.

```mermaid
flowchart LR
    subgraph LAN["Red Local Wi-Fi (192.168.x.0/24)"]
        subgraph Phone["Celular Android (0 puertos abiertos)"]
            app["App Veredacam (Kotlin + Compose)"]
        end

        subgraph PC["PC Windows (Usuario normal, Firewall LocalSubnet)"]
            mtx["MediaMTX v1.22.1 (TCP :8554, Loopback :8889, UDP :8189)"]
            srv["Servidor Go (TCP :8080, SQLite WAL)"]
            det["Detector Python (veredacam-detector.exe, ONNX CPU)"]
            browser["Visor Web (Chrome/Edge --app)"]
            disk["Disco Local (SQLite + Desktop/grabaciones_camara_v1)"]
        end
    end

    app -->|"RTSP TCP Push (H.264 + Opus)"| mtx
    app <-->|"WebSocket /ws/camera (Bearer Token)"| srv
    mtx -->|"POST /internal/mediamtx-auth (127.0.0.1)"| srv
    mtx -->|"RTSP Loopback (127.0.0.1:8554)"| det
    mtx -->|"WHEP WebRTC (127.0.0.1:8889)"| srv
    srv <-->|"HTTP + /ws/viewer + Proxy /whep/{id}"| browser
    det -->|"GET /internal/detector/config & POST /internal/events"| srv
    det -->|"Escribe .mp4 y .jpg"| disk
    srv -->|"Lee/escribe SQLite y miniaturas"| disk
```

### Mapa de puertos y exposición de red

| Puerto | Servicio | Interfaz / Alcance | Autenticación |
| --- | --- | --- | --- |
| `TCP 8080` | `veredacam-server.exe` | LAN Privada (`LocalSubnet`) y opcional Tailscale (`100.64.0.0/10`) | Cookie `HttpOnly/SameSite=Strict` (visor), Bearer Token (cámaras), `X-Detector-Secret` + loopback (detector) |
| `TCP 8554` | `mediamtx.exe` (RTSP) | LAN Privada (`LocalSubnet`) + loopback | Hook HTTP `POST /internal/mediamtx-auth` validando `cameraId:token` |
| `TCP 8889` | `mediamtx.exe` (WHEP) | **Solo `127.0.0.1` (cerrado externamente)** | Solo consumido a través del proxy autenticado `/whep/{id}` de Go |
| `UDP 8189` | `mediamtx.exe` (WebRTC ICE) | LAN Privada / opcional Tailscale (`100.64.0.0/10`) | DTLS-SRTP nativo de WebRTC |
| Celulares | `ar.veredacam` | **Ningún puerto en escucha** | 100 % conexiones salientes |

---

## 4. Vista de Componentes (C4 — Nivel 3)

### 4.1 Subsistema Android (`android-camera/`)
- **`MainActivity` (Jetpack Compose):** gestiona permisos (`CAMERA`, `RECORD_AUDIO`, `POST_NOTIFICATIONS`), emparejamiento por QR offline (`ZXing 4.3.0`) o código manual, diagnóstico Camera2 y arranque/parada del servicio.
- **`CameraSpikeService` (`ForegroundService` tipo `camera|microphone`):** núcleo operativo 24/7. Mantiene `PARTIAL_WAKE_LOCK` y `WifiLock`, controla `RtspStream` (`RootEncoder 2.8.2` con `Camera2Source` + `MicrophoneSource`), supervisa `OrientationEventListener` con debounce de 900 ms, ejecuta degradación térmica escalonada (`40 °C` / `44 °C`), gestiona Standby remoto (`PAUSED`) y aplica controles en caliente (`zoom`, `exposure`, `lantern`, `autofocus`).
- **`ControlWsClient` (OkHttp 4.12):** cliente HTTP/WebSocket con backoff exponencial (1 s a 30 s) para emparejamiento, envío de `hello`/`heartbeat`/`stream_online` y recepción de `camera_settings`/`camera_control`.
- **`CameraCredentialsStore`:** persistencia cifrada del token de cámara mediante **Android Keystore (AES-256-GCM)**.
- **`HardwareProbe`:** consulta capacidades reales de Camera2 (`INFO_SUPPORTED_HARDWARE_LEVEL`, rangos FPS, foco manual, distancia focal, tamaño de sensor) y telemetría de batería (`BatteryManager`).

### 4.2 Subsistema Servidor de Control (`server/`)
- **`internal/config`:** carga de variables de entorno, autodetección de IP LAN real filtrando adaptadores VPN/virtuales (`VMware`, `VirtualBox`, `WSL`, `Docker`, `WARP`, `Tailscale`), y resolución portable de la carpeta de grabaciones en el Escritorio.
- **`internal/auth`:** hashing `argon2id` (`m=64MB, t=3, p=2`), generación CSPRNG de tokens de 32 bytes y códigos de emparejamiento de 6 caracteres sin ambigüedad visual, `RateLimiter` por IP y validación de loopback/`Origin`.
- **`internal/store`:** capa de persistencia SQLite en modo WAL sin CGO (`modernc.org/sqlite`), migraciones idempotentes, CRUD de cámaras, sesiones, códigos de un solo uso y eventos deduplicados por `PRIMARY KEY (id)`.
- **`internal/ws` (`Hub`):** multiplexor concurrente de conexiones `/ws/camera` y `/ws/viewer`, sincronización automática de `settings` al reconectar y propagación de `streamGen` para reconexión instantánea del visor al rotar una cámara.
- **`internal/api` (`Server`):** router `net/http` (Go 1.26), generación offline de QR (`go-qrcode`), proxy reverso WHEP (`/whep/{id}`), hook de autenticación de MediaMTX, generación de miniaturas JPEG de 320 px y servicio de clips `.mp4` con soporte de rangos HTTP (`http.ServeFile`).
- **`internal/notify` (`TelegramNotifier`):** envío asíncrono con reintentos de `sendPhoto` multipart cuando se configuran credenciales de bot.

### 4.3 Subsistema Detector y Grabador (`detector/`)
- **`pipeline.py` (lógica pura desacoplada):**
  - `MotionGate`: comparación en escala de grises `64×36` con chequeo periódico de seguridad cada 2 s.
  - `ProximityRule`: valida `score >= threshold`, centroide dentro de `ROI` y tamaño mínimo (`height_ratio` o `width_ratio`).
  - `IoUTracker`: asociación codiciosa por IoU (`>= 0,30`) con expiración TTL de 2,5 s.
  - `EventPipeline`: confirmación temporal (`2 de 3`), enfriamiento por cámara (omitido ante `track_id` nuevo), tope horario, selección del mejor cuadro (`score × height_ratio`) y extensión de clip hasta 30 s mientras la persona permanezca en escena.
- **`yolox_onnx.py` (`YoloxPersonDetector`):** preprocesado *letterbox* `416×416` BGR, inferencia thread-safe con `onnxruntime` CPU, decodificación de grillas multi-escala (strides `8/16/32`, 3549 anclas), filtrado exclusivo clase `0` (`person`) y NMS.
- **`clip_recorder.py` (`PreBufferRing` y `write_mp4_remux`):** anillo de paquetes crudos H.264/Opus de 5 s recortado sobre *keyframes* IDR y remuxeo directo a `.mp4` (`movflags=faststart`) con fallback automático a solo-video si falla el track de audio.
- **`main.py` (`CameraWorker`):** gestor multihilo que consulta `/internal/detector/config` cada 5 s, levanta o detiene workers según estado `online/PAUSED`, graba archivos en `grabaciones_camara_v1` y notifica eventos por `/internal/events`.

### 4.4 Subsistema Visor Web (`viewer/`)
- SPA liviana en HTML/CSS/JS sin dependencias externas (`index.html`, `styles.css`, `app.js`).
- Clase `CameraTile`: administra sesión WebRTC/WHEP independiente, backoff de reconexión, reconexión inmediata por `streamGen`, controles en vivo, captura local y editor interactivo de ROI (`pointerdown/move/up`) compensando automáticamente el *letterboxing* de `object-fit: contain`.

---

## 5. Estrategias transversales

### 5.1 Seguridad y modelo de amenazas

| Amenaza | Mitigación implementada |
| --- | --- |
| Explotación de celulares Android sin parches de seguridad | 0 puertos abiertos en los teléfonos; solo tráfico saliente hacia la PC. |
| Acceso no autorizado desde Internet | 0 puertos abiertos en el router; Firewall Windows restringido a `Profile=Private` + `LocalSubnet`; acceso remoto únicamente vía VPN WireGuard (`Tailscale 100.64.0.0/10`). |
| Fuerza bruta al login o códigos de emparejamiento | `argon2id` + `RateLimiter` (5 intentos/min en login, 10/min en emparejamiento) + códigos de 6 caracteres de un solo uso con TTL de 10 min. |
| Secuestro de WebSocket (CSWSH) o CSRF | Cookies `HttpOnly` + `SameSite=Strict` + validación explícita de header `Origin` en `/ws/viewer`. |
| Robo de credenciales de cámara | Tokens aleatorios de 32 bytes cifrados con Android Keystore (AES-GCM) en el teléfono y guardados solo como hash SHA-256 en SQLite. Revocación individual por cámara. |
| Publicación o lectura no autorizada en MediaMTX | `authMethod: http` en MediaMTX delegado a `/internal/mediamtx-auth` (loopback only); WHEP escuchando solo en `127.0.0.1:8889`. |
| Duplicación de eventos/notificaciones ante fallos de red | Ingesta idempotente (`INSERT OR IGNORE`) por `eventId` UUID generado por el detector. |

### 5.2 Resiliencia, concurrencia y gestión térmica
- **Aislamiento de callbacks en Android (`streamGeneration`):** cada instancia de `RtspStream` lleva un contador monotónico; cualquier callback asíncrono (`onDisconnect`, `onConnectionFailed`) de una instancia previa se descarta, eliminando *race conditions* de reconexión al rotar el dispositivo.
- **Protección de baterías antiguas (2018–2021):** pantalla apagada, sensor limitado a `10 fps` nativos, `iFrameInterval = 4 s`, freno escalonado (`>= 40 °C` -> `6 fps` y 50 % bitrate; `>= 44 °C` -> pausa hasta `<= 39 °C`) y Standby remoto (`⏸/▶`).
- **Tolerancia a caídas de red o reinicios:** reconexión exponencial independiente tanto en Android (RTSP + WS) como en cada recuadro del visor PC y en cada worker de Python.

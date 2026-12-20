# Veredacam

> Convierte celulares Android viejos en un sistema de cámaras de vigilancia 24/7 con detección de personas, sonido y grabación automática en tu PC — **sin suscripciones, sin nube y con la pantalla del celular apagada**.

![Android 8+](https://img.shields.io/badge/Android-8.0%2B%20(Kotlin%20%2F%20Compose)-3DDC84?logo=android&logoColor=white)
![Go](https://img.shields.io/badge/Server-Go%20%2B%20SQLite-00ADD8?logo=go&logoColor=white)
![Python ONNX](https://img.shields.io/badge/AI%20Detector-Python%20%2B%20ONNX%20CPU-3776AB?logo=python&logoColor=white)
![WebRTC](https://img.shields.io/badge/Live%20Video-WebRTC%20%2F%20MediaMTX-orange)
![Zero Cloud](https://img.shields.io/badge/Privacy-100%25%20Local%20LAN-22c55e)

---

## ¿Qué hace Veredacam?

En lugar de comprar cámaras IP o pagar mensualidades en la nube, **Veredacam** recicla los celulares Android viejos que ya tenés en casa (por ejemplo, Samsung Galaxy J6+, A10 o TCL 20B) y los conecta a tu PC por Wi-Fi local:

- **Ves todas las cámaras juntas en tu PC:** grilla en vivo adaptable (1, 2 o más cámaras lado a lado) con sonido en tiempo real.
- **Pantalla apagada para cuidar la batería:** una vez iniciada la cámara, podés apagar la pantalla del celular para mantenerlo frío y reducir el consumo.
- **Graba solo lo importante (con 5 segundos previos):** la PC detecta automáticamente cuando pasa una persona y guarda un video `.mp4` con sonido en tu Escritorio (`grabaciones_camara_v1`) que incluye **5 segundos antes** de la detección + **15 segundos después**.
- **Elegís exactamente qué zona vigilar:** dibujás con el mouse un rectángulo sobre el video en vivo (por ejemplo, tu vereda) para ignorar autos o la vereda de enfrente.
- **Controlás los celulares desde la PC:** zoom, rotación automática o manual (`0° / 90° / 180° / 270°`), brillo nocturno, linterna LED, autofoco, calidad/FPS y botón **Pausar / Encender (Standby)** sin moverte del escritorio.
- **Conexión en segundos con código QR:** escaneás el QR que aparece en tu PC desde el celular y queda vinculado sin escribir direcciones IP.
- **Privacidad total:** tus videos nunca pasan por servidores de terceros; todo queda guardado en tu propia computadora. Si querés ver tus cámaras desde afuera de casa (4G/5G), podés sumar acceso remoto cifrado sin abrir puertos en el router ([guía con Tailscale](docs/ACCESO_REMOTO.md)).

---

## ¿Qué necesitás para usarlo?

| Componente | Requisito mínimo |
| --- | --- |
| **Celulares cámara** | 1 o más teléfonos con **Android 8.0 o superior** (2 GB RAM o más) y Wi-Fi hogareño. |
| **PC monitor y servidor** | Una PC o notebook con **Windows** (incluso equipos antiguos con 4–8 GB RAM y sin placa de video dedicada, usando el modelo liviano `yolox_nano.onnx`). |
| **Red** | El mismo Wi-Fi local para los celulares y la PC. Costo de infraestructura: **USD 0**. |

---

## Descarga directa (sin instalar Go ni Python)

Descargá los dos instaladores listos para usar desde **[GitHub Releases](https://github.com/arielrz-dev/veredacam/releases/latest)**:

1. **En tu PC (Windows):** bajá **`Veredacam-Windows-v1.1.0.zip`**, descomprimilo en una carpeta fija (por ejemplo `C:\Veredacam`) y hacé doble clic en **`1_Configurar_y_Crear_Acceso_Directo.bat`**.
2. **En tus celulares Android viejos (8.0+):** bajá e instalá **`Veredacam-Android-v1.1.0.apk`**, abrí el monitor desde el ícono **Veredacam** de tu PC, tocá **`+ Emparejar cámara`** y escaneá el **código QR** desde el celular.

---

## Cómo empezar paso a paso (uso diario)

1. **Preparar los celulares viejos (recomendado):**
   - Activar **Modo Avión + Wi-Fi** (apaga el módem celular y baja la temperatura).
   - Excluir **Veredacam** del ahorro de batería y usar un cargador lento (`5V / 1A`) sin funda para cuidar la batería.
2. **Configuración inicial en la PC (una sola vez):**
   - Ejecutá **`1_Configurar_y_Crear_Acceso_Directo.bat`**: te pide elegir tu contraseña personal, crea el acceso directo **Veredacam** en tu Escritorio y configura el Firewall de Windows **únicamente para tu Wi-Fi doméstico**.
3. **Abrir el monitor en 1 clic:**
   - Doble clic en el acceso directo **Veredacam** del Escritorio (o `Iniciar_Veredacam.bat`). Se abre como ventana de aplicación limpia.
4. **Conectar cada celular por QR:**
   - En el monitor hacé clic en **`+ Emparejar cámara`**.
   - En la app del celular tocá **`Escanear QR desde la PC`**, apuntá al código y luego tocá **`Iniciar cámara`** (después podés apagar la pantalla).
5. **Marcar tu zona de vigilancia:**
   - Tocá **`⬚ Zona`** en la cámara, arrastrá el rectángulo sobre el área que querés vigilar y guardá. Cada persona que entre en esa zona generará automáticamente un video `.mp4` en **`Escritorio\grabaciones_camara_v1`** y en la pestaña **Grabaciones**.

---

## Para reclutadores y desarrolladores: arquitectura e ingeniería

Este proyecto fue diseñado y validado con hardware real antiguo bajo restricciones estrictas de **CPU, RAM, temperatura de batería y seguridad en red local**.

### Arquitectura general

```mermaid
flowchart LR
    cam1["Android Camera 1 (H.264 HW + Opus, screen OFF)"]
    cam2["Android Camera 2 (H.264 HW + Opus, screen OFF)"]

    subgraph PC["PC Monitor & Server (Local LAN)"]
        mtx["MediaMTX (Zero-Transcode Broker)"]
        det["Python Detector (ONNX Runtime CPU + 5s MP4 Ring)"]
        srv["Go Control Server (REST, WebSockets, SQLite, Auth)"]
        ui["Web Multi-Cam Viewer (Adaptive 2x1 / 2x2)"]
    end

    cam1 -->|"RTSP push TCP (outbound only)"| mtx
    cam2 -->|"RTSP push TCP (outbound only)"| mtx
    cam1 <-->|"WS telemetry & remote controls"| srv
    cam2 <-->|"WS telemetry & remote controls"| srv

    mtx -->|"Loopback HTTP auth hook"| srv
    mtx -->|"RTSP loopback"| det
    mtx -->|"WHEP WebRTC (via Go proxy)"| ui

    det -->|"Idempotent POST /internal/events"| srv
    srv <-->|"HTTP + WS live status & alerts"| ui
```

### Decisiones técnicas destacadas

1. **Offload de cómputo al PC (Edge-to-LAN) sin recodificación:**
   - En lugar de ejecutar modelos de visión por computadora sobre CPUs móviles de 2018 (Snapdragon 425 / Helio P22), los teléfonos solo usan su codificador H.264 por hardware (`Camera2 -> MediaCodec`, cero copias CPU) con pantalla apagada.
   - **MediaMTX** reempaqueta el stream original sin transcodificar hacia el visor web (WebRTC/WHEP) y hacia el detector local (RTSP loopback), funcionando incluso en GPUs sin encoder por hardware (como la AMD RX 6400).
2. **Pre-buffer de 5 segundos en RAM sin recodificar:**
   - El worker Python mantiene un anillo en memoria con los últimos 5 s de paquetes H.264/Opus alineados a *keyframes* IDR. Al confirmarse una detección (2 de 3 cuadros + filtro ROI + tracking IoU), remuxea el clip `.mp4` (`faststart`) con 0 % de recodificación de video.
3. **Protección térmica activa y resiliencia en Android:**
   - Servicio en primer plano (`camera|microphone`) con `PARTIAL_WAKE_LOCK` + `WifiLock`, reconexión exponencial blindada contra *race conditions* por generación de stream, degradación térmica escalonada (`>= 40 °C` reduce a `6 fps` y mitad de bitrate; `>= 44 °C` pausa hasta enfriar) y Standby remoto (`⏸/▶`).
4. **Seguridad por diseño (Zero Trust en LAN):**
   - **0 puertos abiertos** en los celulares (solo conexiones salientes) y **0 puertos abiertos** en el router.
   - Credenciales de dueño con `argon2id`, rate limiting por IP, cookies `HttpOnly` + `SameSite=Strict`, validación estricta de header `Origin` en WebSockets, tokens de cámara de 32 bytes cifrados con **Android Keystore (AES-GCM)** y almacenados como hash SHA-256 en SQLite.
   - Ingesta de eventos idempotente por `eventId` UUID (evita duplicados ante reintentos) y reglas de Firewall Windows limitadas a `Private / LocalSubnet` (y `100.64.0.0/10` si se habilita Tailscale).

### Benchmarks reales medidos (Fase 0)

Medidos sobre hardware real (**PC:** Intel Core i5-7600 + RX 6400 · **Celulares:** TCL 20 B Android 11 `LEVEL_3` y Samsung Galaxy J6+ Android 10 `LEGACY`; detalle completo en [docs/FASE0.md](docs/FASE0.md)):

| Escenario medido | CPU total PC | RAM residente | Resultado |
| --- | --- | --- | --- |
| 3 cámaras 720p con escena quieta (`MotionGate`) | **1,70 %** | **177 MB** | Inferencia omitida en reposo |
| 2 cámaras 720p en movimiento simultáneo (`yolox_tiny.onnx`) | **19,89 %** | **193 MB** | ~3 fps por cámara |
| 3 cámaras 720p en movimiento simultáneo (`yolox_tiny.onnx`) | **27,54 %** | **218 MB** | ~3 fps por cámara |
| 3 cámaras 720p en modo liviano (`yolox_nano.onnx`) | **19,01 %** | **198 MB** | 15 ms media / ideal PCs chicas |
| App Android transmitiendo H.264 HW + Opus (pantalla apagada) | — | **86,6 MB PSS** | ~36,4 °C estable a 10 fps |

### Stack tecnológico y estructura del monorepo

```text
veredacam/
├── android-camera/   # Kotlin, Jetpack Compose, minSdk 26, RootEncoder 2.8.2, OkHttp, ZXing QR offline
├── server/           # Go 1.26 (net/http, coder/websocket, modernc.org/sqlite sin CGO, argon2id, go-qrcode)
├── detector/         # Python 3.13, ONNX Runtime CPU (YOLOX Apache-2.0), PyAV pre-buffer MP4 remuxer
├── viewer/           # HTML/CSS/JS vanilla (grilla adaptable WebRTC/WHEP, controles remotos, editor ROI)
├── deploy/           # MediaMTX config, scripts Windows (1-clic, firewall LAN, Tailscale, autostart)
└── docs/             # Documentación de entrega (SAD, ADR, UML/ER, API, manual, benchmarks)
```

### Documentación técnica de entrega

El paquete completo de documentación formal del proyecto (estándares **arc42**, **C4**, **UML 2.5** y **ADR**) se encuentra en `docs/`:

| Documento | Contenido |
| --- | --- |
| [docs/ARQUITECTURA.md](docs/ARQUITECTURA.md) | Documento de Arquitectura de Software (SAD): requisitos RF/RNF, vistas C4 (Contexto, Contenedores, Componentes), despliegue y modelo de seguridad. |
| [docs/ADR.md](docs/ADR.md) | 8 Architecture Decision Records justificando cada elección tecnológica y las alternativas descartadas. |
| [docs/DIAGRAMAS.md](docs/DIAGRAMAS.md) | Diagrama Entidad-Relación (SQLite), 4 diagramas de secuencia, 4 diagramas de clases por subsistema y máquina de estados Android. |
| [docs/API_Y_PROTOCOLOS.md](docs/API_Y_PROTOCOLOS.md) | Especificación completa de endpoints REST, proxy WHEP, WebSockets (`/ws/camera`, `/ws/viewer`), hooks internos y políticas de seguridad. |
| [docs/MANUAL_OPERACION_Y_PRUEBAS.md](docs/MANUAL_OPERACION_Y_PRUEBAS.md) | Manual de instalación y operación 24/7 (Samsung/TCL), reporte de pruebas verificadas y matriz de trazabilidad de requisitos. |
| [docs/FASE0.md](docs/FASE0.md) | Benchmarks reales medidos sobre PC (i5-7600 + RX 6400) y celulares Android antiguos. |
| [docs/ACCESO_REMOTO.md](docs/ACCESO_REMOTO.md) | Guía paso a paso para acceso remoto cifrado desde 4G/5G con Tailscale sin abrir puertos en el router. |

---

## Compilación y pruebas (desarrollo)

### Requisitos de compilación
- Go `1.22+` (probado en `1.26.1`), Python `3.11+` (probado en `3.13.1`), JDK `17` y Android SDK (`API 35`).
- Descargar [MediaMTX v1.22.1](https://github.com/bluenviron/mediamtx/releases) en `deploy/bin/mediamtx.exe` y `yolox_tiny.onnx` (o `yolox_nano.onnx`, Apache-2.0) de [YOLOX Releases](https://github.com/Megvii-BaseDetection/YOLOX/releases/tag/0.1.1rc0) en `detector/models/`.

### Correr pruebas automatizadas

```powershell
# 1. Servidor Go (API REST, auth, pairing QR, hook MediaMTX, idempotencia de eventos y Origin WS)
cd server
go test -v ./...

# 2. Detector Python (MotionGate, ProximityRule/ROI, IoUTracker, EventPipeline y PreBufferRing)
cd detector
.\.venv\Scripts\python.exe -m unittest discover -v

# 3. App Android (compilación APK debug)
cd android-camera
.\gradlew.bat assembleDebug
```

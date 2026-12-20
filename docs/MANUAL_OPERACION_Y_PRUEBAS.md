# Manual de Operación, Despliegue y Reporte de Pruebas — Veredacam

Versión del software: `v1.1.0`  
Plataformas objetivo: **Windows 10/11 (x64)** como servidor/monitor y **Android 8.0+ (API 26+)** como nodo cámara.

---

## Parte I — Manual de Instalación y Operación (Usuario y Operador)

### 1. Requisitos de hardware y red

| Rol | Requisito mínimo | Configuración probada en producción |
| --- | --- | --- |
| **PC Monitor y Servidor** | Windows 10/11 64-bit, CPU 4 núcleos, 4–8 GB RAM, sin GPU dedicada (usar `yolox_nano.onnx`) | Intel Core i5-7600, AMD RX 6400 (sin encoder HW), 32 GB RAM |
| **Celulares Cámara** | Android 8.0 (API 26) o superior, 2 GB RAM, Wi-Fi 2.4/5 GHz | Samsung Galaxy J6+ (Android 10, `LEGACY`), TCL 20 B / 6159A (Android 11, `LEVEL_3`) |
| **Red local** | Misma red Wi-Fi privada (LAN) entre PC y celulares | LAN hogareña `192.168.x.0/24` (0 puertos abiertos en router) |

---

### 2. Instalación en la PC (paquete autocontenido)

No requiere instalar Go, Python ni herramientas de desarrollo:

1. Descargar **`Veredacam-Windows-v1.1.0.zip`** desde [GitHub Releases](https://github.com/arielrz-dev/veredacam/releases/latest).
2. Descomprimir en una carpeta fija sin permisos especiales (por ejemplo `C:\Veredacam`).
3. Ejecutar **`1_Configurar_y_Crear_Acceso_Directo.bat`** (una sola vez):
   - Solicita la contraseña personal del monitor (mínimo 8 caracteres, almacenada como hash `argon2id`).
   - Genera un secreto criptográfico local `VEREDACAM_DETECTOR_SECRET` y persiste la configuración en `data\veredacam.env`.
   - Crea el acceso directo **Veredacam** en el Escritorio de Windows.
   - Configura reglas de Firewall de Windows restringidas exclusivamente al perfil **Privado (`LocalSubnet`)** para `TCP 8080`, `TCP 8554` y `UDP 8189`.
4. Para uso diario: hacer doble clic en el ícono **Veredacam** del Escritorio (o en `Iniciar_Veredacam.bat`). El lanzador inicia `mediamtx.exe`, `veredacam-server.exe` y `veredacam-detector.exe` en segundo plano y abre el monitor en modo aplicación limpia (`--app`).
5. Para apagar los tres procesos ordenadamente: ejecutar **`Detener_Veredacam.bat`**.

---

### 3. Instalación y emparejamiento en celulares Android

1. Descargar e instalar **`Veredacam-Android-v1.1.0.apk`** en cada celular reciclado (habilitando *Instalar apps desconocidas* si Android lo solicita).
2. Abrir la app y otorgar permisos de **Cámara**, **Micrófono** y **Notificaciones**.
3. En el monitor de la PC: hacer clic en **`+ Emparejar cámara`**. Aparecerá un **código QR** y un código manual de 6 caracteres válido por 10 minutos.
4. En el celular: tocar **`Escanear QR desde la PC`** y apuntar a la pantalla (o ingresar manualmente la URL del servidor y el código de 6 caracteres).
5. Tocar **`Iniciar cámara`**. Una vez que el estado muestre `STREAMING` y aparezca el video en la PC, **apagar la pantalla con el botón de encendido**: la cámara continuará transmitiendo en segundo plano.

---

### 4. Operación diaria del monitor web

- **Grilla en vivo:** se adapta automáticamente a 1, 2 o más cámaras (`1x1`, `2x1`, `2x2`), mostrando estado en línea, porcentaje y temperatura de batería, estado de carga, bitrate en vivo (`kbps`) y orientación actual.
- **Audio independiente:** cada cámara inicia silenciada por política del navegador; activar el botón de parlante en las cámaras que se desean escuchar simultáneamente.
- **Controles remotos (botón `Controles`):**
  - **Zoom** y **Brillo / Exposición** en vivo (ajustados a los límites reales `zoomMax` y `exposureMin/Max` de cada teléfono).
  - **Orientación:** `Auto` (gira siguiendo el sensor físico) o bloqueo manual (`0°`, `90°`, `180°`, `270°`).
  - **Calidad y FPS:** `480p / 720p / 1080p` y `10 / 12 / 15 fps`.
  - **Linterna LED**, **Autofoco**, **Micrófono**, **Reinicio suave**, **Renombrar** y **Quitar**.
  - **Standby remoto (`⏸ / ▶`):** detiene el sensor de cámara y el encoder H.264 del celular manteniendo el canal de control vivo, permitiendo encender o apagar la vigilancia desde la PC en cualquier momento.
- **Zona de vigilancia (botón `⬚ Zona`):** activa un lienzo sobre el video en vivo para arrastrar un rectángulo sobre el área exacta a vigilar (por ejemplo, la vereda propia). Al guardar, el detector ignora personas fuera de esa zona.
- **Grabaciones y carpeta local:** cada detección confirmada guarda un video `.mp4` con sonido (5 s previos + 15 s posteriores, hasta 30 s) y la foto `.jpg` de mayor nitidez en **`Escritorio\grabaciones_camara_v1\YYYY-MM-DD\`** y aparece en la pestaña **Grabaciones** del visor. La retención automática depura eventos con más de 30 días.

---

### 5. Guía de optimización 24/7 para celulares reciclados

Para maximizar la estabilidad y proteger la batería en operación continua:

1. **Modo Avión + Wi-Fi:** encender Modo Avión y volver a activar únicamente Wi-Fi. Apagar la radio celular reduce drásticamente el consumo y el calentamiento.
2. **Alimentación y disipación:** quitar la funda, ubicar el teléfono fuera del sol directo y usar un cargador lento de **`5 V / 1 A`** (evitar carga rápida). Opcionalmente usar un enchufe inteligente programado para ciclar carga (ej. 1 h encendido / 2 h apagado) en equipos sin límite nativo al 80 %.
3. **Configuración recomendada de stream:** `720p` a `10 fps` y `1800 kbps` ofrece el mejor equilibrio entre legibilidad facial/vestimenta y baja temperatura (`30–36 °C`).
4. **Exclusiones de ahorro de batería por fabricante (crítico):**
   - **Samsung (One UI — J6+, A10):** *Ajustes -> Cuidado del dispositivo -> Batería -> Límites de uso en segundo plano ->* desactivar suspensión automática y agregar **Veredacam** a *Apps que nunca duermen*.
   - **TCL (Android 11 — TCL 20 B / 6159A):** el gestor propietario **Smart Manager (`com.tct.onetouchbooster`)** cierra procesos en segundo plano agresivamente (incluso servicios en primer plano tras ~2 s al apagar la pantalla). Debe excluirse **Veredacam** en *Smart Manager -> Batería -> Protección de inicio automático / Lista blanca*. Adicionalmente, en dispositivos gestionados por `adb`, se recomienda aplicar:
     ```powershell
     adb shell dumpsys deviceidle whitelist +ar.veredacam
     adb shell appops set ar.veredacam RUN_IN_BACKGROUND allow
     adb shell appops set ar.veredacam RUN_ANY_IN_BACKGROUND allow
     adb shell appops set ar.veredacam WAKE_LOCK allow
     adb shell am set-standby-bucket ar.veredacam active
     ```
5. **Protección térmica automática:** si la batería alcanza `40 °C`, la app baja automáticamente a `6 fps` y 50 % del bitrate (`THERMAL_THROTTLED`); si alcanza `44 °C`, pausa el stream hasta descender a `39 °C` (`THERMAL_PAUSED`).

---

### 6. Acceso remoto cifrado opcional (desde 4G/5G)

Para ver las cámaras fuera del hogar sin abrir puertos en el router ni exponer el servidor a Internet público, utilizar **Tailscale** siguiendo la guía paso a paso en [`ACCESO_REMOTO.md`](ACCESO_REMOTO.md). El script `deploy/habilitar-tailscale.ps1` restringe el Firewall exclusivamente a la subred CGNAT de Tailscale (`100.64.0.0/10`) y agrega el origen autorizado de la IP Tailscale al servidor Go.

---

### 7. Resolución de problemas comunes (Troubleshooting)

| Síntoma | Causa probable | Solución |
| --- | --- | --- |
| El celular se desconecta ~2 s después de apagar la pantalla (TCL / Xiaomi / Huawei) | Gestor OEM de batería (`com.tct.onetouchbooster` u otro) mata el proceso en segundo plano | Agregar `Veredacam` a lista blanca del gestor OEM y desactivar optimización de batería (ver sección 5.4). |
| El visor muestra *Cámara desconectada* pero el celular dice `STREAMING` | El PC cambió de IP LAN (DHCP) o MediaMTX no está corriendo | Asignar reserva DHCP a la PC en el router; verificar que `mediamtx.exe` esté ejecutándose o reiniciar con `Detener_Veredacam.bat` + `Iniciar_Veredacam.bat`. |
| La app no encuentra la PC al escanear QR estando con VPN activa en la PC | El servidor tomó una IP virtual de VPN si se forzó manualmente `VEREDACAM_RTSP_HOST` | Dejar `VEREDACAM_RTSP_HOST` vacío para que el servidor autodetecte la interfaz Wi-Fi/Ethernet `192.168.x.x` ignorando adaptadores virtuales. |
| La grabación no se dispara al pasar alguien | La persona cruza fuera del rectángulo ROI o es muy pequeña (`heightRatioMin`) | Abrir `⬚ Zona` y ampliar el rectángulo; opcionalmente reducir `scoreThreshold` (ej. `0.40`) o `heightRatioMin` (`0.15`). |
| Alto uso de CPU en PCs muy antiguas | Modelo `yolox_tiny.onnx` corriendo sobre CPU de 2 núcleos con varias cámaras en movimiento | Reemplazar el modelo configurado por `yolox_nano.onnx` (reducción de latencia de inferencia de ~67 ms a ~18 ms). |

---

## Parte II — Guía de Compilación y Empaquetado (Desarrolladores)

### 1. Prerrequisitos de compilación
- **Go** `1.22+` (verificado en `1.26.1`)
- **Python** `3.11+` (verificado en `3.13.1`)
- **JDK 17** y **Android SDK (`compileSdk 35`, `minSdk 26`)**
- Binarios externos (no versionados en Git):
  - `deploy/bin/mediamtx.exe` ([MediaMTX v1.22.1](https://github.com/bluenviron/mediamtx/releases))
  - `detector/models/yolox_tiny.onnx` y/o `yolox_nano.onnx` ([YOLOX 0.1.1rc0, Apache-2.0](https://github.com/Megvii-BaseDetection/YOLOX/releases/tag/0.1.1rc0))

### 2. Construcción del release completo
```powershell
# Compila Go (veredacam-server.exe), empaqueta Python standalone (PyInstaller),
# firma el APK Release Android (RSA-2048) y arma el ZIP distribuible Windows.
.\deploy\build-release.ps1
```

---

## Parte III — Estrategia y Reporte de Pruebas Verificadas

### 1. Pruebas automatizadas unitarias e integración

| Suite | Comando ejecutado | Cobertura verificada | Resultado |
| --- | --- | --- | --- |
| **Servidor Go** (`server/`) | `go test -v ./...` | Auth `argon2id` y cookies `HttpOnly`, rate limiting, generación y canje de códigos QR de un solo uso, CRUD cámaras, controles y ajustes, hook `/internal/mediamtx-auth` (`publish` válido/inválido y `read` loopback vs externo), idempotencia `POST /internal/events`, y validación estricta de `Origin` en `/ws/viewer`. | **PASS** (`0,505 s`) |
| **Detector Python** (`detector/`) | `python -m unittest discover -v` | `MotionGate` (supresión en reposo + heartbeat de seguridad), `ProximityRule` (filtro ROI + tamaño alto/ancho), `IoUTracker` (identidad estable y expiración TTL), `EventPipeline` (confirmación 2 de 3 cuadros, cooldown y extensión de ventana) y `PreBufferRing` (recorte limpio en fronteras keyframe IDR). | **PASS** (`4/4`, `0,002 s`) |
| **Compilación y firma Android** | `gradlew assembleRelease` + `apksigner verify` | Integración Kotlin `2.3.21` + `RootEncoder 2.8.2` + `ZXing 4.3.0`, firma criptográfica RSA-2048 verificada (`11,56 MB`). | **PASS** |
| **Smoke test binario PyInstaller** | `veredacam-detector.exe --self-test` | Arranque sin Python instalado en el sistema y carga del modelo `yolox_tiny.onnx` en `121 ms`. | **PASS** |

### 2. Pruebas de rendimiento, carga y resistencia en hardware real

Resultados medidos y documentados en [`FASE0.md`](FASE0.md) y `docs/phase0_pc_benchmark.json`:

| Prueba / Escenario | Hardware | Métrica medida | Criterio de aceptación | Estado |
| --- | --- | --- | --- | --- |
| 3 cámaras 720p en escena quieta (`MotionGate`) | i5-7600 + RX 6400 | **1,70 % CPU**, **177,4 MB RAM** | `< 15 % CPU` en reposo | **APROBADO** |
| 2 cámaras 720p en movimiento (`yolox_tiny.onnx`) | i5-7600 + RX 6400 | **19,89 % CPU**, **193,1 MB RAM**, inferencia media `63,18 ms` (p95 `86,42 ms`) | `< 50 % CPU` | **APROBADO** |
| 3 cámaras 720p en movimiento (`yolox_tiny.onnx`) | i5-7600 + RX 6400 | **27,54 % CPU**, **217,7 MB RAM**, inferencia media `67,12 ms` (p95 `105,13 ms`) | `< 50 % CPU` | **APROBADO** |
| 3 cámaras 720p en modo liviano (`yolox_nano.onnx`) | i5-7600 + RX 6400 | **19,01 % CPU**, **198,0 MB RAM**, inferencia media `17,67 ms` (p95 `26,13 ms`) | Operación fluida en PCs modestas | **APROBADO** |
| Consumo de memoria y temperatura Android | TCL 20 B (Android 11, Helio P22) | **86,6 MB PSS**, **36,4 °C** a 10 fps | `< 150 MB PSS`, `< 40 °C` | **APROBADO** |
| Prueba de resistencia continua (11 h nocturnas) | Samsung Galaxy J6+ (Android 10, Snapdragon 425) | **11 h continuas**, **85 % batería**, **30,2 °C** estables | Operación 24/7 sin caídas ni sobrecalentamiento | **APROBADO** |
| Prueba E2E de grabación `.mp4` real con pre-buffer | TCL 20 B -> MediaMTX -> Detector -> Escritorio | Clip `20-29-31_f4ef33d9450a.mp4` (`19,7 s`, `11,2 MB`, `H.264 + Opus`, `542` paquetes pre-buffer) + captura `160,6 KB` `.jpg` | Video reproducible con 5 s previos y audio sincronizado | **APROBADO** |

---

## Parte IV — Matriz de Trazabilidad de Requisitos

| ID | Requisito | ADR asociado | Módulos / Archivos clave | Evidencia de verificación |
| --- | --- | --- | --- | --- |
| **RF-01** | Streaming H.264 HW + audio con pantalla apagada 24/7 | ADR-01, ADR-02, ADR-04 | `CameraSpikeService.kt`, `HardwareProbe.kt` | Prueba 11 h J6+ (`30,2 °C`) y TCL (`86,6 MB PSS`) |
| **RF-02** | Emparejamiento QR offline / código 6 caracteres | ADR-07 | `api.go`, `auth.go`, `MainActivity.kt`, `CameraCredentialsStore.kt` | `go test` + emparejamiento en vivo TCL y J6+ |
| **RF-03** | Visualización simultánea multicámara en PC con audio | ADR-02, ADR-06 | `viewer/app.js`, `viewer/index.html`, `deploy/mediamtx.yml` | Grilla en vivo 2x1/2x2 WHEP (`~300 ms`) |
| **RF-04** | Controles remotos en vivo y Standby (`⏸/▶`) | ADR-03, ADR-04 | `api.go`, `ws/hub.go`, `CameraSpikeService.kt`, `viewer/app.js` | Pruebas en vivo de zoom, exposición, rotación, linterna y pausa |
| **RF-05** | Detección de personas dentro de zona ROI visual | ADR-01, ADR-05 | `detector/pipeline.py`, `detector/yolox_onnx.py`, `viewer/app.js` | `unittest` (`4/4` PASS) + calibración visual en vivo |
| **RF-06** | Grabación `.mp4` con pre-buffer 5 s + audio en Escritorio | ADR-05 | `detector/clip_recorder.py`, `detector/main.py`, `config.go` | Clip real `19,7 s` / `11,2 MB` reproducido y validado |
| **RF-07** | Gestión de eventos, retención 30 d y Telegram opcional | ADR-03, ADR-06 | `store.go`, `api.go`, `notify/telegram.go`, `viewer/app.js` | `go test` idempotencia + pestaña Grabaciones en visor |
| **RF-08** | Acceso remoto cifrado sin abrir puertos en router | ADR-07 | `deploy/habilitar-tailscale.ps1`, `docs/ACCESO_REMOTO.md` | Reglas de Firewall `100.64.0.0/10` + `AllowedOrigins` |
| **RNF-01..07** | Latencia `<1s`, RAM `<150MB`, CPU `<50%`, 0% transcoding, seguridad LAN, instaladores portables | ADR-01..ADR-08 | Todos los subsistemas + `deploy/build-release.ps1` | Benchmarks Fase 0 + Release público `v1.1.0` |

---

## Referencias cruzadas
- Documento de arquitectura (SAD): [`ARQUITECTURA.md`](ARQUITECTURA.md)
- Registro de decisiones arquitectónicas: [`ADR.md`](ADR.md)
- Diagramas UML 2.5 y modelo ER: [`DIAGRAMAS.md`](DIAGRAMAS.md)
- Especificación de API y WebSockets: [`API_Y_PROTOCOLOS.md`](API_Y_PROTOCOLOS.md)
- Acceso remoto con Tailscale: [`ACCESO_REMOTO.md`](ACCESO_REMOTO.md)
- Benchmarks de hardware real: [`FASE0.md`](FASE0.md)

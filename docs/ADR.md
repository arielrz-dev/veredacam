# Registro de Decisiones de Arquitectura (ADR) — Veredacam

Este documento registra las decisiones técnicas fundamentales tomadas durante el diseño e implementación de **Veredacam**, incluyendo el contexto, las alternativas evaluadas y los tradeoffs aceptados.

---

## ADR-001: Procesamiento Edge-to-LAN en PC (Opción B) vs. Detección en celulares (Opción A)

- **Estado:** Aceptada
- **Contexto:** El diseño inicial contemplaba ejecutar inferencia de personas (`MediaPipe EfficientDet-Lite0`) dentro de teléfonos antiguos (Galaxy J6+ con Snapdragon 425 de 2018, Galaxy A10 con 2 GB de RAM) y transmitir video únicamente bajo demanda hacia un visor remoto. Al definir que el uso principal sería un **monitor fijo en PC en red local** mirando 2 o más cámaras simultáneamente 24/7, mantener inferencia + codificación H.264 continua sobre los teléfonos generaría estrés térmico elevado y riesgo de hinchazón de baterías antiguas.
- **Alternativas evaluadas:**
  1. *Opción A (detección en celulares):* tolera apagar la PC, pero exige CPU/RAM/calor constantes en hardware móvil de 2018–2019 y limita el modelo a `EfficientDet-Lite0`.
  2. *Opción B (celulares solo capturan/codifican H.264 HW, PC detecta y graba):* traslada la inferencia a la PC (Intel i5-7600 + 32 GB RAM) y permite modelos más precisos (`YOLOX-Tiny`) y pre-buffer de video `.mp4`.
- **Decisión:** Adoptar **Opción B**.
- **Consecuencias:**
  - *Positivas:* la app Android bajó a **86,6 MB PSS** y opera entre **30 °C y 36 °C** con pantalla apagada; se eliminó MediaPipe y la galería local de los celulares; se habilitó grabación `.mp4` con pre-buffer de 5 s.
  - *Tradeoff aceptado:* la detección depende de que la PC monitor permanezca encendida durante el horario de vigilancia.

---

## ADR-002: RTSP TCP saliente + MediaMTX + Proxy WHEP vs. WebRTC P2P directo desde Android

- **Estado:** Aceptada
- **Contexto:** Con la Opción B, la PC necesita consumir cada cámara desde **dos clientes simultáneos**: el visor web multicámara y el worker detector Python. Con WebRTC P2P directo (`Teléfono -> Navegador`), el servidor no tiene acceso a los cuadros para detectar personas ni grabar clips sin duplicar conexiones en el teléfono.
- **Alternativas evaluadas:**
  1. *WebRTC P2P desde Android (`libwebrtc` / `stream-webrtc-android`):* pesado en RAM (~40 MB nativos), obligaría a abrir múltiples `PeerConnection` en el teléfono (visor PC + detector + visores extra).
  2. *RTSP Pull (servidor corriendo en el teléfono):* descartado por seguridad, ya que abre puertos entrantes en dispositivos Android sin parches de seguridad.
  3. *RTSP Push TCP saliente (`RootEncoder 2.8.2`) → MediaMTX (zero-transcoding) → WHEP (visor) + RTSP loopback (detector):* una única conexión saliente por teléfono y distribución sin recodificación en PC.
- **Decisión:** Adoptar **RTSP Push sobre TCP hacia MediaMTX**, con **WHEP** proxied por el servidor Go para el navegador.
- **Consecuencias:**
  - *Positivas:* 0 puertos abiertos en los teléfonos; cada teléfono emite un solo stream sin importar cuántos visores miren; MediaMTX consume `< 1 % CPU` y `~31 MB RAM`; evita recodificación en PC (crítico porque la AMD RX 6400 no posee encoder de video por hardware).
  - *Tradeoff aceptado:* requiere ejecutar el binario de MediaMTX junto al servidor Go (mitigado con el lanzador 1-clic y el paquete portable).

---

## ADR-003: Inferencia ONNX Runtime en CPU (`YOLOX-Tiny / Nano`) vs. GPU AMD / Ultralytics YOLO

- **Estado:** Aceptada
- **Contexto:** La PC objetivo cuenta con un Intel Core i5-7600 y una Sapphire Radeon RX 6400 (Navi 24). Se requiere detección confiable de personas (incluso de noche o parcialmente visibles) con licencia permisiva y fácil distribución a terceros.
- **Alternativas evaluadas:**
  1. *Ultralytics YOLOv8/v11:* descartado por licencia **AGPL-3.0**.
  2. *Inferencia en GPU AMD (ROCm / DirectML):* descartado porque la RX 6400 (Navi 24) carece de soporte oficial ROCm y agrega fragilidad de drivers en Windows sin necesidad real para 2–3 cámaras.
  3. *ONNX Runtime en CPU con `YOLOX-Tiny` (principal) y `YOLOX-Nano` (respaldo) de Megvii:* licencia **Apache-2.0**, binario portátil sin dependencias de GPU.
- **Decisión:** Adoptar **ONNX Runtime CPU** con `yolox_tiny.onnx` por defecto y `yolox_nano.onnx` para PCs de bajos recursos, precedido por un `MotionGate` de `64×36`.
- **Consecuencias:**
  - *Positivas:* medido en Fase 0 en **1,7 % CPU** en reposo (3 cámaras) y **19,9 % CPU** con 2 cámaras en movimiento simultáneo; funciona en cualquier PC/notebook Windows sin GPU dedicada; licencia permisiva limpia.
  - *Tradeoff aceptado:* en escenas con 4+ cámaras en movimiento simultáneo conviene cambiar a `yolox_nano.onnx` o reducir `detectFps`.

---

## ADR-004: Pre-buffer de 5 segundos en RAM sin recodificación (`PyAV`) para clips `.mp4`

- **Estado:** Aceptada
- **Contexto:** Una foto JPEG aislada suele perder el momento exacto en que una persona arroja un objeto o deja una bolsa en la vereda. Sin embargo, grabar video 24/7 llena el disco rápido y recodificar video en CPU saturaría PCs modestas.
- **Alternativas evaluadas:**
  1. *Solo capturas JPEG:* insuficiente para reconstruir la acción completa.
  2. *Grabación continua 24/7 por segmentos:* alto desgaste de disco y dificultad para ubicar eventos.
  3. *Anillo circular en RAM de 5 s de paquetes crudos H.264/Opus + remuxeo directo a `.mp4` (`faststart`) al detectar persona:* captura 5 s previos + 15 s posteriores (hasta 30 s) con audio y 0 % recodificación.
- **Decisión:** Implementar `PreBufferRing` alineado a *keyframes* IDR y exportación `write_mp4_remux` hacia `Escritorio\grabaciones_camara_v1`.
- **Consecuencias:**
  - *Positivas:* `< 5 MB` de RAM por cámara para el anillo de 5 s, 0 % CPU de codificación, archivos `.mp4` reproducibles directamente en navegadores, VLC y Windows Media Player.
  - *Tradeoff aceptado:* el inicio exacto del clip se alinea al *keyframe* inmediatamente anterior (con `iFrameInterval = 4 s`, el pre-buffer real oscila entre 5 s y 8 s, lo cual resulta favorable para no perder contexto).

---

## ADR-005: Plano de control en Go + SQLite sin CGO y Visor Web vanilla

- **Estado:** Aceptada
- **Contexto:** El sistema debe ser mantenible por una sola persona, compilar a un binario simple en Windows sin toolchain C/C++, y distribuirse fácilmente en un paquete portable.
- **Alternativas evaluadas:**
  1. *Node.js / Express + React + Postgres:* mayor cantidad de dependencias, tiempo de build y huella de RAM.
  2. *App nativa de escritorio (Electron / C#):* duplica mantenimiento y dificulta abrir el visor desde otro dispositivo de la LAN o remotamente por Tailscale.
  3. *Go (`net/http` + `coder/websocket` + `modernc.org/sqlite`) + HTML/CSS/JS vanilla:* un solo ejecutable de ~15 MB, SQLite sin CGO en modo WAL, y visor web abierto en modo `--app` (ventana limpia de escritorio).
- **Decisión:** Adoptar **Go + SQLite sin CGO + Visor Web sin framework**.
- **Consecuencias:**
  - *Positivas:* despliegue trivial, pruebas rápidas (`go test` en `< 0,5 s` con SQLite en memoria), mismo visor utilizable en PC o en el navegador de un teléfono adicional en LAN.
  - *Tradeoff aceptado:* el manejo del DOM en `viewer/app.js` es imperativo y requiere disciplina al crecer en pantallas complejas.

---

## ADR-006: Audio unidireccional Opus (API 29+) con fallback G.711 A-law (API 26–28)

- **Estado:** Aceptada
- **Contexto:** El usuario necesita escuchar en tiempo real lo que ocurre en la vereda (ruidos de bolsas, voces, golpes) tanto en el monitor en vivo como en los clips `.mp4`, manteniendo la restricción de **cero recodificación** en MediaMTX hacia WebRTC (Chrome/Edge no soporta AAC nativo en WebRTC).
- **Alternativas evaluadas:**
  1. *AAC:* ampliamente soportado en Android, pero incompatible con WebRTC sin transcodificación en servidor.
  2. *Opus en Android 10+ (API 29+, `c2.android.opus.encoder`) con fallback automático a G.711 A-law (software, API 26–28):* ambos son compatibles de forma nativa con RTSP, MediaMTX y WebRTC en navegadores modernos.
- **Decisión:** Configurar **Opus 48 kHz mono a 24 kbps** en API 29+ y **G.711 A-law 8 kHz mono** como fallback en API 26–28, declarando `foregroundServiceType="camera|microphone"`.
- **Consecuencias:**
  - *Positivas:* audio en vivo y en grabaciones `.mp4` sin recodificación en PC; compatibilidad desde Android 8.0 hasta Android 14+.
  - *Tradeoff aceptado:* en Android 8/9 la calidad de audio es telefónica (8 kHz), suficiente para vigilancia de ruidos/voces.

---

## ADR-007: Seguridad Zero Trust en LAN + Acceso remoto vía Tailscale vs. Port Forwarding / VPS

- **Estado:** Aceptada
- **Contexto:** Abrir puertos en un router doméstico expone la PC a escaneos masivos en Internet, y alquilar un VPS + `coturn` agrega costo mensual recurrente (USD 5+/mes) y complejidad operativa para usuarios no técnicos.
- **Alternativas evaluadas:**
  1. *Port Forwarding + DDNS:* alto riesgo de seguridad para usuarios domésticos y bloqueado por ISPs con CGNAT.
  2. *VPS + Caddy + `coturn`:* costo mensual y mantenimiento de servidor Linux.
  3. *LAN-only por defecto + Tailscale (WireGuard) opcional:* 0 puertos en el router, costo USD 0, tráfico cifrado punto a punto entre dispositivos de la misma cuenta.
- **Decisión:** Operación LAN por defecto con Firewall restringido a `Private/LocalSubnet`, autodetección de IP LAN (filtrando VPNs/adaptadores virtuales), y soporte automático para Tailscale (`MTX_WEBRTCADDITIONALHOSTS` + regla de Firewall limitada a `100.64.0.0/10`).
- **Consecuencias:**
  - *Positivas:* máxima seguridad con mínima fricción; costo USD 0.
  - *Tradeoff aceptado:* requiere instalar la app de Tailscale en el celular personal si se desea ver desde fuera de casa.

---

## ADR-008: Guardas por generación (`streamGeneration`) y degradación térmica escalonada en Android

- **Estado:** Aceptada
- **Contexto:** Durante las pruebas reales en el TCL 20 B se detectaron dos problemas operativos críticos: (1) al reiniciar el encoder por cambio de orientación, el callback asíncrono `onDisconnect()` del `RtspStream` saliente llegaba 20 ms después de iniciar el stream nuevo, provocando un bucle infinito de reconexión; y (2) la carga continua + streaming a 15 fps llevaba la batería cerca de `39–40 °C`.
- **Decisión:**
  1. Asignar un entero monotónico `streamGeneration` a cada instancia de `RtspStream` y descartar cualquier callback cuya generación difiera de la activa.
  2. Fijar `10 fps` nativos de sensor por defecto, `iFrameInterval = 4 s` e implementar freno térmico en dos niveles (`>= 40 °C`: baja a `6 fps` y 50 % bitrate; `>= 44 °C`: pausa cámara hasta enfriar `<= 39 °C`).
- **Consecuencias:**
  - *Positivas:* elimina por construcción los bucles de reconexión por callbacks tardíos; redujo la temperatura estable en pruebas reales de `39,1 °C` a `30–36 °C`.

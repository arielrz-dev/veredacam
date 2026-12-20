# Veredacam

Sistema casero de videovigilancia multicámara que reutiliza celulares Android viejos (Android 8.0+) como cámaras livianas con **pantalla apagada** y concentra la visualización en vivo, detección de personas y grabación de clips `.mp4` en una PC fija en red local.

## Arquitectura (Opción B — Monitor fijo en PC)

- **App Android (`android-camera/`):** Kotlin + Jetpack Compose + `RootEncoder 2.8.2`. Captura H.264 por hardware (`Camera2 -> MediaCodec`, cero copias por CPU) + audio unidireccional (**Opus** en Android 10/11, fallback **G.711** en Android 8/9), pantalla apagada en `ForegroundService`, protección térmica escalonada (`40 °C` / `44 °C`), Standby remoto (`⏸/▶`), emparejamiento por **código QR offline** (ZXing) y cero puertos abiertos.
- **Broker de video (`deploy/mediamtx.yml`):** MediaMTX v1.22.1 sin recodificación (reempaqueta RTSP TCP hacia WebRTC/WHEP local y RTSP loopback).
- **Servidor de control (`server/`):** Go (`net/http`, WebSockets, SQLite sin CGO con `modernc.org/sqlite`). Autenticación `argon2id`, tokens de cámara hasheados, generación de QR offline, autodetección de IP LAN (ignorando VPNs y adaptadores virtuales), proxy WHEP autenticado, historial de eventos, retención automática (30 días) y alertas opcionales por Telegram.
- **Detector y grabador en PC (`detector/`):** Python + ONNX Runtime CPU (`yolox_tiny.onnx` Apache-2.0, o `yolox_nano.onnx` para PCs de bajos recursos) + PyAV. Incluye filtro de movimiento, regla de proximidad + Zona de Interés (ROI), seguimiento IoU y **pre-buffer de 5 s en RAM** que guarda clips `.mp4` (5 s antes + 15 s después, con sonido y sin recodificar) en `Escritorio\grabaciones_camara_v1`.
- **Visor web multicámara (`viewer/`):** HTML/CSS/JS sin framework en modo ventana app. Grilla adaptable (`1×1`, `2×1`, `2×2`), reconexión independiente, audio por cámara, controles remotos en vivo (zoom, orientación, brillo, linterna, autofoco, calidad/FPS, Standby), editor visual de Zona de Interés (ROI) y pestaña de Grabaciones.

## Inicio rápido en Windows

1. **Primera vez (seguridad):**
   - Cambiá la contraseña inicial (`veredacam1234`):
     ```powershell
     .\server\bin\veredacam-server.exe --reset-password "TuClaveSeguraDe12Caracteres"
     ```
   - Ejecutá `deploy\setup-firewall.ps1` para restringir los puertos `8080` y `8554` únicamente a tu red local (`Private / LocalSubnet`).
2. **Arrancar todo en 1 clic:** doble clic en el acceso directo **`Veredacam`** del Escritorio (o `deploy\start-veredacam.ps1`).
3. **Emparejar celulares:** hacé clic en **`+ Emparejar cámara`** en el visor y escaneá el QR desde la app Android.
4. **Arranque automático (opcional):** ejecutá `deploy\install-autostart.ps1`.
5. **Acceso fuera de casa sin abrir puertos:** seguí [docs/ACCESO_REMOTO.md](docs/ACCESO_REMOTO.md).

## Pruebas

```powershell
# Servidor Go
cd server
go test -v ./...

# Detector Python
cd detector
.\.venv\Scripts\python.exe -m unittest discover -v

# App Android
cd android-camera
.\gradlew.bat assembleDebug
```

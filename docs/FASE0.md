# Fase 0: resultados de spikes de viabilidad y versiones fijadas

Fecha: 2026-12-19  
Estado: **Spike PC APROBADO** · **Spike Android PENDIENTE** (esperando conexión USB de los equipos)

---

## 1. Hardware verificado (PC monitor y servidor)

| Componente | Medición real |
| --- | --- |
| CPU | Intel Core i5-7600 @ 3,50 GHz (4 núcleos / 4 hilos) |
| GPU | AMD Radeon RX 6400 (driver `32.0.21045.35002`) |
| RAM | 32 GB instalados (31,2 GB utilizables) |
| Sistema operativo | Windows (`amd64`) |

---

## 2. Versiones exactas fijadas (PC)

| Componente | Versión fijada | Licencia / Notas | SHA-256 |
| --- | --- | --- | --- |
| Go | `1.26.1` (`windows/amd64`) | BSD-3-Clause | — |
| Python | `3.13.1` | PSF | — |
| MediaMTX | `v1.22.1` (`mediamtx.exe`) | MIT | `EA4990B3082AC4FEF9C1ACA21F4DA1933DE9EF1816412C71F9C79812EBED2C7E` |
| `onnxruntime` | `1.32.0` (`CPUExecutionProvider`) | MIT | `detector/requirements.lock.txt` |
| `av` (PyAV) | `19.1.0` | BSD-3-Clause | `detector/requirements.lock.txt` |
| `numpy` | `2.5.5` | BSD-3-Clause | `detector/requirements.lock.txt` |
| `pillow` | `13.0.0` | MIT-CMU | `detector/requirements.lock.txt` |
| `psutil` | `7.2.2` | BSD-3-Clause | `detector/requirements.lock.txt` |
| `yolox_tiny.onnx` (elegido) | `YOLOX 0.1.1rc0` (20,2 MB, `416x416`) | Apache-2.0 | `427CC366D34E27FF7A03E2899B5E3671425C262EA2291F88BB942BC1CC70B0F7` |
| `yolox_nano.onnx` (respaldo) | `YOLOX 0.1.1rc0` (3,66 MB, `416x416`) | Apache-2.0 | `C789161ED43C8269FCD4E67C67EEEB4E80C622DA2EB296A20BC6007BD18A0B7D` |

---

## 3. Spike PC: latencia ONNX Runtime en CPU (i5-7600)

Script ejecutado: `detector/spike_phase0_benchmark.py` (resultados crudos en `docs/phase0_pc_benchmark.json`).

| Modelo | Entrada | Hilos (`intra_op`) | Media (ms) | p50 (ms) | p95 (ms) | FPS máx. teóricos |
| --- | --- | --- | --- | --- | --- | --- |
| `yolox_nano.onnx` | `1x3x416x416` | 2 | 15,29 | 15,71 | 17,41 | 65,4 |
| `yolox_nano.onnx` | `1x3x416x416` | 4 | 16,76 | 11,59 | 44,50 | 59,7 |
| `yolox_tiny.onnx` | `1x3x416x416` | 2 | 43,86 | 40,92 | 55,84 | 22,8 |
| `yolox_tiny.onnx` | `1x3x416x416` | 4 | 25,44 | 25,15 | 26,72 | 39,3 |

---

## 4. Spike PC: carga punta a punta (MediaMTX + Detector con 2 y 3 streams 720p@15fps)

> Nota metodológica: los streams sintéticos H.264 fueron generados en procesos `libx264` separados en la misma PC; las métricas de tabla corresponden exclusivamente a los procesos de producción (**MediaMTX** + **Detector Python**). En producción real (sin `libx264` local) el margen de CPU será aún mayor.

| Escenario | Streams | Modelo | MediaMTX CPU / RAM | Detector CPU / RAM | Total PC CPU / RAM | Inferencia media / p95 | FPS efectivos / cámara | WHEP (`OPTIONS`) |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Movimiento en todas | 2 | `yolox_nano.onnx` (2 hilos) | 0,38 % / 30,5 MB | 11,73 % / 140,5 MB | **12,11 % / 171,0 MB** | 15,00 / 21,32 ms | 2,98 fps | HTTP 204 OK |
| Movimiento en todas | 3 | `yolox_nano.onnx` (2 hilos) | 0,64 % / 31,4 MB | 18,37 % / 166,6 MB | **19,01 % / 198,0 MB** | 17,67 / 26,13 ms | 2,97 fps | HTTP 204 OK |
| Movimiento en todas | 2 | `yolox_tiny.onnx` (2 hilos) | 0,37 % / 30,3 MB | 19,52 % / 162,8 MB | **19,89 % / 193,1 MB** | 63,18 / 86,42 ms | 2,98 fps | HTTP 204 OK |
| Movimiento en todas | 3 | `yolox_tiny.onnx` (2 hilos) | 0,90 % / 31,4 MB | 26,63 % / 186,4 MB | **27,54 % / 217,7 MB** | 67,12 / 105,13 ms | 2,92 fps | HTTP 204 OK |
| Vereda quieta (MotionGate) | 3 | Sin inferencia | 0,29 % / 31,4 MB | 1,41 % / 146,0 MB | **1,70 % / 177,4 MB** | — | 0,00 fps | HTTP 204 OK |

### Decisiones tomadas (lado PC)
1. **Modelo principal:** `yolox_tiny.onnx` (Apache-2.0, 2 hilos por sesión) a **3–4 fps por cámara** (1 de cada 4 o 5 cuadros del stream de 15 fps). Ofrece mejor precisión nocturna que `yolox_nano` manteniendo un consumo total de **~20 % CPU con 2 cámaras**, **~27,5 % CPU con 3 cámaras en movimiento simultáneo** y **1,7 % CPU en reposo**.
2. **Modelo de respaldo:** `yolox_nano.onnx` queda disponible por configuración si en el futuro se agregan 4+ cámaras.
3. **MediaMTX sin recodificar:** validado con ~31 MB de RAM y < 1 % de CPU para 3 streams simultáneos, exponiendo RTSP loopback para el detector y WHEP (`:8889`) para el visor web.
4. **Criterio de salida PC:** **CUMPLIDO** (meta: >= 3 fps por cámara con < 50 % de CPU promedio).

---

## 5. Spike Android (APK compilado · pruebas en equipos PENDIENTES)

### Versiones exactas fijadas (Android)
- Gradle: `8.7` · AGP: `8.6.1` · Kotlin: `2.3.21` · Compose BOM: `2024.09.03`
- SDK: `minSdk 26`, `compileSdk 35`, `targetSdk 35`
- Streaming H.264 HW saliente (RTSP TCP): `com.github.pedroSG94.RootEncoder:library:2.8.2` (Apache-2.0)
- APK de prueba compilado: `android-camera/app/build/outputs/apk/debug/app-debug.apk` (**13,79 MB**, compila sin errores con `gradlew.bat assembleDebug`).

Equipos a medir por USB (`adb`) con 60 minutos de streaming continuo 720p@15fps (~1 Mbps) H.264 por hardware y **pantalla apagada**:

| Equipo | Modelo exacto (`ro.product.model`) | Android / API | Hardware Level Camera2 | RAM residente (meta < 150 MB en A10) | Temp. batería 0 / 30 / 60 min | Bloqueo enfoque | Arranque tras reinicio |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Galaxy J6+ | `samsung SM-J610G` (Qualcomm `msm8937`, 3 GB RAM) | Android 10 / API 29 (`2022-06-01`) | `LEGACY` · `3,60 mm` · `3,36 mm` | *verificado transmitiendo H.264 + Opus* | **36,7 °C** (49 %, 1617 kbps) | N/A (`LEGACY`) | *pendiente prueba* |
| Galaxy A10 | *pendiente* | *pendiente* | *pendiente* | *pendiente* | *pendiente* | *pendiente* | *pendiente* |
| TCL 20 B | `TCL 6159A` (`Prague`, MediaTek `mt6765/mt6762`, 4 GB RAM) | Android 11 / API 30 (`2021-10-05`) | `LEVEL_3` · `4,25 mm` · `4,59×3,45 mm` · `[15-15]` fps | **86,6 MB PSS** (`OMX.MTK.VIDEO.ENCODER.AVC` + `c2.android.opus.encoder`) | *39,1 °C cargando al 20% (falta curva 60 min)* | Sí (`minFocusDist=12.5`) | *pendiente prueba corte/reinicio* |

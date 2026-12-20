---
trigger: always_on
description: Core architectural and engineering rules for veredacam (Option B - Fixed PC Monitor)
---

# Project Rules: veredacam (Option B - Fixed PC Monitor)

- Language: code, identifiers, technical names, and commit messages in English; UI strings and project documentation in clear Spanish.
- Source of truth: `docs/PLAN.md`. Do not change architecture, API contracts, pinned versions, or thresholds without informing the user and updating `docs/PLAN.md`.
- Option B Architecture: the Android phones ONLY capture and stream hardware-encoded H.264 plus one-way microphone audio (Opus on API 29+, G.711 fallback on API 26-28, with screen OFF) and report battery/temperature telemetry. All person detection, proximity rules, event history, ROI editing, and Telegram alerts run on the PC.
- No VPS and no coturn in the MVP: everything runs on the local LAN on the fixed monitor PC (Intel i5-7600 + Sapphire RX 6400 + 16 GB RAM, Windows).
- Zero transcoding on PC: MediaMTX remuxes H.264 without re-encoding (the RX 6400 has no hardware video encoder).
- PC inference: ONNX Runtime on CPU using a permissive-license model (Apache-2.0, never AGPL-3.0). Do not configure AMD ROCm.
- Android: Kotlin, Jetpack Compose, `minSdk 26`, no MediaPipe, no Firebase, no analytics. Exact pinned dependency versions only. Resident RAM target: < 150 MB on Galaxy A10.
- PC Viewer: adaptive multi-camera simultaneous live grid in the MVP (2x1 for 2 cameras, 2x2 for 3+ cameras), `muted autoplay playsinline`, independent per-camera reconnection. Supports opening the same web viewer on LAN devices (e.g. TCL 20 B) without adding load to camera phones.
- Security: zero open ports on the Android phones; strict `Origin` header validation on `/ws/viewer`; idempotent event ingestion via `eventId` UUID; secrets only in `.env` excluded from git.
- Testing: pure detection modules testable without live video; Go server tested with `go test` and in-memory SQLite.
- Git: conventional commits only; never add AI attribution or Co-Authored-By trailers.

"""Veredacam PC Detector & Pre-Buffer MP4 Recorder Worker."""

from __future__ import annotations

from datetime import datetime, timezone
import json
import logging
import os
from pathlib import Path
import re
import sys
import threading
import time
import urllib.error
import urllib.request
import uuid

import av
from PIL import Image

from clip_recorder import BufferedPacket, PreBufferRing, write_mp4_remux
from pipeline import DetectorConfig, EventPipeline, MotionGate
from yolox_onnx import YoloxPersonDetector

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s [%(levelname)s] %(name)s: %(message)s",
)
log = logging.getLogger("veredacam.detector")

def resolve_default_model_path() -> Path:
    if getattr(sys, "frozen", False):
        exe_dir = Path(sys.executable).resolve().parent
        for candidate in (
            exe_dir / "models" / "yolox_tiny.onnx",
            exe_dir.parent / "models" / "yolox_tiny.onnx",
        ):
            if candidate.exists():
                return candidate
        return exe_dir.parent / "models" / "yolox_tiny.onnx"
    return Path(__file__).resolve().parent / "models" / "yolox_tiny.onnx"


SERVER_URL = os.environ.get("VEREDACAM_SERVER_URL", "http://127.0.0.1:8080").rstrip("/")
DETECTOR_SECRET = os.environ.get("VEREDACAM_DETECTOR_SECRET", "dev-local-detector-secret")
MODEL_PATH = Path(os.environ.get("VEREDACAM_MODEL_PATH", str(resolve_default_model_path())))


def safe_folder_name(name: str) -> str:
    cleaned = re.sub(r'[<>:"/\\|?*]+', "_", name).strip().strip(".")
    return cleaned or "camara"


def parse_camera_config(settings: dict) -> DetectorConfig:
    raw_roi = settings.get("roi") or [0.0, 0.0, 1.0, 1.0]
    if len(raw_roi) != 4:
        raw_roi = [0.0, 0.0, 1.0, 1.0]
    return DetectorConfig(
        roi=(float(raw_roi[0]), float(raw_roi[1]), float(raw_roi[2]), float(raw_roi[3])),
        score_threshold=float(settings.get("scoreThreshold", 0.45)),
        height_ratio_min=float(settings.get("heightRatioMin", 0.20)),
        width_ratio_min=float(settings.get("widthRatioMin", 0.15)),
        confirm_hits=2,
        confirm_window=3,
        cooldown_sec=float(settings.get("cooldownSec", 15)),
        max_events_per_hour=30,
        post_record_sec=15.0,
        max_clip_sec=30.0,
    )


def estimate_distance_m(height_ratio: float, frame_h: int, caps: dict) -> float | None:
    focal_mm = float(caps.get("focalLengthMm") or 0.0)
    sensor_h = float(caps.get("sensorHeightMm") or 0.0)
    if focal_mm <= 0.0 or sensor_h <= 0.0 or height_ratio <= 0.01 or frame_h <= 0:
        return None
    f_px = (focal_mm * frame_h) / sensor_h
    h_px = height_ratio * frame_h
    dist = (1.7 * f_px) / h_px
    if 0.2 <= dist <= 40.0:
        return round(dist, 2)
    return None


def post_internal_event(payload: dict) -> None:
    data = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        f"{SERVER_URL}/internal/events",
        data=data,
        method="POST",
        headers={
            "Content-Type": "application/json",
            "X-Detector-Secret": DETECTOR_SECRET,
        },
    )
    for delay in (0, 2, 5):
        if delay:
            time.sleep(delay)
        try:
            with urllib.request.urlopen(req, timeout=10) as resp:
                if 200 <= resp.status < 300:
                    return
        except Exception as exc:
            log.warning("Failed posting event %s: %s", payload.get("eventId"), exc)


class CameraWorker:
    def __init__(self, cam_info: dict, recordings_dir: Path, detector: YoloxPersonDetector) -> None:
        self.cam_id: str = cam_info["id"]
        self.cam_name: str = cam_info.get("name", self.cam_id)
        self.rtsp_url: str = cam_info["rtspLoopbackUrl"]
        self.recordings_dir = recordings_dir
        self.detector = detector
        self.caps: dict = cam_info.get("capabilities") or {}
        self.detect_fps: float = max(1.0, float((cam_info.get("settings") or {}).get("detectFps", 3)))

        self._lock = threading.Lock()
        self._stop = threading.Event()
        self.pipeline = EventPipeline(parse_camera_config(cam_info.get("settings") or {}))
        self.motion_gate = MotionGate(threshold=2.0, heartbeat_sec=2.0)
        self._thread = threading.Thread(target=self._run, name=f"det-{self.cam_id}", daemon=True)

    def start(self) -> None:
        self._thread.start()

    def stop(self) -> None:
        self._stop.set()

    def update_info(self, cam_info: dict, recordings_dir: Path) -> None:
        with self._lock:
            self.cam_name = cam_info.get("name", self.cam_id)
            self.recordings_dir = recordings_dir
            self.caps = cam_info.get("capabilities") or {}
            st = cam_info.get("settings") or {}
            self.detect_fps = max(1.0, float(st.get("detectFps", 3)))
            self.pipeline.update_config(parse_camera_config(st))

    def _run(self) -> None:
        log.info("Worker started for %s (%s) -> %s", self.cam_name, self.cam_id, self.rtsp_url)
        while not self._stop.is_set():
            try:
                self._consume_stream()
            except Exception as exc:
                log.debug("Stream read cycle ended for %s: %s", self.cam_id, exc)
            self._stop.wait(2.5)
        log.info("Worker stopped for %s", self.cam_id)

    def _consume_stream(self) -> None:
        container = av.open(
            self.rtsp_url,
            options={"rtsp_transport": "tcp", "stimeout": "4000000"},
        )
        video_stream = container.streams.video[0]
        audio_stream = container.streams.audio[0] if container.streams.audio else None
        video_stream.thread_type = "AUTO"

        ring = PreBufferRing(max_seconds=5.0)
        recording_packets: list[BufferedPacket] = []
        active_event_id: str | None = None
        last_sample_ts = 0.0

        log.info(
            "Connected RTSP for %s (%dx%d, audio=%s)",
            self.cam_name,
            video_stream.codec_context.width or 0,
            video_stream.codec_context.height or 0,
            audio_stream.codec_context.name if audio_stream else "none",
        )

        try:
            for pkt in container.demux():
                if self._stop.is_set():
                    break
                if pkt.dts is None and pkt.pts is None:
                    continue
                if pkt.stream.index not in (video_stream.index, audio_stream.index if audio_stream else -1):
                    continue

                now = time.monotonic()
                is_video = pkt.stream.index == video_stream.index
                bp = BufferedPacket(
                    is_video=is_video,
                    is_keyframe=bool(pkt.is_keyframe),
                    wall_ts=now,
                    pts=pkt.pts,
                    dts=pkt.dts,
                    time_base=pkt.time_base,
                    data=bytes(pkt),
                )
                ring.push(bp)
                if active_event_id is not None:
                    recording_packets.append(bp)

                if not is_video:
                    continue

                # Decode frames so decoder state stays synced; sample inference at detect_fps
                frames = pkt.decode()
                if not frames:
                    continue
                frame = frames[-1]

                with self._lock:
                    min_period = 1.0 / self.detect_fps
                if now - last_sample_ts < min_period:
                    continue
                last_sample_ts = now

                rgb = frame.to_ndarray(format="rgb24")
                detections = []
                if active_event_id is not None or self.motion_gate.should_infer(rgb, now):
                    with self._lock:
                        min_score = self.pipeline.cfg.score_threshold
                    detections = self.detector.detect_persons(rgb, min_score=min_score)

                with self._lock:
                    result = self.pipeline.step(detections, now, frame_rgb=rgb)

                if result.started_event:
                    active_event_id = uuid.uuid4().hex[:12]
                    recording_packets = ring.snapshot_from_keyframe()
                    log.info(
                        "PERSON DETECTED on %s (event=%s, prebuffer_pkts=%d)",
                        self.cam_name,
                        active_event_id,
                        len(recording_packets),
                    )

                if result.finished_event is not None and active_event_id is not None:
                    finished = result.finished_event
                    ev_id = active_event_id
                    clip_pkts = recording_packets
                    active_event_id = None
                    recording_packets = []
                    self._export_and_notify(ev_id, finished, clip_pkts, video_stream, audio_stream)
        finally:
            # Flush an in-progress clip if stream closes abruptly mid-event
            if active_event_id is not None and self.pipeline.active_event is not None:
                finished = self.pipeline.active_event
                self.pipeline.active_event = None
                self._export_and_notify(active_event_id, finished, recording_packets, video_stream, audio_stream)
            try:
                container.close()
            except Exception:
                pass

    def _export_and_notify(
        self,
        event_id: str,
        finished,
        clip_packets: list[BufferedPacket],
        video_stream: av.video.stream.VideoStream,
        audio_stream: av.audio.stream.AudioStream | None,
    ) -> None:
        now_local = datetime.now()
        now_utc = datetime.now(timezone.utc)
        with self._lock:
            cam_name = self.cam_name
            rec_dir = self.recordings_dir
            caps = dict(self.caps)

        day_dir = rec_dir / safe_folder_name(cam_name) / now_local.strftime("%Y-%m-%d")
        day_dir.mkdir(parents=True, exist_ok=True)
        stem = f"{now_local.strftime('%H-%M-%S')}_{event_id}"
        photo_path = day_dir / f"{stem}.jpg"
        clip_path = day_dir / f"{stem}.mp4"

        frame_h = 0
        if finished.best_frame is not None:
            frame_h = int(finished.best_frame.shape[0])
            Image.fromarray(finished.best_frame).save(str(photo_path), format="JPEG", quality=85)

        clip_ok, dur_s = write_mp4_remux(clip_path, clip_packets, video_stream, audio_stream)
        final_clip = str(clip_path) if clip_ok else ""
        det = finished.best_detection
        dist = estimate_distance_m(det.height_ratio, frame_h, caps)

        payload = {
            "eventId": event_id,
            "cameraId": self.cam_id,
            "ts": now_utc.strftime("%Y-%m-%dT%H:%M:%SZ"),
            "kind": "person_close",
            "score": round(det.score, 3),
            "heightRatio": round(det.height_ratio, 3),
            "bbox": [round(x, 4) for x in det.bbox],
            "trackId": finished.track_id,
            "photoPath": str(photo_path),
            "clipPath": final_clip,
            "durationSec": dur_s,
        }
        if dist is not None:
            payload["estDistanceM"] = dist

        log.info(
            "Saved event %s for %s -> photo=%s clip=%s (%.1fs)",
            event_id,
            cam_name,
            photo_path.name,
            clip_path.name if clip_ok else "NONE",
            dur_s,
        )
        threading.Thread(target=post_internal_event, args=(payload,), daemon=True).start()


def fetch_detector_config() -> dict | None:
    req = urllib.request.Request(
        f"{SERVER_URL}/internal/detector/config",
        headers={"X-Detector-Secret": DETECTOR_SECRET},
    )
    try:
        with urllib.request.urlopen(req, timeout=5) as resp:
            return json.loads(resp.read().decode("utf-8"))
    except Exception as exc:
        log.warning("Cannot fetch detector config from %s: %s", SERVER_URL, exc)
        return None


def main() -> None:
    log.info("Loading ONNX person detector model: %s", MODEL_PATH)
    detector = YoloxPersonDetector(MODEL_PATH, threads=2)
    log.info("Model ready (%dx%d). Polling %s", detector.input_w, detector.input_h, SERVER_URL)

    workers: dict[str, CameraWorker] = {}
    while True:
        cfg = fetch_detector_config()
        if cfg is not None:
            default_rec = Path.home() / "Desktop" / "grabaciones_camara_v1"
            rec_dir = Path(cfg.get("recordingsDir") or default_rec)
            rec_dir.mkdir(parents=True, exist_ok=True)
            cams = cfg.get("cameras") or []
            active_ids: set[str] = set()

            for c in cams:
                cid = c["id"]
                paused = bool((c.get("settings") or {}).get("paused", False))
                should_watch = bool(c.get("online")) and not paused and c.get("streamState") != "PAUSED"
                if should_watch:
                    active_ids.add(cid)
                    if cid not in workers:
                        w = CameraWorker(c, rec_dir, detector)
                        workers[cid] = w
                        w.start()
                    else:
                        workers[cid].update_info(c, rec_dir)

            for cid in list(workers.keys()):
                if cid not in active_ids:
                    workers.pop(cid).stop()

        time.sleep(5.0)


if __name__ == "__main__":
    main()

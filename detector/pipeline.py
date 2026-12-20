"""Pure, framework-free person detection and event pipeline modules.

Unit-testable without PyAV, ONNX Runtime, or network I/O.
"""

from __future__ import annotations

from collections import deque
from dataclasses import dataclass, field
import numpy as np


@dataclass(frozen=True)
class Detection:
    x1: float
    y1: float
    x2: float
    y2: float
    score: float

    @property
    def width_ratio(self) -> float:
        return max(0.0, self.x2 - self.x1)

    @property
    def height_ratio(self) -> float:
        return max(0.0, self.y2 - self.y1)

    @property
    def cx(self) -> float:
        return (self.x1 + self.x2) * 0.5

    @property
    def cy(self) -> float:
        return (self.y1 + self.y2) * 0.5

    @property
    def bbox(self) -> tuple[float, float, float, float]:
        return (self.x1, self.y1, self.x2, self.y2)


@dataclass
class DetectorConfig:
    roi: tuple[float, float, float, float] = (0.0, 0.0, 1.0, 1.0)
    score_threshold: float = 0.45
    height_ratio_min: float = 0.20
    width_ratio_min: float = 0.15
    confirm_hits: int = 2
    confirm_window: int = 3
    cooldown_sec: float = 15.0
    max_events_per_hour: int = 30
    motion_threshold: float = 2.0
    motion_heartbeat_sec: float = 2.0
    post_record_sec: float = 15.0
    max_clip_sec: float = 30.0


class MotionGate:
    """Fast 64x36 grayscale motion gate with periodic safety heartbeat."""

    def __init__(self, threshold: float = 2.0, heartbeat_sec: float = 2.0) -> None:
        self.threshold = threshold
        self.heartbeat_sec = heartbeat_sec
        self._prev: np.ndarray | None = None
        self._last_forced_ts: float = 0.0

    def should_infer(self, rgb_frame: np.ndarray, now_ts: float) -> bool:
        h, w = rgb_frame.shape[:2]
        step_y = max(1, h // 36)
        step_x = max(1, w // 64)
        gray = rgb_frame[::step_y, ::step_x, :].mean(axis=2, dtype=np.float32)

        if self._prev is None or self._prev.shape != gray.shape:
            self._prev = gray
            self._last_forced_ts = now_ts
            return True

        diff = float(np.abs(gray - self._prev).mean())
        self._prev = gray
        if diff >= self.threshold:
            self._last_forced_ts = now_ts
            return True
        if now_ts - self._last_forced_ts >= self.heartbeat_sec:
            self._last_forced_ts = now_ts
            return True
        return False


def compute_iou(a: tuple[float, float, float, float], b: tuple[float, float, float, float]) -> float:
    ix1 = max(a[0], b[0])
    iy1 = max(a[1], b[1])
    ix2 = min(a[2], b[2])
    iy2 = min(a[3], b[3])
    iw = max(0.0, ix2 - ix1)
    ih = max(0.0, iy2 - iy1)
    inter = iw * ih
    if inter <= 0.0:
        return 0.0
    area_a = max(0.0, a[2] - a[0]) * max(0.0, a[3] - a[1])
    area_b = max(0.0, b[2] - b[0]) * max(0.0, b[3] - b[1])
    union = area_a + area_b - inter
    return inter / union if union > 0.0 else 0.0


class ProximityRule:
    """Matches person detections inside ROI meeting height OR width size thresholds."""

    def filter(self, detections: list[Detection], cfg: DetectorConfig) -> list[Detection]:
        rx1, ry1, rx2, ry2 = cfg.roi
        matched: list[Detection] = []
        for det in detections:
            if det.score < cfg.score_threshold:
                continue
            if not (rx1 <= det.cx <= rx2 and ry1 <= det.cy <= ry2):
                continue
            if det.height_ratio >= cfg.height_ratio_min or det.width_ratio >= cfg.width_ratio_min:
                matched.append(det)
        return matched


@dataclass
class _Track:
    track_id: int
    bbox: tuple[float, float, float, float]
    last_seen_ts: float


class IoUTracker:
    """Lightweight greedy IoU tracker assigning stable track IDs across frames."""

    def __init__(self, iou_threshold: float = 0.30, ttl_sec: float = 2.5) -> None:
        self.iou_threshold = iou_threshold
        self.ttl_sec = ttl_sec
        self._next_id = 1
        self._tracks: dict[int, _Track] = {}

    def update(self, detections: list[Detection], now_ts: float) -> list[tuple[int, Detection]]:
        # Drop expired tracks
        stale = [tid for tid, tr in self._tracks.items() if now_ts - tr.last_seen_ts > self.ttl_sec]
        for tid in stale:
            del self._tracks[tid]

        assigned: list[tuple[int, Detection]] = []
        used_tracks: set[int] = set()

        for det in sorted(detections, key=lambda d: d.score, reverse=True):
            best_tid = -1
            best_iou = self.iou_threshold
            for tid, tr in self._tracks.items():
                if tid in used_tracks:
                    continue
                iou = compute_iou(det.bbox, tr.bbox)
                if iou >= best_iou:
                    best_iou = iou
                    best_tid = tid
            if best_tid == -1:
                best_tid = self._next_id
                self._next_id += 1
            used_tracks.add(best_tid)
            self._tracks[best_tid] = _Track(track_id=best_tid, bbox=det.bbox, last_seen_ts=now_ts)
            assigned.append((best_tid, det))

        return assigned


@dataclass
class ActiveEventState:
    started_ts: float
    end_ts: float
    track_id: int
    best_detection: Detection
    best_quality: float
    best_frame: np.ndarray | None = None


@dataclass
class PipelineOutput:
    started_event: bool = False
    finished_event: ActiveEventState | None = None
    active: bool = False


class EventPipeline:
    """Combines ProximityRule, IoUTracker, temporal confirmation, cooldown, and clip window."""

    def __init__(self, cfg: DetectorConfig | None = None) -> None:
        self.cfg = cfg or DetectorConfig()
        self.rule = ProximityRule()
        self.tracker = IoUTracker()
        self._recent_hits: deque[bool] = deque(maxlen=max(1, self.cfg.confirm_window))
        self._event_timestamps: deque[float] = deque()
        self._last_trigger_ts: float = -1e9
        self._triggered_tracks: set[int] = set()
        self.active_event: ActiveEventState | None = None

    def update_config(self, cfg: DetectorConfig) -> None:
        self.cfg = cfg
        if self._recent_hits.maxlen != max(1, cfg.confirm_window):
            self._recent_hits = deque(self._recent_hits, maxlen=max(1, cfg.confirm_window))

    def step(
        self,
        detections: list[Detection],
        now_ts: float,
        frame_rgb: np.ndarray | None = None,
    ) -> PipelineOutput:
        out = PipelineOutput()
        matched = self.rule.filter(detections, self.cfg)
        tracked = self.tracker.update(matched, now_ts)

        # Clean up triggered_tracks that expired from tracker
        active_tids = set(self.tracker._tracks.keys())
        self._triggered_tracks.intersection_update(active_tids)

        has_hit = len(tracked) > 0
        self._recent_hits.append(has_hit)

        # Pick strongest current detection
        top_tid, top_det = (-1, None)
        if tracked:
            top_tid, top_det = max(tracked, key=lambda item: item[1].score * item[1].height_ratio)

        # Update active recording event if one is in progress
        if self.active_event is not None:
            if top_det is not None:
                q = top_det.score * top_det.height_ratio
                if q > self.active_event.best_quality:
                    self.active_event.best_quality = q
                    self.active_event.best_detection = top_det
                    if frame_rgb is not None:
                        self.active_event.best_frame = frame_rgb.copy()
                # Extend recording while person remains in ROI (capped by max_clip_sec)
                max_end = self.active_event.started_ts + self.cfg.max_clip_sec
                self.active_event.end_ts = min(max_end, max(self.active_event.end_ts, now_ts + 5.0))

            if now_ts >= self.active_event.end_ts:
                out.finished_event = self.active_event
                self.active_event = None
                out.active = False
                return out

            out.active = True
            return out

        # No active event -> check if a new event should start
        if not has_hit or top_det is None:
            return out

        if sum(1 for h in self._recent_hits if h) < self.cfg.confirm_hits:
            return out

        # Enforce hourly cap
        one_hour_ago = now_ts - 3600.0
        while self._event_timestamps and self._event_timestamps[0] < one_hour_ago:
            self._event_timestamps.popleft()
        if len(self._event_timestamps) >= self.cfg.max_events_per_hour:
            return out

        # Dedup by active trackId; new trackId bypasses camera cooldown
        if top_tid in self._triggered_tracks:
            return out
        is_new_track = top_tid not in self._triggered_tracks
        in_cooldown = (now_ts - self._last_trigger_ts) < self.cfg.cooldown_sec
        if in_cooldown and not is_new_track:
            return out

        self._triggered_tracks.add(top_tid)
        self._last_trigger_ts = now_ts
        self._event_timestamps.append(now_ts)

        quality = top_det.score * top_det.height_ratio
        self.active_event = ActiveEventState(
            started_ts=now_ts,
            end_ts=now_ts + self.cfg.post_record_sec,
            track_id=top_tid,
            best_detection=top_det,
            best_quality=quality,
            best_frame=frame_rgb.copy() if frame_rgb is not None else None,
        )
        out.started_event = True
        out.active = True
        return out

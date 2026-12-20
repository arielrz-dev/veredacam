"""Zero-transcoding H.264 + Opus pre-buffer ring and MP4 clip writer using PyAV."""

from __future__ import annotations

from collections import deque
from dataclasses import dataclass
from fractions import Fraction
import logging
from pathlib import Path

import av

log = logging.getLogger("veredacam.clip")


@dataclass(frozen=True)
class BufferedPacket:
    is_video: bool
    is_keyframe: bool
    wall_ts: float
    pts: int | None
    dts: int | None
    time_base: Fraction
    data: bytes


class PreBufferRing:
    """Keeps the last N seconds of raw demuxed packets trimmed cleanly on keyframe boundaries."""

    def __init__(self, max_seconds: float = 5.0) -> None:
        self.max_seconds = max_seconds
        self._packets: deque[BufferedPacket] = deque()

    def push(self, pkt: BufferedPacket) -> None:
        self._packets.append(pkt)
        self._trim(pkt.wall_ts)

    def _trim(self, now_ts: float) -> None:
        cutoff = now_ts - self.max_seconds
        # Keep packets up to at least the keyframe immediately preceding cutoff.
        key_indices = [i for i, p in enumerate(self._packets) if p.is_video and p.is_keyframe]
        if len(key_indices) <= 1:
            return
        drop_until = 0
        for idx in key_indices:
            if self._packets[idx].wall_ts <= cutoff:
                drop_until = idx
            else:
                break
        for _ in range(drop_until):
            self._packets.popleft()

    def snapshot_from_keyframe(self) -> list[BufferedPacket]:
        items = list(self._packets)
        for i, pkt in enumerate(items):
            if pkt.is_video and pkt.is_keyframe:
                return items[i:]
        return []

    def clear(self) -> None:
        self._packets.clear()


def write_mp4_remux(
    out_path: Path,
    packets: list[BufferedPacket],
    in_video_stream: av.video.stream.VideoStream,
    in_audio_stream: av.audio.stream.AudioStream | None = None,
) -> tuple[bool, float]:
    """Remux raw H.264 (+ optional Opus) packets directly to MP4 without re-encoding."""
    if not packets:
        return False, 0.0

    # Ensure we start cleanly on the first video keyframe
    start_idx = -1
    for i, p in enumerate(packets):
        if p.is_video and p.is_keyframe:
            start_idx = i
            break
    if start_idx < 0:
        return False, 0.0
    slice_pkts = packets[start_idx:]

    out_path.parent.mkdir(parents=True, exist_ok=True)
    duration_s = max(0.1, slice_pkts[-1].wall_ts - slice_pkts[0].wall_ts)

    # First try video + audio; if audio mux fails for any codec/container reason, fall back to video-only.
    for include_audio in ((True, False) if in_audio_stream is not None else (False,)):
        tmp_path = out_path.with_suffix(".tmp.mp4")
        try:
            _mux_once(tmp_path, slice_pkts, in_video_stream, in_audio_stream if include_audio else None)
            if tmp_path.exists() and tmp_path.stat().st_size > 1024:
                tmp_path.replace(out_path)
                return True, round(duration_s, 1)
        except Exception as exc:
            log.warning("MP4 remux attempt (audio=%s) failed for %s: %s", include_audio, out_path.name, exc)
            try:
                tmp_path.unlink(missing_ok=True)
            except Exception:
                pass
    return False, 0.0


def _mux_once(
    dst: Path,
    packets: list[BufferedPacket],
    in_video_stream: av.video.stream.VideoStream,
    in_audio_stream: av.audio.stream.AudioStream | None,
) -> None:
    with av.open(str(dst), mode="w", format="mp4", options={"movflags": "faststart"}) as out:
        out_v = out.add_stream_from_template(in_video_stream)
        out_a = out.add_stream_from_template(in_audio_stream) if in_audio_stream is not None else None

        v_base_dts: int | None = None
        v_last_dts: int = -1
        a_base_dts: int | None = None
        a_last_dts: int = -1

        for bp in packets:
            if bp.is_video:
                raw_dts = bp.dts if bp.dts is not None else bp.pts
                if raw_dts is None:
                    continue
                if v_base_dts is None:
                    v_base_dts = raw_dts
                dts = max(0, raw_dts - v_base_dts)
                if dts <= v_last_dts:
                    dts = v_last_dts + 1
                v_last_dts = dts
                pts = dts if bp.pts is None else max(dts, bp.pts - v_base_dts)

                p = av.Packet(bp.data)
                p.stream = out_v
                p.time_base = bp.time_base
                p.dts = dts
                p.pts = pts
                p.is_keyframe = bp.is_keyframe
                out.mux(p)
            elif out_a is not None:
                raw_dts = bp.dts if bp.dts is not None else bp.pts
                if raw_dts is None:
                    continue
                if a_base_dts is None:
                    a_base_dts = raw_dts
                dts = max(0, raw_dts - a_base_dts)
                if dts <= a_last_dts:
                    dts = a_last_dts + 1
                a_last_dts = dts

                p = av.Packet(bp.data)
                p.stream = out_a
                p.time_base = bp.time_base
                p.dts = dts
                p.pts = dts
                out.mux(p)

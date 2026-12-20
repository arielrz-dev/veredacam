"""YOLOX ONNX Runtime CPU person detector (Apache-2.0)."""

from __future__ import annotations

import threading
from pathlib import Path

import numpy as np
import onnxruntime as ort
from PIL import Image

from pipeline import Detection, compute_iou


class YoloxPersonDetector:
    """Thread-safe YOLOX ONNX detector filtering exclusively COCO class 0 (person)."""

    def __init__(self, model_path: Path, threads: int = 2, nms_iou: float = 0.45) -> None:
        opts = ort.SessionOptions()
        opts.intra_op_num_threads = threads
        opts.inter_op_num_threads = 1
        opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL

        self._sess = ort.InferenceSession(
            str(model_path),
            sess_options=opts,
            providers=["CPUExecutionProvider"],
        )
        inp = self._sess.get_inputs()[0]
        self._input_name = inp.name
        self.input_h = int(inp.shape[2])
        self.input_w = int(inp.shape[3])
        self.nms_iou = nms_iou
        self._lock = threading.Lock()
        self._grids, self._strides = self._build_grids(self.input_h, self.input_w)

    @staticmethod
    def _build_grids(h: int, w: int) -> tuple[np.ndarray, np.ndarray]:
        grids = []
        expanded_strides = []
        for stride in (8, 16, 32):
            hs, ws = h // stride, w // stride
            xv, yv = np.meshgrid(np.arange(ws), np.arange(hs))
            grid = np.stack((xv, yv), axis=2).reshape(1, -1, 2).astype(np.float32)
            grids.append(grid)
            expanded_strides.append(np.full((1, grid.shape[1], 1), stride, dtype=np.float32))
        return np.concatenate(grids, axis=1), np.concatenate(expanded_strides, axis=1)

    def _preprocess(self, frame_rgb: np.ndarray) -> tuple[np.ndarray, float]:
        orig_h, orig_w = frame_rgb.shape[:2]
        ratio = min(self.input_h / orig_h, self.input_w / orig_w)
        new_w = max(1, int(orig_w * ratio))
        new_h = max(1, int(orig_h * ratio))

        pil = Image.fromarray(frame_rgb).resize((new_w, new_h), Image.Resampling.BILINEAR)
        resized_rgb = np.asarray(pil, dtype=np.uint8)

        padded = np.full((self.input_h, self.input_w, 3), 114, dtype=np.uint8)
        padded[:new_h, :new_w, :] = resized_rgb[:, :, ::-1]  # RGB -> BGR expected by YOLOX

        chw = np.transpose(padded.astype(np.float32), (2, 0, 1))
        return np.ascontiguousarray(chw[None, ...]), ratio

    def detect_persons(self, frame_rgb: np.ndarray, min_score: float = 0.25, max_results: int = 5) -> list[Detection]:
        orig_h, orig_w = frame_rgb.shape[:2]
        tensor, ratio = self._preprocess(frame_rgb)

        with self._lock:
            raw = self._sess.run(None, {self._input_name: tensor})[0]

        preds = raw.copy()
        preds[..., :2] = (preds[..., :2] + self._grids) * self._strides
        preds[..., 2:4] = np.exp(preds[..., 2:4]) * self._strides
        p = preds[0]  # (3549, 85)

        # Class 0 in COCO is "person"
        scores = p[:, 4] * p[:, 5]
        mask = scores >= min_score
        if not np.any(mask):
            return []

        p = p[mask]
        scores = scores[mask]

        cx = p[:, 0] / ratio
        cy = p[:, 1] / ratio
        bw = p[:, 2] / ratio
        bh = p[:, 3] / ratio

        x1 = np.clip((cx - bw * 0.5) / orig_w, 0.0, 1.0)
        y1 = np.clip((cy - bh * 0.5) / orig_h, 0.0, 1.0)
        x2 = np.clip((cx + bw * 0.5) / orig_w, 0.0, 1.0)
        y2 = np.clip((cy + bh * 0.5) / orig_h, 0.0, 1.0)

        order = np.argsort(-scores)
        kept: list[Detection] = []
        for idx in order:
            cand = Detection(
                x1=float(x1[idx]),
                y1=float(y1[idx]),
                x2=float(x2[idx]),
                y2=float(y2[idx]),
                score=float(scores[idx]),
            )
            if any(compute_iou(cand.bbox, prev.bbox) > self.nms_iou for prev in kept):
                continue
            kept.append(cand)
            if len(kept) >= max_results:
                break
        return kept

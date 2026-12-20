"""Unit tests for pure detection pipeline and pre-buffer ring."""

from fractions import Fraction
import unittest

import numpy as np

from clip_recorder import BufferedPacket, PreBufferRing
from pipeline import Detection, DetectorConfig, EventPipeline, IoUTracker, MotionGate, ProximityRule


class TestPipeline(unittest.TestCase):
    def test_motion_gate_skips_static_and_triggers_on_motion_or_heartbeat(self) -> None:
        gate = MotionGate(threshold=2.0, heartbeat_sec=2.0)
        still = np.full((360, 640, 3), 50, dtype=np.uint8)
        self.assertTrue(gate.should_infer(still, 0.0))
        self.assertFalse(gate.should_infer(still, 0.5))
        self.assertTrue(gate.should_infer(still, 2.1))  # safety heartbeat

        moved = still.copy()
        moved[50:300, 100:500] = 200
        self.assertTrue(gate.should_infer(moved, 2.3))

    def test_proximity_rule_roi_and_partial_head_shoulders_threshold(self) -> None:
        cfg = DetectorConfig(roi=(0.2, 0.2, 0.8, 0.9), score_threshold=0.45, height_ratio_min=0.20, width_ratio_min=0.15)
        rule = ProximityRule()

        # Partial person (head + shoulders, 22% height) inside ROI -> MATCH
        inside_partial = Detection(0.40, 0.30, 0.52, 0.52, score=0.72)
        # Person outside ROI (on opposite sidewalk) -> IGNORE
        outside_roi = Detection(0.01, 0.30, 0.15, 0.80, score=0.95)
        # Distant tiny person inside ROI -> IGNORE
        too_small = Detection(0.45, 0.40, 0.50, 0.50, score=0.80)

        out = rule.filter([inside_partial, outside_roi, too_small], cfg)
        self.assertEqual(len(out), 1)
        self.assertEqual(out[0], inside_partial)

    def test_event_pipeline_confirmation_best_shot_and_clip_finish(self) -> None:
        cfg = DetectorConfig(confirm_hits=2, confirm_window=3, cooldown_sec=15.0, post_record_sec=10.0, max_clip_sec=25.0)
        pipe = EventPipeline(cfg)
        frame = np.zeros((100, 100, 3), dtype=np.uint8)

        d1 = Detection(0.3, 0.3, 0.5, 0.6, score=0.60)
        d2 = Detection(0.31, 0.3, 0.51, 0.65, score=0.90)  # better shot

        # Frame 1: 1 hit (not yet confirmed)
        r1 = pipe.step([d1], 10.0, frame)
        self.assertFalse(r1.started_event)

        # Frame 2: 2nd hit -> CONFIRMED & starts recording
        r2 = pipe.step([d1], 10.5, frame)
        self.assertTrue(r2.started_event)
        self.assertTrue(r2.active)

        # Frame 3: higher score * height_ratio becomes best_detection
        r3 = pipe.step([d2], 11.0, frame)
        self.assertTrue(r3.active)
        self.assertAlmostEqual(pipe.active_event.best_detection.score, 0.90)

        # After post_record_sec with no person -> finishes event
        r_end = pipe.step([], 21.0, frame)
        self.assertIsNotNone(r_end.finished_event)
        self.assertAlmostEqual(r_end.finished_event.best_detection.score, 0.90)

    def test_prebuffer_ring_slices_from_keyframe(self) -> None:
        ring = PreBufferRing(max_seconds=5.0)
        tb = Fraction(1, 90000)
        # Push non-keyframe, then keyframe at t=1.0, then frames up to t=8.0 with another keyframe at t=4.0
        ring.push(BufferedPacket(True, False, 0.5, 1, 1, tb, b"p0"))
        ring.push(BufferedPacket(True, True, 1.0, 2, 2, tb, b"k1"))
        ring.push(BufferedPacket(True, False, 2.0, 3, 3, tb, b"p2"))
        ring.push(BufferedPacket(True, True, 4.0, 4, 4, tb, b"k4"))
        ring.push(BufferedPacket(True, False, 8.0, 5, 5, tb, b"p8"))
        ring.push(BufferedPacket(True, True, 9.5, 6, 6, tb, b"k9"))

        snap = ring.snapshot_from_keyframe()
        self.assertTrue(len(snap) >= 2)
        self.assertTrue(snap[0].is_keyframe)
        self.assertEqual(snap[0].data, b"k4")


if __name__ == "__main__":
    unittest.main()

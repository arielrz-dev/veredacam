"""Phase 0 PC Spike Benchmark for veredacam (Option B).

Measures:
1. ONNX Runtime CPU inference latency (mean, p50, p95) for YOLOX-Nano and YOLOX-Tiny
   with 2 and 4 intra-op threads on the host CPU.
2. End-to-end MediaMTX + PyAV RTSP decoding + MotionGate + ONNX Runtime CPU workload
   with 2 and 3 simultaneous 720p@15fps H.264 streams (isolated from simulated phone
   publisher processes so CPU/RAM reflect real PC production usage).
3. MediaMTX WHEP endpoint availability check for the 2x1 / 2x2 browser viewer.
"""

from __future__ import annotations

import json
import multiprocessing as mp
import os
import statistics
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.request
from pathlib import Path

import av
import numpy as np
import onnxruntime as ort
import psutil


ROOT = Path(__file__).resolve().parent.parent
MEDIAMTX_BIN = ROOT / "deploy" / "bin" / "mediamtx.exe"
MEDIAMTX_CFG = ROOT / "deploy" / "mediamtx.yml"
MODELS_DIR = ROOT / "detector" / "models"


def preprocess_yolox(frame_rgb: np.ndarray, input_size: tuple[int, int] = (416, 416)) -> np.ndarray:
    """Fast letterbox/nearest resize to NCHW float32 matching YOLOX ONNX input."""
    h, w, _ = frame_rgb.shape
    ih, iw = input_size
    ys = (np.arange(ih) * h // ih).astype(np.int32)
    xs = (np.arange(iw) * w // iw).astype(np.int32)
    resized = frame_rgb[np.ix_(ys, xs)]
    # YOLOX ONNX expects BGR float32 in [0, 255] NCHW
    bgr = resized[:, :, ::-1].astype(np.float32)
    chw = np.transpose(bgr, (2, 0, 1))
    return np.ascontiguousarray(chw[None, ...])


def benchmark_onnx_latency(model_path: Path, threads_list: list[int], warmup: int = 10, runs: int = 40) -> list[dict]:
    results = []
    synthetic_rgb = np.random.randint(0, 255, size=(720, 1280, 3), dtype=np.uint8)
    for num_threads in threads_list:
        opts = ort.SessionOptions()
        opts.intra_op_num_threads = num_threads
        opts.inter_op_num_threads = 1
        opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL

        sess = ort.InferenceSession(str(model_path), sess_options=opts, providers=["CPUExecutionProvider"])
        inp = sess.get_inputs()[0]
        ih, iw = int(inp.shape[2]), int(inp.shape[3])
        tensor = preprocess_yolox(synthetic_rgb, (ih, iw))

        for _ in range(warmup):
            sess.run(None, {inp.name: tensor})

        latencies_ms = []
        for _ in range(runs):
            t0 = time.perf_counter()
            sess.run(None, {inp.name: tensor})
            latencies_ms.append((time.perf_counter() - t0) * 1000.0)

        latencies_ms.sort()
        p50 = statistics.median(latencies_ms)
        p95 = latencies_ms[int(len(latencies_ms) * 0.95) - 1]
        mean = statistics.mean(latencies_ms)
        results.append({
            "model": model_path.name,
            "input_shape": [int(x) if isinstance(x, int) else str(x) for x in inp.shape],
            "threads": num_threads,
            "mean_ms": round(mean, 2),
            "p50_ms": round(p50, 2),
            "p95_ms": round(p95, 2),
            "max_fps": round(1000.0 / mean, 1),
        })
    return results


def phone_publisher_worker(cam_name: str, stop_event: mp.Event, fps: int = 15, width: int = 1280, height: int = 720) -> None:
    """Simulates an Android phone pushing 720p@15fps H.264 over TCP RTSP to MediaMTX."""
    url = f"rtsp://127.0.0.1:8554/cam/{cam_name}"
    container = av.open(url, mode="w", format="rtsp", options={"rtsp_transport": "tcp"})
    stream = container.add_stream("libx264", rate=fps)
    stream.width = width
    stream.height = height
    stream.pix_fmt = "yuv420p"
    stream.options = {"preset": "ultrafast", "tune": "zerolatency", "g": str(fps * 2), "b": "1000k"}

    base = np.full((height, width, 3), 40, dtype=np.uint8)
    frame_idx = 0
    interval = 1.0 / fps
    try:
        while not stop_event.is_set():
            t0 = time.perf_counter()
            img = base.copy()
            # Moving white rectangle simulating sidewalk motion
            x = (frame_idx * 24) % (width - 120)
            img[200:520, x : x + 120] = 220
            video_frame = av.VideoFrame.from_ndarray(img, format="rgb24")
            for packet in stream.encode(video_frame):
                container.mux(packet)
            frame_idx += 1
            sleep_s = interval - (time.perf_counter() - t0)
            if sleep_s > 0:
                time.sleep(sleep_s)
    finally:
        try:
            for packet in stream.encode(None):
                container.mux(packet)
            container.close()
        except Exception:
            pass


def detector_worker_process(
    cam_names: list[str],
    model_path_str: str,
    target_det_fps: float,
    run_inference: bool,
    threads: int,
    stop_event: mp.Event,
    result_queue: mp.Queue,
) -> None:
    """Production-like PC detector process reading N RTSP streams and running ONNX CPU."""
    opts = ort.SessionOptions()
    opts.intra_op_num_threads = threads
    opts.inter_op_num_threads = 1
    opts.graph_optimization_level = ort.GraphOptimizationLevel.ORT_ENABLE_ALL

    sess = ort.InferenceSession(model_path_str, sess_options=opts, providers=["CPUExecutionProvider"])
    inp = sess.get_inputs()[0]
    inp_name = inp.name
    ih, iw = int(inp.shape[2]), int(inp.shape[3])

    infer_lock = threading.Lock()
    stats = {name: {"decoded": 0, "inferred": 0, "latencies_ms": []} for name in cam_names}

    def reader_thread(cam_name: str) -> None:
        url = f"rtsp://127.0.0.1:8554/cam/{cam_name}"
        container = None
        for _ in range(25):
            if stop_event.is_set():
                return
            try:
                container = av.open(url, options={"rtsp_transport": "tcp", "stimeout": "3000000"})
                break
            except Exception:
                time.sleep(0.3)
        if container is None:
            return

        stream = container.streams.video[0]
        stream.thread_type = "AUTO"
        min_period = 1.0 / target_det_fps
        last_infer_ts = 0.0
        prev_gray = None

        try:
            for frame in container.decode(video=0):
                if stop_event.is_set():
                    break
                stats[cam_name]["decoded"] += 1
                now = time.perf_counter()
                if now - last_infer_ts < min_period:
                    continue
                last_infer_ts = now

                rgb = frame.to_ndarray(format="rgb24")
                # MotionGate: 64x36 grayscale mean abs diff
                small = rgb[::20, ::20, :].mean(axis=2)
                moved = True
                if prev_gray is not None:
                    diff = float(np.abs(small - prev_gray).mean())
                    moved = diff > 1.0
                prev_gray = small

                if run_inference and moved:
                    tensor = preprocess_yolox(rgb, (ih, iw))
                    t0 = time.perf_counter()
                    with infer_lock:
                        sess.run(None, {inp_name: tensor})
                    dt_ms = (time.perf_counter() - t0) * 1000.0
                    stats[cam_name]["inferred"] += 1
                    stats[cam_name]["latencies_ms"].append(dt_ms)
        except Exception:
            pass
        finally:
            try:
                container.close()
            except Exception:
                pass

    t_start = time.perf_counter()
    threads_list = [threading.Thread(target=reader_thread, args=(c,), daemon=True) for c in cam_names]
    for t in threads_list:
        t.start()
    for t in threads_list:
        t.join()
    elapsed = time.perf_counter() - t_start
    result_queue.put({"elapsed_s": elapsed, "stats": stats})


def check_whep_endpoint(cam_name: str) -> dict:
    url = f"http://127.0.0.1:8889/cam/{cam_name}/whep"
    req = urllib.request.Request(url, method="OPTIONS")
    try:
        with urllib.request.urlopen(req, timeout=3) as resp:
            return {"url": url, "status": resp.status, "allow": resp.headers.get("Allow", "")}
    except urllib.error.HTTPError as e:
        return {"url": url, "status": e.code, "allow": e.headers.get("Allow", "")}
    except Exception as e:
        return {"url": url, "status": f"ERROR: {e}"}


def run_multistream_scenario(
    num_cams: int,
    model_path: Path,
    target_det_fps: float,
    run_inference: bool,
    threads: int,
    duration_s: int = 15,
) -> dict:
    cam_names = [f"cam{i}" for i in range(1, num_cams + 1)]
    mtx_proc = subprocess.Popen(
        [str(MEDIAMTX_BIN), str(MEDIAMTX_CFG)],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
    )
    time.sleep(1.5)

    pub_stop = mp.Event()
    det_stop = mp.Event()
    result_queue: mp.Queue = mp.Queue()
    publishers: list[mp.Process] = []
    det_proc: mp.Process | None = None

    try:
        for name in cam_names:
            p = mp.Process(target=phone_publisher_worker, args=(name, pub_stop))
            p.start()
            publishers.append(p)
        time.sleep(2.5)

        whep_check = check_whep_endpoint(cam_names[0])

        det_proc = mp.Process(
            target=detector_worker_process,
            args=(cam_names, str(model_path), target_det_fps, run_inference, threads, det_stop, result_queue),
        )
        det_proc.start()

        mtx_ps = psutil.Process(mtx_proc.pid)
        det_ps = psutil.Process(det_proc.pid)
        ncpu = psutil.cpu_count(logical=True) or 4

        # Prime cpu_percent counters
        mtx_ps.cpu_percent(interval=None)
        det_ps.cpu_percent(interval=None)
        time.sleep(2.0)

        mtx_cpu_samples, det_cpu_samples = [], []
        mtx_ram_samples, det_ram_samples = [], []

        end_ts = time.perf_counter() + duration_s
        while time.perf_counter() < end_ts:
            time.sleep(1.0)
            mtx_cpu_samples.append(mtx_ps.cpu_percent(interval=None) / ncpu)
            det_cpu_samples.append(det_ps.cpu_percent(interval=None) / ncpu)
            mtx_ram_samples.append(mtx_ps.memory_info().rss / (1024 * 1024))
            det_ram_samples.append(det_ps.memory_info().rss / (1024 * 1024))

        det_stop.set()
        det_res = result_queue.get(timeout=10)
        det_proc.join(timeout=5)
        pub_stop.set()
        for p in publishers:
            p.join(timeout=5)

        all_lats = []
        per_cam = {}
        elapsed = max(det_res["elapsed_s"], 0.1)
        for name, st in det_res["stats"].items():
            all_lats.extend(st["latencies_ms"])
            per_cam[name] = {
                "decoded_fps": round(st["decoded"] / elapsed, 1),
                "inferred_fps": round(st["inferred"] / elapsed, 2),
            }
        all_lats.sort()
        p95_lat = round(all_lats[int(len(all_lats) * 0.95) - 1], 2) if all_lats else 0.0
        mean_lat = round(statistics.mean(all_lats), 2) if all_lats else 0.0

        return {
            "cams": num_cams,
            "model": model_path.name if run_inference else "motion_gate_only",
            "target_det_fps": target_det_fps,
            "threads": threads,
            "whep_check": whep_check,
            "mediamtx_cpu_pct": round(statistics.mean(mtx_cpu_samples), 2),
            "mediamtx_ram_mb": round(max(mtx_ram_samples), 1),
            "detector_cpu_pct": round(statistics.mean(det_cpu_samples), 2),
            "detector_ram_mb": round(max(det_ram_samples), 1),
            "total_pc_prod_cpu_pct": round(statistics.mean(mtx_cpu_samples) + statistics.mean(det_cpu_samples), 2),
            "total_pc_prod_ram_mb": round(max(mtx_ram_samples) + max(det_ram_samples), 1),
            "infer_mean_ms": mean_lat,
            "infer_p95_ms": p95_lat,
            "per_cam": per_cam,
        }
    finally:
        det_stop.set()
        pub_stop.set()
        if det_proc and det_proc.is_alive():
            det_proc.terminate()
        for p in publishers:
            if p.is_alive():
                p.terminate()
        if mtx_proc.poll() is None:
            mtx_proc.terminate()
            try:
                mtx_proc.wait(timeout=5)
            except Exception:
                mtx_proc.kill()


def main() -> None:
    nano = MODELS_DIR / "yolox_nano.onnx"
    tiny = MODELS_DIR / "yolox_tiny.onnx"

    print("=== 1. ONNX Runtime CPU Latency Benchmark ===", flush=True)
    lat_results = []
    for m in (nano, tiny):
        lat_results.extend(benchmark_onnx_latency(m, threads_list=[2, 4]))
    print(json.dumps(lat_results, indent=2), flush=True)

    print("\n=== 2. End-to-End Multi-Stream PC Workload (MediaMTX + Detector) ===", flush=True)
    scenarios = [
        (2, nano, 4.0, True, 2),
        (3, nano, 4.0, True, 2),
        (2, tiny, 4.0, True, 2),
        (3, tiny, 4.0, True, 2),
        (3, nano, 4.0, False, 2),  # quiet sidewalk (MotionGate skips ONNX)
    ]
    e2e_results = []
    for num_cams, model_path, det_fps, run_inf, threads in scenarios:
        res = run_multistream_scenario(num_cams, model_path, det_fps, run_inf, threads, duration_s=15)
        e2e_results.append(res)
        print(json.dumps(res, indent=2), flush=True)

    out_path = ROOT / "docs" / "phase0_pc_benchmark.json"
    out_path.write_text(json.dumps({"latency": lat_results, "e2e": e2e_results}, indent=2), encoding="utf-8")
    print(f"\nSaved raw results to {out_path}", flush=True)


if __name__ == "__main__":
    mp.freeze_support()
    main()

"""Index sampled video frames on the same playback timeline as speech."""

import json
import math
import re
import subprocess

from PIL import Image
import visual_embeddings

from documents import MAX_FRAGMENTS, Rejected
from images import describe_and_read, inspect_image
from transcription import INPUT_OPTIONS, MAX_SECONDS, transcribe


def video_metadata(source):
    # Skip album art when selecting the video stream.
    probe = subprocess.run(
        ["ffprobe", "-v", "error", *INPUT_OPTIONS, "-select_streams", "V:0",
         "-show_entries", "stream=index:format=duration", "-of", "json", str(source)],
        capture_output=True, timeout=20,
    )
    if probe.returncode:
        raise Rejected("invalid_media_format")
    metadata = json.loads(probe.stdout)
    duration = metadata.get("format", {}).get("duration")
    duration = float(duration) if duration and duration != "N/A" else None
    if duration is not None and (not math.isfinite(duration) or duration > MAX_SECONDS):
        raise Rejected("media_duration_exceeded")
    return bool(metadata["streams"]), duration


def inspect_video(source, question, target):
    has_video, duration = video_metadata(source)
    if not has_video:
        return []
    if target is not None:
        if target >= (duration or MAX_SECONDS):
            return []
        selection, limit = f"gte(t,{target})", 1
    else:
        step = max(0.25, (duration or MAX_SECONDS) / 4)
        selection = f"gte(t,{step / 2})*(isnan(prev_selected_t)+gte(t-prev_selected_t,{step}))"
        limit = 4
    result = []
    for start, path in sorted(sample_frames(source, selection, limit, "inspect", timeout=12).items()):
        if target is not None and abs(start - target * 1000) > 1000:
            continue
        observed = inspect_image(path, "image/jpeg", question, "", "", timeout=8)
        if observed["answer"] and observed["observation"]:
            result.append({"text": observed["observation"], "section": "Lo que se ve",
                           "start_ms": start, "end_ms": start + 1})
    return result


def extract_video(source, audio):
    has_video, duration = video_metadata(source)
    if not has_video:
        return transcribe(source, audio)
    try:
        result = transcribe(source, audio)
    except Rejected as exc:
        if str(exc) not in {"no_audio_track", "no_speech_detected"}:
            raise
        result = []
    for item in result:
        item["section"] = "Lo que se oye"

    # Keep the actual presentation time of each selected frame, including a
    # delayed video track. A point citation covers just that instant.
    interval = max(3, math.ceil(float(duration or MAX_SECONDS) / 8))
    frames = sample_frames(source, f"isnan(prev_selected_t)+gte(t-prev_selected_t,{interval})", 8, "periodic")
    scenes = sample_frames(source, "gt(scene,0.30)*(isnan(prev_selected_t)+gte(t-prev_selected_t,0.5))", 4, "scene")
    frames.update(scenes)
    for start, path in sorted(frames.items()):
        with Image.open(path) as frame:
            reading = describe_and_read(frame)
            vector = visual_embeddings.embed(image=frame) if visual_embeddings.ENABLED else None
        text = "\n".join(filter(None, (reading["description"].strip(), reading["visible_text"].strip())))
        if text:
            item = {"text": text[:1000], "section": "Lo que se ve",
                    "start_ms": start, "end_ms": start + 1}
            if vector is not None:
                item["visual_vector"] = vector
            result.append(item)
    if not result:
        raise Rejected("no_extractable_text")
    if len(result) > MAX_FRAGMENTS:
        raise Rejected("too_many_fragments")
    return result


def sample_frames(source, selection, limit, prefix, timeout=120):
    output = subprocess.run(
        ["ffmpeg", "-nostdin", "-hide_banner", "-nostats", "-copyts", "-start_at_zero",
         *INPUT_OPTIONS, "-threads", "1", "-i", str(source), "-map", "0:V:0",
         "-vf", f"select='{selection}',"
         "scale=768:768:force_original_aspect_ratio=decrease,showinfo",
         "-fps_mode", "vfr", "-frames:v", str(limit), "-t", str(MAX_SECONDS),
         str(source.parent / f"{prefix}-%02d.jpg")], capture_output=True, timeout=timeout,
    )
    if output.returncode:
        raise Rejected("invalid_media_format")
    times = re.findall(rb"\bn:\s*\d+\s+pts:\s*-?\d+\s+pts_time:([\d.eE+-]+)", output.stderr)
    paths = sorted(source.parent.glob(f"{prefix}-*.jpg"))
    if len(paths) > len(times):
        raise RuntimeError("Missing video frame timestamps")
    return {max(0, round(float(pts) * 1000)): path for path, pts in zip(paths, times)}

"""Extract speech fragments on the original media timeline."""

from functools import lru_cache
from math import ceil, floor, isfinite
import logging
import os
import subprocess
from types import SimpleNamespace
import wave

from documents import MAX_FRAGMENTS, Rejected, split_text

SAMPLE_RATE = 16000
MAX_SECONDS = 30 * 60
INPUT_OPTIONS = (
    "-protocol_whitelist", "file",
    "-format_whitelist", "aiff,avi,flac,matroska,webm,mov,mp4,m4a,3gp,3g2,mj2,mp3,ogg,wav",
)
DEVICE = os.getenv("MAR_TRANSCRIPTION_DEVICE", "cpu")


def prepare_transcription():
    if DEVICE == "cpu":
        return "CPU"
    if DEVICE == "cuda":
        from ctypes import CDLL

        import ctranslate2

        CDLL("libcublas.so.12")
        CDLL("libcudnn.so.9")
        if "float16" in ctranslate2.get_supported_compute_types("cuda"):
            whisper()
            return "NVIDIA CUDA (FP16)"
    if DEVICE == "rocm":
        import torch

        if torch.version.hip and torch.cuda.is_available() and torch.ones(1, device="cuda").item() == 1:
            rocm_whisper()
            return f"AMD ROCm {torch.version.hip} ({torch.cuda.get_device_name(0)})"
    raise RuntimeError(f"The requested transcription device is not available: {DEVICE}")


@lru_cache(maxsize=1)
def whisper():
    from faster_whisper import WhisperModel
    from faster_whisper.utils import download_model

    path = download_model("dropbox-dash/faster-whisper-large-v3-turbo", revision="0a363e9161cbc7ed1431c9597a8ceaf0c4f78fcf")
    if DEVICE == "cuda":
        return WhisperModel(path, device="cuda", compute_type="float16")
    return WhisperModel(path, device="cpu", compute_type="int8", cpu_threads=4)


@lru_cache(maxsize=1)
def rocm_whisper():
    import torch
    from transformers import AutoProcessor, WhisperForConditionalGeneration, pipeline

    model_id = "openai/whisper-large-v3-turbo"
    revision = "41f01f3fe87f28c78e2fbf8b568835947dd65ed9"
    processor = AutoProcessor.from_pretrained(model_id, revision=revision)
    model = WhisperForConditionalGeneration.from_pretrained(
        model_id, revision=revision, use_safetensors=True, dtype=torch.float16,
    )
    return pipeline(
        "automatic-speech-recognition", model=model, tokenizer=processor.tokenizer,
        feature_extractor=processor.feature_extractor, device="cuda:0",
    )


def rocm_segments(samples):
    from faster_whisper.vad import get_speech_timestamps

    # Decode bounded speech windows and map model timestamps back to the original.
    for speech in get_speech_timestamps(samples, max_speech_duration_s=30):
        start, end = speech["start"], speech["end"]
        offset = start / SAMPLE_RATE
        duration = (end - start) / SAMPLE_RATE
        result = rocm_whisper()(
            samples[start:end], return_timestamps=True, generate_kwargs={"task": "transcribe", "num_beams": 5},
        )
        for chunk in result["chunks"]:
            local_start, local_end = chunk["timestamp"]
            yield SimpleNamespace(
                start=offset + (0 if local_start is None else local_start),
                end=offset + (duration if local_end is None else min(duration, local_end)),
                text=chunk["text"],
            )


def normalize(source, audio):
    try:
        stream = subprocess.run(
            ["ffprobe", "-v", "error", *INPUT_OPTIONS, "-select_streams", "a:0",
             "-show_entries", "stream=index", "-of", "csv=p=0", str(source)],
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=True, timeout=20,
        )
        if not stream.stdout.strip():
            raise Rejected("no_audio_track")
        subprocess.run(
            ["ffmpeg", "-nostdin", "-v", "error", "-xerror", "-copyts", "-start_at_zero",
             *INPUT_OPTIONS, "-threads", "1", "-i", str(source), "-map", "0:a:0",
             "-af", "aresample=async=1:first_pts=0", "-ac", "1", "-ar", str(SAMPLE_RATE),
             "-t", str(MAX_SECONDS + 1), "-c:a", "pcm_s16le", str(audio)],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, check=True, timeout=90,
        )
    except subprocess.CalledProcessError as exc:
        raise Rejected("invalid_media_format") from exc


def transcript_fragments(segments, duration_ms):
    result = []
    for segment in segments:
        if not isfinite(segment.start) or not isfinite(segment.end):
            raise ValueError("Non-finite transcription timestamps")
        start = max(0, floor(segment.start * 1000))
        end = min(duration_ms, ceil(segment.end * 1000))
        if end <= start:
            continue
        for text in split_text(segment.text):
            result.append({"text": text, "start_ms": start, "end_ms": end})
            if len(result) > MAX_FRAGMENTS:
                raise Rejected("too_many_fragments")
    if not result:
        raise Rejected("no_speech_detected")
    return result


def transcribe(source, audio):
    import numpy as np

    normalize(source, audio)
    with wave.open(str(audio), "rb") as wav:
        frames = wav.getnframes()
        if frames > MAX_SECONDS * SAMPLE_RATE:
            raise Rejected("media_duration_exceeded")
        if not frames:
            raise Rejected("no_speech_detected")
        samples = np.frombuffer(wav.readframes(frames), dtype="<i2").astype(np.float32)
    samples /= 32768
    duration_ms = ceil(frames * 1000 / SAMPLE_RATE)
    if DEVICE == "rocm":
        try:
            return transcript_fragments(rocm_segments(samples), duration_ms)
        except RuntimeError as exc:
            if "miopenStatusUnknownError" not in str(exc):
                raise
            logging.getLogger(__name__).warning("MIOpen could not run Whisper. Retrying on CPU.")
    segments, _ = whisper().transcribe(
        samples, vad_filter=True, condition_on_previous_text=False,
    )
    return transcript_fragments(segments, duration_ms)

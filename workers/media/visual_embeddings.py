"""Shared image and text retrieval space for the visual index."""

from functools import lru_cache
import os
from threading import Lock

ENABLED = os.getenv("MAR_VISUAL_EMBEDDINGS", "false") == "true"
MODEL = "google/siglip-base-patch16-224"
LOCK = Lock()
REVISION = "7fd15f0689c79d79e38b1c2e2e2370a7bf2761ed"


@lru_cache(maxsize=1)
def model():
    from transformers import AutoProcessor, SiglipModel

    processor = AutoProcessor.from_pretrained(MODEL, revision=REVISION)
    encoder = SiglipModel.from_pretrained(MODEL, revision=REVISION, use_safetensors=True).eval()
    return processor, encoder


def embed(*, image=None, text=None):
    import torch

    with LOCK, torch.inference_mode():
        processor, encoder = model()
        if image is not None:
            inputs = processor(images=image.convert("RGB"), return_tensors="pt")
            features = encoder.get_image_features(**inputs)
        else:
            inputs = processor(text=[text], padding="max_length", truncation=True, return_tensors="pt")
            features = encoder.get_text_features(**inputs)
        return torch.nn.functional.normalize(features.float(), dim=-1)[0].tolist()

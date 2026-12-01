FROM python:3.12-slim-bookworm

RUN apt-get update && apt-get install -y --no-install-recommends \
      ffmpeg libdrm-amdgpu1 libelf1 libgl1 libglib2.0-0 libgomp1 libnuma1 \
      tesseract-ocr tesseract-ocr-eng tesseract-ocr-spa \
    && rm -rf /var/lib/apt/lists/*

ENV PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1 HF_HOME=/models
WORKDIR /app
COPY workers/media/requirements.txt ./
ARG MEDIA_ACCELERATOR=cpu
ARG ROCM_GPU_ARCH
RUN case "$MEDIA_ACCELERATOR" in \
      cpu) pip install --no-cache-dir --index-url https://download.pytorch.org/whl/cpu \
        torch==2.15.0+cpu torchvision==0.29.2+cpu ;; \
      cuda) pip install --no-cache-dir --index-url https://download.pytorch.org/whl/cu128 \
        torch==2.11.0+cu128 torchvision==0.26.0+cu128 ;; \
      rocm) pip install --no-cache-dir --index-url https://stable.repo.amd.com/rocm/whl-next/ \
        "torch[device-${ROCM_GPU_ARCH}]==2.15.0+rocm10.2.0" torchvision==0.29.2+rocm10.2.0 ;; \
      *) exit 1 ;; \
    esac \
    && pip install --no-cache-dir -r requirements.txt
RUN if [ "$MEDIA_ACCELERATOR" = cuda ]; then \
      printf '%s\n' /usr/local/lib/python3.12/site-packages/nvidia/cublas/lib \
         /usr/local/lib/python3.12/site-packages/nvidia/cudnn/lib \
         /usr/local/lib/python3.12/site-packages/nvidia/cuda_nvrtc/lib \
         > /etc/ld.so.conf.d/mar-nvidia.conf \
      && ldconfig; \
    fi
RUN pip install --no-cache-dir sentencepiece==0.2.1
ENV MAR_TRANSCRIPTION_DEVICE=${MEDIA_ACCELERATOR}
RUN useradd -u 10001 -m mar && mkdir /models && chown mar /models
COPY workers/media/documents.py workers/media/transcription.py workers/media/images.py workers/media/video.py workers/media/visual_embeddings.py workers/media/server.py ./
USER mar
EXPOSE 8090
ENTRYPOINT ["python", "server.py"]

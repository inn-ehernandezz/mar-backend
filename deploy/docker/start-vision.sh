#!/bin/sh
set -eu

origin=https://huggingface.co/Qwen/Qwen3-VL-2B-Instruct-GGUF/resolve/52d6c8ffea26cc873ac5ad116f8631268d7eb503
model=Qwen3VL-2B-Instruct-Q4_K_M.gguf
projector=mmproj-Qwen3VL-2B-Instruct-Q8_0.gguf

download() {
    file=$1 hash=$2
    if [ -f "/models/$file" ]; then
        return
    fi
    curl -fLsS --retry 3 --connect-timeout 10 --max-time 480 "$origin/$file" -o "/models/$file.partial"
    printf '%s  %s\n' "$hash" "/models/$file.partial" | sha256sum -c -
    mv "/models/$file.partial" "/models/$file"
}

download "$model" 089d75c52f4b7ffc56ba998ffc50aae89fcafc755f9e7208aacca281dca6c2ae
download "$projector" f9a68fabba69c3b81e153367b2c7521030b0fa8bb0de400c9599c8e6725f9c82

exec /opt/llama/llama-server --host 0.0.0.0 --port 8000 \
    --model "/models/$model" --mmproj "/models/$projector" \
    --device Vulkan0 --gpu-layers 999 --mmproj-device Vulkan0 \
    --ctx-size 2048 --batch-size 128 --ubatch-size 128 --parallel 1 --image-max-tokens 720 \
    --alias Qwen/Qwen3-VL-2B-Instruct --no-warmup

#!/usr/bin/env bash
set -euo pipefail

scope=$1
shift
compose=("$@")
accelerator=${MAR_PROCESSING_ACCELERATOR:-gpu}
query_accelerator=${MAR_RAG_ACCELERATOR:-$accelerator}
timeout=${MAR_PROCESSING_START_TIMEOUT:-600}
media_services=(media media-documents media-audio media-video)

case "$scope" in
    all|models|queries) ;;
    *) printf 'Unknown startup scope: %s\n' "$scope" >&2; exit 2 ;;
esac
if [[ "$scope" == queries ]]; then
    case "$query_accelerator" in
        auto|cpu|gpu) ;;
        *) printf 'MAR_RAG_ACCELERATOR must be auto, cpu or gpu.\n' >&2; exit 2 ;;
    esac
fi
case "$accelerator" in
    auto|cpu|gpu) ;;
    *) printf 'MAR_PROCESSING_ACCELERATOR must be auto, cpu or gpu.\n' >&2; exit 2 ;;
esac
if [[ ! "$timeout" =~ ^[1-9][0-9]*$ ]]; then
    printf 'MAR_PROCESSING_START_TIMEOUT must be a positive integer in seconds.\n' >&2
    exit 2
fi

docker_info=$(docker info --format '{{.Architecture}} {{if index .Runtimes "nvidia"}}nvidia{{end}}')
read -r architecture runtime <<< "$docker_info"
registry=ghcr.io/huggingface/text-embeddings-inference
cpu_tag=cpu-1.9
if [[ "$architecture" == aarch64 || "$architecture" == arm64 ]]; then
    cpu_tag=cpu-arm64-1.9
fi

nvidia_tag_for() {
    if [[ "$architecture" == aarch64 || "$architecture" == arm64 ]]; then
        [[ "$1" == 12.1 ]] && printf '%s\n' '121-1.9'
        return
    fi
    case "$1" in
        7.5) printf '%s\n' 'turing-1.9' ;;
        8.0) printf '%s\n' '1.9' ;;
        8.6) printf '%s\n' '86-1.9' ;;
        8.9) printf '%s\n' '89-1.9' ;;
        9.0) printf '%s\n' 'hopper-1.9' ;;
        10.0) printf '%s\n' '100-1.9' ;;
        12.0) printf '%s\n' '120-1.9' ;;
        *) return 1 ;;
    esac
}

nvidia_tag=
nvidia_device=
gpu_list=
query_gpu_requested=false
if [[ "$scope" == queries && "$query_accelerator" != cpu ]]; then
    query_gpu_requested=true
fi
if { [[ "$accelerator" != cpu ]] || "$query_gpu_requested"; } &&
        { [[ "$accelerator" == gpu || "$query_accelerator" == gpu || "$runtime" == nvidia ]] || command -v nvidia-smi >/dev/null; }; then
    probe=(docker run --rm --network none)
    if [[ "$runtime" == nvidia ]]; then
        probe+=(--runtime=nvidia)
    fi
    if gpu_list=$("${probe[@]}" --gpus all \
        -e NVIDIA_DRIVER_CAPABILITIES=compute,utility ubuntu:24.04 \
        nvidia-smi --query-gpu=uuid,compute_cap,memory.free --format=csv,noheader,nounits 2>&1); then
        most_free=-1
        while IFS=, read -r uuid capability memory; do
            capability=${capability//[[:space:]]/}
            memory=${memory//[[:space:]]/}
            if [[ "$uuid" == GPU-* && "$memory" =~ ^[0-9]+$ ]] &&
                    tag=$(nvidia_tag_for "$capability") && (( memory > most_free )); then
                most_free=$memory
                nvidia_tag=$tag
                nvidia_device=$uuid
            fi
        done <<< "$gpu_list"
    fi
fi

amd_device=
if { [[ "$accelerator" != cpu ]] || "$query_gpu_requested"; } &&
        [[ "$architecture" == x86_64 || "$architecture" == amd64 ]] &&
        { [[ -c /dev/kfd ]] || [[ "$accelerator" == gpu || "$query_accelerator" == gpu ]]; }; then
    # Match AMD render nodes to ROCm compute targets and prefer more VRAM.
    if amd_info=$(docker run --rm --network none --device /dev/kfd --device /dev/dri ubuntu:24.04 \
        sh -ec '
          best=-1
          selected=
          for node in /dev/dri/renderD*; do
              [ -c "$node" ] || continue
              device="/sys/class/drm/${node##*/}/device"
              vendor=$(cat "$device/vendor" 2>/dev/null) || continue
              [ "$vendor" = 0x1002 ] || continue
              for properties in /sys/class/kfd/kfd/topology/nodes/*/properties; do
                  [ -r "$properties" ] || continue
                  minor=$(sed -n "s/^drm_render_minor //p" "$properties")
                  [ "$minor" = "${node##*renderD}" ] || continue
                  version=$(sed -n "s/^gfx_target_version //p" "$properties")
                  [ "${version:-0}" -gt 0 ] || continue
                  vram=$(cat "$device/mem_info_vram_total" 2>/dev/null) || vram=0
                  [ "$vram" -gt "$best" ] || continue
                  best=$vram
                  selected=$node
                  target=$(printf "gfx%d%d%x" "$((version / 10000))" "$((version / 100 % 100))" "$((version % 100))")
              done
          done
          [ -n "$selected" ]
          printf "%s %s %s %s\n" "$selected" "$(stat -c %g "$selected")" "$(stat -c %g /dev/kfd)" "$target"
        ' 2>/dev/null); then
        read -r amd_device amd_render_group amd_kfd_group amd_target <<< "$amd_info"
    fi
fi

if [[ -n "$amd_device" ]]; then
    export MAR_PROCESSING_AMD_RENDER="$amd_device"
    export MAR_PROCESSING_AMD_RENDER_GROUP="$amd_render_group"
    export MAR_PROCESSING_AMD_KFD_GROUP="$amd_kfd_group"
    export MAR_PROCESSING_AMD_GFX="$amd_target"
fi
if [[ -n "$nvidia_device" ]]; then
    export MAR_PROCESSING_GPU_DEVICE="$nvidia_device"
fi

if [[ -z "$nvidia_device" && -z "$amd_device" ]] &&
    { [[ "$accelerator" == gpu ]] || [[ "$scope" == queries && "$query_accelerator" == gpu ]]; }; then
    if [[ -n "$gpu_list" && "$gpu_list" != GPU-* ]]; then
        printf '%s\n' "$gpu_list" >&2
    fi
    printf 'GPU mode requires an NVIDIA or AMD GPU that is compatible and visible from Docker.\n' >&2
    exit 1
fi

export MAR_BGE_M3_IMAGE="$registry:$cpu_tag"
export MAR_BGE_M3_CPU_IMAGE="$registry:$cpu_tag"
if [[ "$scope" != models ]]; then
    "${compose[@]}" build api
fi

selected_compose=()
embedding_on_gpu=false

if [[ "$accelerator" != cpu && -n "$nvidia_tag" ]]; then
    export MAR_BGE_M3_IMAGE="$registry:$nvidia_tag"
    gpu_compose=("${compose[@]}" -f deploy/compose/compose.documents.gpu.yaml)
    printf 'BGE-M3: trying NVIDIA GPU %s with %s.\n' "$nvidia_device" "$MAR_BGE_M3_IMAGE"
    if "${gpu_compose[@]}" up -d --wait --wait-timeout "$timeout" embeddings; then
        selected_compose=("${gpu_compose[@]}")
        embedding_on_gpu=true
    else
        printf 'BGE-M3 did not start on NVIDIA.\n' >&2
    fi
fi

if (( ${#selected_compose[@]} == 0 )) && [[ "$accelerator" != cpu && -n "$amd_device" ]]; then
    amd_compose=("${compose[@]}" -f deploy/compose/compose.documents.amd.yaml)
    printf 'BGE-M3: trying AMD GPU %s (%s) with ROCm.\n' "$amd_device" "$amd_target"
    if "${amd_compose[@]}" build embeddings &&
        "${amd_compose[@]}" up -d --no-build --wait --wait-timeout "$timeout" embeddings; then
        selected_compose=("${amd_compose[@]}")
        embedding_on_gpu=true
    else
        printf 'BGE-M3 did not start on AMD ROCm.\n' >&2
    fi
fi

if (( ${#selected_compose[@]} == 0 )); then
    if [[ "$accelerator" == gpu ]]; then
        printf 'Could not start BGE-M3 on GPU.\n' >&2
        exit 1
    fi
    export MAR_BGE_M3_IMAGE="$registry:$cpu_tag"
    selected_compose=("${compose[@]}")
    printf 'BGE-M3: starting on CPU with %s.\n' "$MAR_BGE_M3_IMAGE"
    "${selected_compose[@]}" up -d --wait --wait-timeout "$timeout" embeddings
fi

start_gpu_media() {
    local overlay=$1 vision_overlay=$2 description=$3
    local trial=("${selected_compose[@]}" -f "$overlay" -f deploy/compose/compose.vision.yaml -f "$vision_overlay")
    printf 'Whisper and Qwen3-VL: trying %s.\n' "$description"
    if "${trial[@]}" build media vision &&
        "${trial[@]}" up -d --no-build --wait --wait-timeout "$timeout" vision &&
        "${trial[@]}" up -d --no-build --wait --wait-timeout "$timeout" "${media_services[@]}"; then
        selected_compose=("${trial[@]}")
        return 0
    fi
    "${trial[@]}" stop vision
    printf 'Media processing did not start with %s.\n' "$description" >&2
    return 1
}

media_on_gpu=false
if [[ "$accelerator" != cpu ]]; then
    if [[ -n "$nvidia_device" ]] && start_gpu_media deploy/compose/compose.media.gpu.yaml deploy/compose/compose.vision.nvidia.yaml "NVIDIA $nvidia_device"; then
        media_on_gpu=true
    elif [[ -n "$amd_device" ]] && start_gpu_media deploy/compose/compose.media.amd.yaml deploy/compose/compose.vision.amd.yaml "AMD ROCm and Vulkan ($amd_target)"; then
        media_on_gpu=true
    fi
fi

if ! "$media_on_gpu"; then
    if [[ "$accelerator" == gpu ]]; then
        printf 'Could not start Whisper and Qwen3-VL on GPU.\n' >&2
        exit 1
    fi
    printf 'Whisper: starting on CPU.\n'
    "${selected_compose[@]}" build media
    "${selected_compose[@]}" up -d --no-build --wait --wait-timeout "$timeout" "${media_services[@]}"
fi

if [[ "$scope" == queries ]]; then
    # shellcheck source=deploy/scripts/start-query-models.sh
    source "$(dirname "${BASH_SOURCE[0]}")/start-query-models.sh"
    start_query_models
fi

if [[ "$scope" != models ]]; then
    "${selected_compose[@]}" up -d --wait --wait-timeout "$timeout"
fi

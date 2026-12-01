FROM ubuntu:26.04

RUN apt-get update -o Acquire::Retries=3 && apt-get install -y --no-install-recommends \
    ca-certificates curl libgomp1 libvulkan1 mesa-vulkan-drivers \
    && rm -rf /var/lib/apt/lists/*
RUN curl -fsSL --retry 3 https://github.com/ggml-org/llama.cpp/releases/download/b12864/llama-b12864-bin-ubuntu-vulkan-x64.tar.gz -o /tmp/llama.tar.gz \
    && echo '6a683ced94f085a81f85fbf323addf0a8bedef02fab8b965ed72db91a4a2e944  /tmp/llama.tar.gz' | sha256sum -c - \
    && mkdir /opt/llama /models \
    && tar -xzf /tmp/llama.tar.gz -C /opt/llama --strip-components=1 \
    && rm /tmp/llama.tar.gz \
    && useradd -u 10001 -m mar && chown mar /models
ENV LD_LIBRARY_PATH=/opt/llama
COPY start-vision.sh /usr/local/bin/start-vision
USER mar
EXPOSE 8000
ENTRYPOINT ["sh", "/usr/local/bin/start-vision"]

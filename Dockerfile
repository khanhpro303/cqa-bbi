# Stage 1: Build frontend
FROM node:20-alpine AS frontend-builder
WORKDIR /app/frontend
COPY frontend/package.json frontend/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm \
    npm ci
COPY frontend/ ./
RUN NODE_OPTIONS=--max-old-space-size=4096 npm run build

# Build the offline VietQR helper separately so its runtime dependencies are small.
FROM node:22-alpine AS vietqr-builder
WORKDIR /app/vietqr-node
COPY backend/cloudifyorders/vietqr-node/package.json backend/cloudifyorders/vietqr-node/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm \
    npm ci --omit=dev --ignore-scripts
COPY backend/cloudifyorders/vietqr-node/generate.mjs ./

# The browser runner connects only to rented browsers here, so the image needs no
# Chromium. browser-mcp-runner/Dockerfile builds the runner that has its own.
FROM node:22-alpine AS browser-runner-builder
WORKDIR /app/browser-mcp-runner
COPY browser-mcp-runner/package.json browser-mcp-runner/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm \
    npm ci --omit=dev --ignore-scripts
COPY browser-mcp-runner/server.mjs browser-mcp-runner/playwright.mjs browser-mcp-runner/remote-guard.cjs ./

# Build backend
FROM golang:1.25-alpine AS backend-builder
WORKDIR /app/backend
COPY backend/go.mod backend/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY backend/ ./
ARG VERSION=v1
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -ldflags="-s -w -X main.version=${VERSION}" -o /cqa-server . && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -o /catalog-image-sync ./cmd/catalog-image-sync && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -o /redis-copy ./cmd/redis-copy

# Speech recognition for speaking to the in-app chat (backend/voice): a small
# program around TinyASR and its Vietnamese model, on the CPU. The pinned commit
# is under Apache 2.0; crates.io still has a release under GPL. That repository
# holds the models of all languages, so only what is used here is fetched: git
# checks each file against the commit.
FROM rust:1.101-bookworm AS voice-builder
WORKDIR /src/tinyasr
# A copy of the repository serves as well: the commit says what is in it.
ARG TINYASR_REPOSITORY=https://github.com/dkaraush/tinyasr.git
ARG TINYASR_COMMIT=c2e03f26442ab2e4b9e14c3919a85eede2f86d84
RUN git init -q && \
    git remote add origin "$TINYASR_REPOSITORY" && \
    git sparse-checkout set --no-cone /Cargo.toml /LICENSE /src/ /models/vi.tzf.gz /models/silero_vad.onnx.gz && \
    for wait in 5 15 30 0; do \
      if git fetch -q --depth 1 --filter=blob:none origin "$TINYASR_COMMIT" && git checkout -q FETCH_HEAD; then break; fi; \
      sleep "$wait"; \
    done && \
    test "$(git rev-parse HEAD)" = "$TINYASR_COMMIT" && \
    mkdir -p /opt/voice && \
    gunzip -c models/vi.tzf.gz > /opt/voice/vi.tzf && \
    gunzip -c models/silero_vad.onnx.gz > /opt/voice/silero_vad.onnx && \
    cp LICENSE /opt/voice/LICENSE
COPY voice-recognizer/Cargo.toml voice-recognizer/Cargo.lock /src/voice-recognizer/
COPY voice-recognizer/src /src/voice-recognizer/src
COPY voice-recognizer/NOTICE /opt/voice/NOTICE
RUN cd /src/voice-recognizer && \
    cargo build --release --locked --offline && \
    install -m 0755 target/release/voice-recognizer /opt/voice/voice-recognizer && \
    chmod -R a+rX /opt/voice

# PyTorch CPU uses glibc. Keep the encoder in the app's network namespace so
# image bytes travel only to its numeric loopback endpoint.
FROM node:22-bookworm-slim AS catalog-encoder-runtime
RUN apt-get update && \
    apt-get install -y --no-install-recommends ca-certificates libgomp1 python3 python3-venv tini tzdata wget && \
    rm -rf /var/lib/apt/lists/*
ARG TARGETARCH
RUN --mount=type=cache,target=/root/.cache/pip \
    case "$TARGETARCH" in \
      amd64) wheel_arch=x86_64; wheel_sha=cee15855a32ad89a9bb27b8a9d6e07a859dcd2e11ed1b5561f3d6206e31a103b ;; \
      arm64) wheel_arch=aarch64; wheel_sha=97dc6b0a7cbad2109e615da3eac03df626c61e821e9486438b0248ba896178c6 ;; \
      *) echo "Unsupported catalog encoder architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac && \
    python3 -m venv /opt/catalog-encoder && \
    /opt/catalog-encoder/bin/pip install \
      "https://download-r2.pytorch.org/whl/cpu/torch-2.15.0%2Bcpu-cp311-cp311-manylinux_2_28_${wheel_arch}.whl#sha256=${wheel_sha}" \
      'transformers==5.25.1' 'pillow==13.0.0' 'safetensors==0.8.0'
WORKDIR /app
COPY scripts/catalog_image_encoder.py /app/catalog_image_encoder.py
RUN --mount=type=cache,target=/root/.cache/huggingface \
    HF_HUB_DISABLE_TELEMETRY=1 /opt/catalog-encoder/bin/python /app/catalog_image_encoder.py \
      --prepare-model /opt/catalog-image-model && \
    chmod -R a+rX /opt/catalog-image-model
ENV CATALOG_IMAGE_MODEL_DIR=/opt/catalog-image-model \
    HF_HUB_OFFLINE=1 \
    HF_HUB_DISABLE_TELEMETRY=1

FROM catalog-encoder-runtime
WORKDIR /app

# pdftotext, pdfinfo and pdftoppm read the PDF files given to personal
# assistants (package fileread); opusdec opens Telegram's voice messages
# (package voice).
RUN apt-get update && \
    apt-get install -y --no-install-recommends opus-tools poppler-utils && \
    rm -rf /var/lib/apt/lists/*

COPY --from=backend-builder /cqa-server /app/cqa-server
COPY --from=backend-builder /catalog-image-sync /app/catalog-image-sync
COPY --from=backend-builder /redis-copy /app/redis-copy
COPY --from=frontend-builder /app/frontend/dist /app/static
COPY --from=vietqr-builder /app/vietqr-node /app/vietqr-node
COPY --from=browser-runner-builder /app/browser-mcp-runner /app/browser-mcp-runner
COPY --from=voice-builder /opt/voice /opt/voice
COPY --chmod=0755 scripts/start_cqa_app.sh /app/start-cqa-app

RUN mkdir -p /var/lib/cqa/files && \
    install -d -o node -g node /var/lib/cqa-browser-mcp
# The server starts this runner itself when a company uses rented browsers.
ENV BROWSER_MCP_EMBEDDED_DIR=/app/browser-mcp-runner
# Emptied in .env, nobody is offered to speak (package voice).
ENV VOICE_DIR=/opt/voice

EXPOSE 8080

ENTRYPOINT ["/usr/bin/tini", "--", "/app/start-cqa-app"]

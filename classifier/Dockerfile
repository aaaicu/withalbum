# WithAlbum photo classifier (M122, optional): docker compose --profile ai.
#
# The model is downloaded once while building, from a pinned revision, and
# checked by SHA-256. The running container is on the "internal" network
# only (no route out) and never downloads anything.

# Versions: check https://osv.dev before changing them (Pillow decodes the
# images; 11.1.0 had many known holes, M129).
ARG PYTHON_IMAGE=python:3.13.18-slim-trixie

# Build stage: download the model and embed the label prompts.
FROM ${PYTHON_IMAGE} AS build
RUN pip install --no-cache-dir onnxruntime==1.32.0 numpy==2.5.5 tokenizers==0.23.3 \
 && apt-get update && apt-get install -y --no-install-recommends curl ca-certificates && rm -rf /var/lib/apt/lists/*
ARG MODEL_REPO=Xenova/siglip-base-patch16-224
ARG MODEL_REV=4649052661e53c7000355844105f8a1792088239
WORKDIR /model
RUN set -eu; base="https://huggingface.co/${MODEL_REPO}/resolve/${MODEL_REV}"; \
    curl -fsSL -o vision_model_quantized.onnx "$base/onnx/vision_model_quantized.onnx"; \
    curl -fsSL -o text_model_quantized.onnx "$base/onnx/text_model_quantized.onnx"; \
    curl -fsSL -o tokenizer.json "$base/tokenizer.json"; \
    printf '%s  %s\n' \
      ef14a954f3d57e1806666432bd9785004c1dc27100aa260eee0cb0f10a5de058 vision_model_quantized.onnx \
      ad0329b1f35acc66d8953ff2559ce358da8eb0a7011794cf951523d63a4dbce2 text_model_quantized.onnx \
      4a17c975210be5ab4c36b47d8dae4eefb866dbfb1e676e394aad85dc30a3ae08 tokenizer.json \
      | sha256sum -c -
COPY labels.json embed_labels.py /build/
RUN python /build/embed_labels.py /model /model /build/labels.json

# Run stage: the vision model and the label embeddings only.
FROM ${PYTHON_IMAGE}
RUN pip install --no-cache-dir onnxruntime==1.32.0 numpy==2.5.5 pillow==13.0.0 \
 && useradd --system --uid 10001 classifier
COPY --from=build /model/vision_model_quantized.onnx /model/labels.npy /model/tags.json /model/
COPY classifier.py /app/
USER 10001
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
EXPOSE 8790
CMD ["python", "/app/classifier.py"]

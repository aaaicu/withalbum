# WithAlbum photo classifier (M122, M139, optional): docker compose --profile ai.
#
# The model is downloaded once while building, from a pinned revision, and
# checked by SHA-256. The running container is on the "internal" network
# only (no route out) and never downloads anything.

# Versions: check https://osv.dev before changing them (Pillow decodes the
# images; 11.1.0 had many known holes, M129).
ARG PYTHON_IMAGE=python:3.13.18-slim-trixie

# Build stage: download the model. Not the int8 file of the same
# repository: quantizing moves this model's embeddings far away (median
# cosine 0.79), and the minimums in labels.json no longer fit.
FROM ${PYTHON_IMAGE} AS build
RUN apt-get update && apt-get install -y --no-install-recommends curl ca-certificates && rm -rf /var/lib/apt/lists/*
ARG MODEL_REPO=onnx-community/siglip2-base-patch16-224-ONNX
ARG MODEL_REV=dedd1e35000301332db9d8d769b3c0f9d5af72ad
WORKDIR /model
RUN set -eu; \
    curl -fsSL --retry 3 -o vision_model.onnx "https://huggingface.co/${MODEL_REPO}/resolve/${MODEL_REV}/onnx/vision_model.onnx"; \
    echo "c0573e3f4140c3a7c4e9cc5912bd6b26a033b46a6a8e8af26cbea262b163bcad  vision_model.onnx" | sha256sum -c -

# Run stage: the vision model and the embedded sentences of the labels.
FROM ${PYTHON_IMAGE}
RUN pip install --no-cache-dir onnxruntime==1.32.0 numpy==2.5.5 pillow==13.0.0 \
 && useradd --system --uid 10001 classifier
COPY --from=build /model/vision_model.onnx /model/
COPY labels.json labels.npy /model/
COPY classifier.py /app/
USER 10001
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
EXPOSE 8790
CMD ["python", "/app/classifier.py"]

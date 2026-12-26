"""WithAlbum photo classifier (M122, M139).

A small HTTP service on the Docker "internal" network only (no route out).
The WithAlbum server POSTs the bytes of a photo's standard preview (a JPEG,
at most 2048 px) to /v1/classify and gets tags back. It never sees
originals, accounts or albums, keeps nothing and writes nothing.

SigLIP 2 (google/siglip2-base-patch16-224, Apache-2.0): each label has a few
English sentences ("this is a photo of a dog."). The picture is scored
against every sentence on its own (the model's sigmoid logit), and a label
is given only when its best sentence reaches the label's own minimum
(labels.json). Most photos of an album match nothing and get no tag. Until
M139 the closest of 44 labels was always given, and four in ten were wrong.
"""
import io
import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
from PIL import Image

MODEL_DIR = os.environ.get("CLASSIFIER_MODEL_DIR", "/model")
# The server analyzes every photo again when this name changes: change it
# with the model, the labels, their sentences or their minimums.
MODEL_NAME = "siglip2-base-p16-224-v1"
# The model's own scale and bias (logit_scale is stored as its logarithm).
LOGIT_SCALE, LOGIT_BIAS = 4.724453449249268, -16.771724700927734
SIDE = 224
MAX_TAGS = 6
MAX_BODY = 20 << 20  # bytes of one preview
# Labels that are mistaken for each other: only the clearer one is given.
EITHER = [("dog", "cat")]
Image.MAX_IMAGE_PIXELS = 40_000_000  # previews are at most 2048 px a side


class Labels:
    """The labels, their minimums and the embeddings of their sentences."""

    def __init__(self, labels: dict, embeddings: np.ndarray):
        self.tags = list(labels)
        self.minimum = np.array([labels[t]["min"] for t in self.tags], dtype=np.float32)
        self.owner = np.array([i for i, t in enumerate(self.tags) for _ in labels[t]["prompts"]])
        if len(self.owner) != len(embeddings):
            raise ValueError(f"{len(embeddings)} embeddings for {len(self.owner)} sentences: run embed_labels.py")
        self.embeddings = embeddings

    @classmethod
    def load(cls, folder: str) -> "Labels":
        with open(f"{folder}/labels.json", encoding="utf-8") as f:
            return cls(json.load(f), np.load(f"{folder}/labels.npy"))

    def scores(self, embedding: np.ndarray) -> np.ndarray:
        """How far each label is above its minimum (logits)."""
        z = self.embeddings @ embedding * np.exp(LOGIT_SCALE) + LOGIT_BIAS
        best = np.full(len(self.tags), -np.inf, dtype=np.float32)
        np.maximum.at(best, self.owner, z)
        return best - self.minimum

    def decide(self, scores: np.ndarray) -> list[dict]:
        """The tags for the scores of one photo, the clearest first."""
        given = {t: float(s) for t, s in zip(self.tags, scores) if s >= 0}
        for a, b in EITHER:
            if a in given and b in given:
                del given[min(a, b, key=given.get)]
        order = sorted(given, key=lambda t: -given[t])[:MAX_TAGS]
        return [{"tag": t, "confidence": round(float(1 / (1 + np.exp(-given[t]))), 4)} for t in order]


def prepare(data: bytes) -> np.ndarray:
    # The server only ever sends JPEGs it made: no other decoder is reachable.
    im = Image.open(io.BytesIO(data), formats=["JPEG"])
    im.draft("RGB", (2 * SIDE, 2 * SIDE))  # JPEG: decode at a reduced size
    im = im.convert("RGB").resize((SIDE, SIDE), Image.BILINEAR)
    a = np.asarray(im, dtype=np.float32) / 255.0
    return ((a - 0.5) / 0.5).transpose(2, 0, 1)[None]


class Model:
    def __init__(self, model_dir: str):
        import onnxruntime as ort  # not needed by the unit tests

        opts = ort.SessionOptions()
        opts.intra_op_num_threads = int(os.environ.get("CLASSIFIER_THREADS", "2"))
        self.vision = ort.InferenceSession(f"{model_dir}/vision_model.onnx", opts, providers=["CPUExecutionProvider"])
        self.labels = Labels.load(model_dir)

    def classify(self, data: bytes) -> list[dict]:
        emb = self.vision.run(["pooler_output"], {"pixel_values": prepare(data)})[0][0]
        emb /= np.linalg.norm(emb)
        return self.labels.decide(self.labels.scores(emb))


class Handler(BaseHTTPRequestHandler):
    model: Model

    def _reply(self, status: int, body: dict) -> None:
        raw = json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self) -> None:  # noqa: N802
        if self.path == "/healthz":
            self._reply(200, {"model": MODEL_NAME, "tags": self.model.labels.tags})
        else:
            self._reply(404, {"error": "not_found"})

    def do_POST(self) -> None:  # noqa: N802
        if self.path != "/v1/classify":
            self._reply(404, {"error": "not_found"})
            return
        n = int(self.headers.get("Content-Length") or 0)
        if n <= 0 or n > MAX_BODY:
            self._reply(413 if n > MAX_BODY else 400, {"error": "bad_size"})
            return
        data = self.rfile.read(n)
        try:
            tags = self.model.classify(data)
        except Exception:  # an unreadable image: the server marks it failed
            self._reply(422, {"error": "unreadable_image"})
            return
        self._reply(200, {"model": MODEL_NAME, "tags": tags})

    def log_message(self, fmt: str, *args) -> None:  # no request log (nothing personal kept)
        pass


def main() -> None:
    Handler.model = Model(MODEL_DIR)
    addr = ("0.0.0.0", int(os.environ.get("CLASSIFIER_PORT", "8790")))
    print(f"classifier {MODEL_NAME}: {len(Handler.model.labels.tags)} labels on {addr[0]}:{addr[1]}", flush=True)
    ThreadingHTTPServer(addr, Handler).serve_forever()


if __name__ == "__main__":
    main()

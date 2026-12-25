"""WithAlbum photo classifier (M122).

A small HTTP service on the Docker "internal" network only (no route out).
The WithAlbum server POSTs the bytes of a photo's standard preview (a JPEG,
at most 2048 px) to /v1/classify and gets tags back. It never sees
originals, accounts or albums, keeps nothing and writes nothing.

Zero-shot SigLIP (google/siglip-base-patch16-224, Apache-2.0; ONNX int8
conversion by Xenova): the image embedding is compared with the text
embedding of each label prompt ("a photo of ..."); a softmax over the
labels (scale 100) gives each a share, and up to MAX_TAGS labels with a
share of at least MIN_SHARE are returned.
"""
import io
import json
import os
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
import onnxruntime as ort
from PIL import Image

MODEL_DIR = os.environ.get("CLASSIFIER_MODEL_DIR", "/model")
MODEL_NAME = os.environ.get("CLASSIFIER_MODEL_NAME", "siglip-base-p16-224-int8")
MIN_SHARE = 0.25
MAX_TAGS = 2
MAX_BODY = 20 << 20  # bytes of one preview
Image.MAX_IMAGE_PIXELS = 40_000_000  # previews are at most 2048 px a side


def decide(shares: np.ndarray, tags: list[str]) -> list[dict]:
    """The tags to return for the label shares of one image."""
    order = np.argsort(-shares)[:MAX_TAGS]
    return [{"tag": tags[i], "confidence": round(float(shares[i]), 4)} for i in order if shares[i] >= MIN_SHARE]


def shares_of(sim: np.ndarray) -> np.ndarray:
    z = sim * 100.0
    z -= z.max()
    e = np.exp(z)
    return e / e.sum()


def prepare(data: bytes) -> np.ndarray:
    # The server only ever sends JPEGs it made: no other decoder is reachable.
    im = Image.open(io.BytesIO(data), formats=["JPEG"])
    im.draft("RGB", (448, 448))  # JPEG: decode at a reduced size
    im = im.convert("RGB").resize((224, 224), Image.BICUBIC)
    a = np.asarray(im, dtype=np.float32) / 255.0
    a = (a - 0.5) / 0.5
    return a.transpose(2, 0, 1)[None]


class Model:
    def __init__(self, model_dir: str):
        opts = ort.SessionOptions()
        opts.intra_op_num_threads = int(os.environ.get("CLASSIFIER_THREADS", "2"))
        self.vision = ort.InferenceSession(f"{model_dir}/vision_model_quantized.onnx", opts, providers=["CPUExecutionProvider"])
        self.labels = np.load(f"{model_dir}/labels.npy")
        self.tags = json.load(open(f"{model_dir}/tags.json"))

    def classify(self, data: bytes) -> list[dict]:
        emb = self.vision.run(["pooler_output"], {"pixel_values": prepare(data)})[0][0]
        emb /= np.linalg.norm(emb)
        return decide(shares_of(self.labels @ emb), self.tags)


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
            self._reply(200, {"model": MODEL_NAME, "tags": self.model.tags})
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
    print(f"classifier {MODEL_NAME}: {len(Handler.model.tags)} labels on {addr[0]}:{addr[1]}", flush=True)
    ThreadingHTTPServer(addr, Handler).serve_forever()


if __name__ == "__main__":
    main()

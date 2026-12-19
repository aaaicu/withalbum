"""Build step: turn labels.json into normalized SigLIP text embeddings.

Run once while building the image (the text model is not shipped in the
final image). Writes labels.npy (float32, one row per tag) and tags.json
(the tag order).
"""
import json
import sys

import numpy as np
import onnxruntime as ort
from tokenizers import Tokenizer

MODEL_DIR, OUT_DIR, LABELS = sys.argv[1], sys.argv[2], sys.argv[3]
labels = json.load(open(LABELS, encoding="utf-8"))
tags = list(labels)
tok = Tokenizer.from_file(f"{MODEL_DIR}/tokenizer.json")
pad = tok.token_to_id("</s>")


def encode(text: str) -> list[int]:
    ids = tok.encode(text).ids[:64]  # SigLIP: padded to 64 tokens
    return ids + [pad] * (64 - len(ids))


ids = np.array([encode(f"a photo of {labels[t]}.") for t in tags], dtype=np.int64)
text = ort.InferenceSession(f"{MODEL_DIR}/text_model_quantized.onnx", providers=["CPUExecutionProvider"])
emb = text.run(["pooler_output"], {"input_ids": ids})[0]
emb /= np.linalg.norm(emb, axis=1, keepdims=True)
np.save(f"{OUT_DIR}/labels.npy", emb.astype(np.float32))
json.dump(tags, open(f"{OUT_DIR}/tags.json", "w"))
print(f"embedded {len(tags)} labels")

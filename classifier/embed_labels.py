"""Development step: turn the sentences of labels.json into labels.npy.

Run it after changing a sentence; the result (some 230 KB) is part of the
repository, so building the image does not need the text model (565 MB):

  python embed_labels.py DIR      # with text_model_fp16.onnx and
                                  # tokenizer.json of MODEL_REPO (Dockerfile)

A label's minimum belongs to its sentences: measure it again on photos
(README.md, "Choosing the minimums"), and change MODEL_NAME in
classifier.py.
"""
import json
import os
import sys

import numpy as np
import onnxruntime as ort
from tokenizers import Tokenizer

HERE = os.path.dirname(os.path.abspath(__file__))
MODEL_DIR = sys.argv[1]
with open(f"{HERE}/labels.json", encoding="utf-8") as f:
    labels = json.load(f)
sentences = [f"this is a photo of {p}." for label in labels.values() for p in label["prompts"]]
tok = Tokenizer.from_file(f"{MODEL_DIR}/tokenizer.json")
ids = np.array([(tok.encode(s.lower()).ids[:64] + [0] * 64)[:64] for s in sentences], dtype=np.int64)  # padded to 64
text = ort.InferenceSession(f"{MODEL_DIR}/text_model_fp16.onnx", providers=["CPUExecutionProvider"])
emb = text.run(["pooler_output"], {"input_ids": ids})[0].astype(np.float32)
emb /= np.linalg.norm(emb, axis=1, keepdims=True)
np.save(f"{HERE}/labels.npy", emb)
print(f"embedded {len(sentences)} sentences of {len(labels)} labels")

# Photo classifier (optional, M122, M139)

Automatic classification for the app's "분류별로 보기". A separate
container on the Docker "internal" network (no route out); the server
sends it the standard preview of a photo (JPEG, at most 2048 px) and gets
tags back, for most photos none. It sees no originals, accounts or albums
and keeps nothing. Turn it on with `docker compose --profile ai up -d`
(docs/DOCKER.md, "AI 자동분류").

Which photos are analyzed: only those uploaded by an account that turned
automatic classification on, or that sit in an album whose owner allows
the analysis of other members' photos while one of its readers uses it.

## Model

- Weights: [google/siglip2-base-patch16-224](https://huggingface.co/google/siglip2-base-patch16-224), Apache License 2.0.
- ONNX conversion: [onnx-community/siglip2-base-patch16-224-ONNX](https://huggingface.co/onnx-community/siglip2-base-patch16-224-ONNX), revision `dedd1e35000301332db9d8d769b3c0f9d5af72ad`, `onnx/vision_model.onnx` (372 MB), checked by SHA-256 in the Dockerfile. Not the int8 file: quantizing moves this model's embeddings far away (median cosine 0.79 on 1,500 photos).
- `labels.json`: 35 labels, each with a few sentences ("this is a photo of a dog.") and its own minimum. A label is given when the model's score for its best sentence reaches the minimum; a photo that reaches none gets no tag. `labels.npy` holds the embedded sentences (`embed_labels.py`), so building needs no text model.
- About 0.3 s a photo with 2 threads and 430 MB of memory on an Apple Silicon Mac, without Docker.

## Choosing the minimums

Measured on 2026-12-27 with 15,500 photos of 20 public camera rolls
(camroll-yfcc20, from YFCC100M; not part of this repository): for each
label the photos were looked at in the order of their score, the minimum
set where wrong ones begin, and then up to 40 photos drawn at random from
all that got the label were counted by eye.

| | classifier until alpha.41 | this one |
|---|---|---|
| given labels that are right | some 60% (311 of 520) | 94% (1,156 of 1,224) |
| photos with at least one label | 90% | 18% |

Weakest: boat, bicycle, cat, swimming (85 to 90%; the minimums of the
first three were raised after the count). Labels that could not be told
apart well enough were left out: playground, selfie, drinks, books,
screens, fish. Not measured on photos from Korea or on children's ages.

Changing a label or a sentence: run `embed_labels.py`, measure its minimum
again, and change `MODEL_NAME` in `classifier.py`; the server then
analyzes every photo again.

## Packages in the image

Python 3.13 (PSF License), onnxruntime (MIT), NumPy (BSD-3-Clause),
Pillow (MIT-CMU). Only Pillow's JPEG decoder is used.

## Tests

`python -m unittest test_classifier` (labels and decision rule; needs
NumPy and Pillow, no model).

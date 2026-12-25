# Photo classifier (optional, M122)

Automatic classification for WithAlbum's "자동분류" view. A separate
container on the Docker "internal" network (no route out); the server
sends it the standard preview of a photo (JPEG, at most 2048 px) and gets
up to two tags back. It sees no originals, accounts or albums and keeps
nothing. Turn it on with `docker compose --profile ai up -d`
(docs/DOCKER.md, "AI 자동분류").

Which photos are analyzed: only those uploaded by an account that turned
automatic classification on, or that sit in an album whose owner allows
the analysis of other members' photos while one of its readers uses it.

## Model

- Weights: [google/siglip-base-patch16-224](https://huggingface.co/google/siglip-base-patch16-224), Apache License 2.0.
- ONNX int8 conversion: [Xenova/siglip-base-patch16-224](https://huggingface.co/Xenova/siglip-base-patch16-224), revision `4649052661e53c7000355844105f8a1792088239`, files checked by SHA-256 in the Dockerfile.
- Zero-shot over the labels in `labels.json` ("a photo of ..."): a softmax over the labels (scale 100), up to 2 tags with a share of at least 0.25.
- Checked on 32 public Unsplash photos (Lorem Picsum): about 76 ms per photo on an Apple Silicon Mac (CPU, int8); the first label matched the photo for most of them. Not a benchmark.

## Packages in the image

Python 3.13 (PSF License), onnxruntime (MIT), NumPy (BSD-3-Clause),
Pillow (MIT-CMU), tokenizers (Apache-2.0, build stage only). Only Pillow's
JPEG decoder is used.

## Tests

`python -m unittest test_classifier` (decision rule; no model needed).

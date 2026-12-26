"""Unit tests of the labels and the decision rule (no model needed):
python -m unittest."""
import os
import re
import unittest

import numpy as np

from classifier import EITHER, LOGIT_BIAS, LOGIT_SCALE, MAX_TAGS, Labels

HERE = os.path.dirname(os.path.abspath(__file__))


def tags(decided):
    return [d["tag"] for d in decided]


class ShippedLabelsTest(unittest.TestCase):
    def setUp(self):
        self.labels = Labels.load(HERE)

    def test_files_belong_together(self):
        # labels.npy is made from labels.json (embed_labels.py).
        self.assertEqual(self.labels.embeddings.shape, (len(self.labels.owner), 768))
        self.assertTrue(np.allclose(np.linalg.norm(self.labels.embeddings, axis=1), 1, atol=1e-4))
        for tag in self.labels.tags:
            self.assertRegex(tag, re.compile(r"^[a-z][a-z0-9_]{0,31}$"))  # what the server takes
        for pair in EITHER:
            self.assertLessEqual(set(pair), set(self.labels.tags))

    def test_a_photo_like_nothing_gets_no_tag(self):
        rng = np.random.default_rng(1)
        for _ in range(50):
            v = rng.normal(size=768)
            self.assertEqual(self.labels.decide(self.labels.scores((v / np.linalg.norm(v)).astype(np.float32))), [])


class DecideTest(unittest.TestCase):
    def setUp(self):
        # Two sentences for "dog", one for the others, all at right angles.
        self.labels = Labels(
            {"dog": {"prompts": ["a", "b"], "min": -4.0}, "cat": {"prompts": ["c"], "min": -5.0}, "sea": {"prompts": ["d"], "min": -3.0}},
            np.eye(4, dtype=np.float32),
        )

    def photo(self, **logits):
        """The embedding that gets these logits."""
        at = {"dog": 1, "cat": 2, "sea": 3}
        v = np.zeros(4, dtype=np.float32)
        for tag, z in logits.items():
            v[at[tag]] = (z - LOGIT_BIAS) / np.exp(LOGIT_SCALE)
        return v

    def decide(self, **logits):
        return self.labels.decide(self.labels.scores(self.photo(**logits)))

    def test_each_label_has_its_own_minimum(self):
        self.assertEqual(tags(self.decide(sea=-2.9)), ["sea"])
        self.assertEqual(tags(self.decide(sea=-3.1)), [])
        self.assertEqual(tags(self.decide(cat=-4.9)), ["cat"])

    def test_the_best_sentence_counts(self):
        self.assertEqual(tags(self.decide(dog=-3.5)), ["dog"])  # only its second sentence fits

    def test_several_labels_clearest_first(self):
        got = self.decide(sea=0.0, dog=-3.0)
        self.assertEqual(tags(got), ["sea", "dog"])
        self.assertGreater(got[0]["confidence"], got[1]["confidence"])
        self.assertTrue(all(0.5 <= d["confidence"] <= 1 for d in got))

    def test_dog_or_cat(self):
        self.assertEqual(tags(self.decide(dog=-3.9, cat=-2.0)), ["cat"])
        self.assertEqual(tags(self.decide(dog=-1.0, cat=-4.5, sea=-2.0)), ["dog", "sea"])

    def test_at_most(self):
        n = MAX_TAGS + 3
        labels = Labels({f"t{i}": {"prompts": ["x"], "min": -5.0} for i in range(n)}, np.eye(n, dtype=np.float32))
        self.assertEqual(len(labels.decide(np.arange(n, dtype=np.float32))), MAX_TAGS)

    def test_embeddings_missing(self):
        with self.assertRaises(ValueError):
            Labels({"a": {"prompts": ["x", "y"], "min": 0}}, np.eye(1, dtype=np.float32))


if __name__ == "__main__":
    unittest.main()

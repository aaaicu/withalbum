"""Unit tests of the decision rule (no model needed): python -m unittest."""
import unittest

import numpy as np

from classifier import decide, shares_of


class DecideTest(unittest.TestCase):
    def test_top_tags_above_share(self):
        tags = ["food", "sea", "dog"]
        self.assertEqual([t["tag"] for t in decide(np.array([0.6, 0.3, 0.1]), tags)], ["food", "sea"])
        self.assertEqual([t["tag"] for t in decide(np.array([0.4, 0.2, 0.4]), tags)], ["food", "dog"])
        self.assertEqual(decide(np.array([0.2, 0.2, 0.2]), tags), [])

    def test_shares_sum_to_one(self):
        s = shares_of(np.array([0.1, 0.12, 0.05]))
        self.assertAlmostEqual(float(s.sum()), 1.0, places=6)
        self.assertEqual(int(np.argmax(s)), 1)


if __name__ == "__main__":
    unittest.main()

"""Unit tests of the example project's price calculation."""

import unittest

from project1 import total


class TotalTest(unittest.TestCase):
    """Checks total() with and without a discount."""

    def test_without_discount(self) -> None:
        self.assertEqual(total([1.25, 2.75]), 4.0)

    def test_with_discount(self) -> None:
        self.assertEqual(total([10.0, 10.0], discount=0.25), 15.0)

    def test_rejects_invalid_discount(self) -> None:
        with self.assertRaises(ValueError):
            total([1.0], discount=1.5)


if __name__ == "__main__":
    unittest.main()

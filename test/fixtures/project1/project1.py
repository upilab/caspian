"""Price calculation of the example project used by Caspian's tests."""


def total(prices: list[float], discount: float = 0.0) -> float:
    """Return the sum of prices after a discount between 0 and 1, rounded to cents."""
    if not 0.0 <= discount <= 1.0:
        raise ValueError(f"discount must be between 0 and 1, got {discount}")
    return round(sum(prices) * (1.0 - discount), 2)


if __name__ == "__main__":
    print(total([9.99, 5.01], discount=0.1))

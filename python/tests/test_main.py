from chatradar.__main__ import main


def test_placeholder_runs() -> None:
    assert "works" in main()

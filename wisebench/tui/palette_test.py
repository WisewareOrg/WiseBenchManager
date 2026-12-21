"""`palette`: every text the view draws is shown as text, its controls cleaned."""

import unicodedata

import pytest

from wisebench.tui import palette


@pytest.mark.parametrize(
    ("raw", "shown"),
    [
        ("\x1b]0;t\x07", "^[]0;t^G"),
        ("a\tb", "a       b"),
        ("café 日本 ✓ 🎉 [bold]x[/]\xa0", "café 日本 ✓ 🎉 [bold]x[/]\xa0"),
    ],
    ids=["C0", "a tab", "legal text"],
)
def test_a_control_is_shown_as_text_and_the_rest_is_unchanged(raw, shown):
    assert palette.clean(raw) == shown, "controls become text, legal text is kept"
    assert palette.styled(raw).plain == shown, "every text drawn is cleaned"


def test_no_character_that_a_terminal_acts_on_survives():
    every = "".join(map(chr, range(0x3000)))

    left = {c for c in palette.clean(every) if unicodedata.category(c) in ("Cc", "Zl", "Zp")}

    assert left == set(), "controls and line separators are all shown as text"

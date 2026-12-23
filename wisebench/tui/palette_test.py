"""`palette`: every text the view draws is shown as text, its controls cleaned."""

import unicodedata

import pytest

from wisebench.tui import palette


class TestCleaning:
    """README "Running it", the watch view: a control character in anything read is text."""

    @pytest.mark.parametrize(
        ("raw", "shown"),
        [
            ("\x1b]0;t\x07", "^[]0;t^G"),
            ("a\tb", "a       b"),
            ("café 日本 ✓ 🎉 [bold]x[/]\xa0", "café 日本 ✓ 🎉 [bold]x[/]\xa0"),
        ],
        ids=["C0", "a tab", "legal text"],
    )
    def test_a_control_is_shown_as_text_and_the_rest_is_unchanged(self, raw: str, shown: str) -> None:
        """A control is shown as text and the rest is unchanged.

        Args:
            raw: The text as read.
            shown: The text as shown.
        """
        cleaned = palette.clean(raw)
        drawn = palette.styled(raw).plain

        assert cleaned == shown, f"{raw!r} is cleaned to {shown!r}, not {cleaned!r}"
        assert drawn == shown, f"{raw!r} is drawn as {shown!r}, not {drawn!r}"

    def test_no_character_that_a_terminal_acts_on_survives(self) -> None:
        """No character that a terminal acts on survives."""
        every = "".join(map(chr, range(0x3000)))

        left = {c for c in palette.clean(every) if unicodedata.category(c) in ("Cc", "Zl", "Zp")}

        assert left == set(), f"controls and line separators are all shown as text: {left!r}"

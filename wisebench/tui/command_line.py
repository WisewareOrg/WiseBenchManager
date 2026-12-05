"""The line a command, a search or an answer is typed on."""

from collections.abc import Iterator
from typing import Any

from textual.containers import Horizontal
from textual.widget import Widget
from textual.widgets import Input, Static


class CommandLine(Horizontal):
    """The line a command, a search or an answer is typed on, and the hint beside it.

    Attributes:
        target: The waiting job selected when it was opened, which `:remove` means.
        asked: It was opened with a question, so what is typed answers that.
    """

    target: dict[str, Any] | None
    asked: bool

    def __init__(self, **kwargs: Any) -> None:
        """A closed line.

        Args:
            **kwargs: For `Horizontal`.
        """
        super().__init__(**kwargs)
        self.target = None
        self.asked = False

    def compose(self) -> Iterator[Widget]:
        """Lay out the input and its hint.

        Yields:
            Widget: The widgets.
        """
        yield Input(id="command", compact=True, select_on_focus=False)
        yield Static("Enter queue it  Esc cancel", id="runhint")

    def open(self, text: str, target: dict[str, Any] | None = None, question: str = "") -> None:
        """Show the line holding `text`, and give it the focus.

        Args:
            text: What it starts with.
            target: The waiting job selected, which `:remove` means.
            question: What it asks, shown where the text would be; blank for a plain line.
        """
        self.target, self.asked = target, bool(question)
        self.display = True
        command = self.query_one(Input)
        command.placeholder = question
        command.value, command.cursor_position = text, len(text)
        self.screen.set_focus(command)

    def on_input_changed(self, event: Input.Changed) -> None:
        """Hint at what Enter does while a `:run` is typed.

        Args:
            event: The change.
        """
        self.query_one("#runhint").display = event.value.startswith(":run ")

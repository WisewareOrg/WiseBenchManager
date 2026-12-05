"""The Queue tab: what waits, and what the `:run` being typed would queue."""

from collections.abc import Iterator
from typing import Any

from textual.containers import Vertical
from textual.reactive import var
from textual.widget import Widget
from textual.widgets import Static

from wisebench.tui import rules, view
from wisebench.tui.rows import Rows


class QueueView(Vertical):
    """The Queue tab: what waits, and what the `:run` being typed would queue.

    Attributes:
        seen: The read; bound to `Watch.seen`.
        entries: `BenchIO.jobs()`; bound to `Watch.entries`.
        previewed: The ref typed and what previewing it came to; bound to
            `Watch.previewed`.
        watch_entries: Textual's watcher of `entries`, the same as `watch_seen`.
        watch_previewed: Textual's watcher of `previewed`, the same as `watch_seen`.
    """

    seen = var(rules.NOTHING, init=False)
    entries: var[list[dict[str, str]]] = var(list, init=False)
    previewed: var[tuple[str, dict[str, Any] | Exception] | None] = var(None, init=False)

    def compose(self) -> Iterator[Widget]:
        """Lay out the queue and the box that previews a run.

        Yields:
            Widget: The widgets.
        """
        yield Rows("", "source", "what", "sha", "added", "", id="queue-rows")
        yield Static(id="preview")

    def watch_seen(self) -> None:
        """Show the queue, and the preview while there is one."""
        waiting = rules.queue(self.seen, self.entries)
        self.query_one(Rows).rows_shown = view.queue_rows(waiting)
        box = self.query_one("#preview", Static)
        previewed = self.previewed
        box.display = previewed is not None
        if previewed is not None:
            box.update(view.preview(*previewed, waiting))

    watch_entries = watch_previewed = watch_seen

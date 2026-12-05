"""The History tab: every record on disk."""

from collections.abc import Iterator

from textual.containers import Vertical
from textual.reactive import var
from textual.widget import Widget
from textual.widgets import Static

from wisebench.tui import rules, view
from wisebench.tui.rows import Rows


class HistoryView(Vertical):
    """The History tab: every record on disk.

    Attributes:
        seen: The read; bound to `Watch.seen`.
        tab: The view showing; bound to `Watch.tab`.
        watch_tab: Textual's watcher of `tab`, the same as `watch_seen`.
    """

    seen = var(rules.NOTHING, init=False)
    tab = var("", init=False)

    def compose(self) -> Iterator[Widget]:
        """Lay out the table and the count.

        Yields:
            Widget: The widgets.
        """
        yield Rows("record", "what", "sha", "result", "took", "", id="history-rows")
        yield Static(id="count")

    def watch_seen(self) -> None:
        """Fill the table while it shows, and when a record comes or goes."""
        rows = self.query_one(Rows)
        if self.tab == self.id or len(self.seen.runs) != len(rows.rows_shown):
            rows.rows_shown = view.history_rows(self.seen)
            self.query_one("#count", Static).update(view.count(self.seen))

    watch_tab = watch_seen

"""`Rows`: the table Run, Queue and History draw their rows in."""

from textual.binding import Binding
from textual.coordinate import Coordinate
from textual.reactive import var
from textual.widgets import DataTable


class Rows(DataTable):
    """A table whose rows are data; the cursor stays on its row, and filling it is not a move.

    See ADR 0006 rev 1.

    Attributes:
        BINDINGS: The keys that scroll to the top and the bottom.
        rows_shown: The rows drawn, each as (key, cells); filling it updates the table.
    """

    BINDINGS = [Binding("home", "scroll_top", "top"), Binding("end", "scroll_bottom", "bottom")]
    rows_shown = var(list, init=False)

    def __init__(self, *columns: str, id: str | None = None) -> None:
        """An empty table.

        Args:
            *columns: The column headings.
            id: The table's id.
        """
        super().__init__(
            cursor_type="row",
            cell_padding=0,
            cursor_foreground_priority="renderable",
            cursor_background_priority="css",
            id=id,
        )
        self.add_columns(*columns)

    @property
    def key(self) -> str | None:
        """Str | None: The selected row's key."""
        return self.rows_shown[self.cursor_row][0] if self.rows_shown else None

    def watch_rows_shown(self, old: list[tuple], new: list[tuple]) -> None:
        """Update the cells that changed, or fill the table when its rows did.

        Args:
            old: The rows before, as (key, cells).
            new: The rows.

        Returns:
            None.
        """
        if [key for key, _ in old] == [key for key, _ in new]:
            for i, ((_, before), (_, cells)) in enumerate(zip(old, new, strict=True)):
                for j, cell in enumerate(cells):
                    if (before[j].plain, before[j].style) != (cell.plain, cell.style):
                        self.update_cell_at(Coordinate(i, j), cell, update_width=True)
            return
        key = old[self.cursor_row][0] if old else None
        with self.prevent(DataTable.RowHighlighted):
            self.clear()
            for row_key, cells in new:
                self.add_row(*cells, key=row_key)
            at = next((i for i, (row_key, _) in enumerate(new) if row_key == key), 0)
            self.move_cursor(row=at, animate=False)

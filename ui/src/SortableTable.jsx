import React, { useMemo, useState, useId } from "react";

const collator = new Intl.Collator("tr", { numeric: true, sensitivity: "base" });

export default function SortableTable({
  title,
  columns,
  rows,
  initialSortKey = null,
  initialDirection = "descending",
  searchPlaceholder = "",
  searchValue = (row) => String(row),
  emptyText = "Kayıt bulunamadı.",
  rowKey,
  toolbarExtra = null,
}) {
  const [sortKey, setSortKey] = useState(initialSortKey);
  const [direction, setDirection] = useState(initialDirection);
  const [filter, setFilter] = useState("");
  const [announcement, setAnnouncement] = useState("");
  const captionId = useId();

  const filtered = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return rows;
    return rows.filter((r) => searchValue(r).toLowerCase().includes(q));
  }, [rows, filter, searchValue]);

  const sorted = useMemo(() => {
    if (!sortKey) return filtered;
    const col = columns.find((c) => c.key === sortKey);
    if (!col) return filtered;
    const factor = direction === "ascending" ? 1 : -1;
    return [...filtered].sort((a, b) => {
      const va = col.sortValue(a);
      const vb = col.sortValue(b);
      if (col.type === "number") {
        const na = Number.isFinite(va) ? va : -Infinity;
        const nb = Number.isFinite(vb) ? vb : -Infinity;
        return factor * (na - nb);
      }
      return factor * collator.compare(String(va ?? ""), String(vb ?? ""));
    });
  }, [filtered, sortKey, direction, columns]);

  function toggleSort(col) {
    const nextDir =
      sortKey === col.key
        ? direction === "ascending"
          ? "descending"
          : "ascending"
        : col.defaultDirection || "ascending";
    setSortKey(col.key);
    setDirection(nextDir);
    setAnnouncement(
      `${col.label} sütununa göre ${nextDir === "ascending" ? "artan" : "azalan"} sıralandı, ${sorted.length} satır.`,
    );
  }

  return (
    <div className="table-block">
      {(searchPlaceholder || toolbarExtra) && (
        <div className="table-toolbar">
          {searchPlaceholder ? (
            <label className="inline-search">
              <span>Filtrele</span>
              <input
                type="search"
                value={filter}
                placeholder={searchPlaceholder}
                onChange={(e) => setFilter(e.target.value)}
              />
            </label>
          ) : (
            <span />
          )}
          <div className="toolbar-right">
            {toolbarExtra}
            <small>
              {sorted.length} / {rows.length} kayıt
            </small>
          </div>
        </div>
      )}
      <div className="sr-only" role="status" aria-live="polite">
        {announcement}
      </div>
      <div
        tabIndex={0}
        role="region"
        aria-labelledby={title ? captionId : undefined}
        aria-label={title ? undefined : "Veri tablosu"}
        className="table-wrapper scroll"
      >
        <table>
          {title && (
            <caption id={captionId} className="sr-only">
              {title}
            </caption>
          )}
          <thead>
            <tr>
              {columns.map((col) => {
                const isSorted = sortKey === col.key;
                return (
                  <th
                    key={col.key}
                    scope="col"
                    aria-sort={isSorted ? direction : undefined}
                    className={col.type === "number" ? "num" : undefined}
                  >
                    {col.sortValue ? (
                      <button
                        type="button"
                        aria-description="Sıralanabilir"
                        onClick={() => toggleSort(col)}
                      >
                        <span>{col.label}</span>
                        <span aria-hidden="true" className="sort-arrow" />
                      </button>
                    ) : (
                      col.label
                    )}
                  </th>
                );
              })}
            </tr>
          </thead>
          <tbody>
            {sorted.length === 0 ? (
              <tr>
                <td colSpan={columns.length} className="muted">
                  {emptyText}
                </td>
              </tr>
            ) : (
              sorted.map((row, idx) => (
                <tr key={rowKey ? rowKey(row, idx) : idx}>
                  {columns.map((col) => (
                    <td
                      key={col.key}
                      className={col.type === "number" ? "num" : undefined}
                    >
                      {col.render(row)}
                    </td>
                  ))}
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}

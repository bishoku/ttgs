// Both representations contain the same ordered edges and snapshot metadata.
export function decodeIndex(index) {
  const columns = index.Edges;
  if (Array.isArray(columns)) return index;
  const count = columns?.Length ?? columns?.Count?.length ?? 0;
  const at = (column, i) => (typeof column === "number" ? column : column[i]);
  const edges = new Array(count);
  for (let i = 0; i < count; i++) {
    edges[i] = {
      Source: columns.Strings[at(columns.Source, i)],
      Target: columns.Strings[at(columns.Target, i)],
      Type: columns.Strings[at(columns.Type, i)],
      Count: at(columns.Count, i),
      Errors: at(columns.Errors, i),
      Traces: at(columns.Traces, i),
      DurationNS: at(columns.DurationNS, i),
      DurationBuckets: columns.Buckets[at(columns.DurationBuckets, i)],
    };
  }
  index.Edges = edges;
  return index;
}

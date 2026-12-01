export async function request(path, body) {
  const response = await fetch(
    "/api/" + path,
    body === undefined
      ? {}
      : {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(body),
        },
  );
  if (!response.ok) {
    const message = await response.text();
    let error;
    try {
      error = JSON.parse(message).error;
    } catch {}
    throw new Error(error || message || response.statusText);
  }
  return response.json();
}
export const ms = (v) =>
  Number.isFinite(v)
    ? v.toLocaleString("tr-TR", { maximumFractionDigits: 2 })
    : "—";
export const short = (id) => id?.split("/").filter(Boolean).at(-1) || id;

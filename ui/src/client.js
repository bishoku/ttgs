export async function request(path, body, method) {
  const reqMethod = method || (body === undefined ? "GET" : "POST");
  const response = await fetch(
    "/api/" + path,
    body === undefined
      ? { method: reqMethod }
      : {
          method: reqMethod,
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

export function uploadImport(formData, onProgress) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/datasets/import");
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable && onProgress) {
        onProgress(e.loaded, e.total);
      }
    };
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText));
        } catch {
          reject(new Error("Geçersiz sunucu yanıtı"));
        }
        return;
      }
      let msg = xhr.statusText || "Yükleme başarısız";
      try {
        msg = JSON.parse(xhr.responseText).error || msg;
      } catch {
        if (xhr.responseText) msg = xhr.responseText;
      }
      reject(new Error(msg));
    };
    xhr.onerror = () => reject(new Error("Ağ hatası: dosya yüklenemedi"));
    xhr.send(formData);
  });
}

export const ms = (v) =>
  Number.isFinite(v)
    ? v.toLocaleString("tr-TR", { maximumFractionDigits: 2 })
    : "—";

export const short = (id) => id?.split("/").filter(Boolean).at(-1) || id;

export const isDB = (id) => typeof id === "string" && id.startsWith("db/");

export const typedShort = (id) => (isDB(id) ? `${short(id)} (DB)` : short(id));

export const sourceTypeLabel = (spec) =>
  spec?.SourceType === "rebuild"
    ? "Yeniden Derleme"
    : spec?.SourceType === "import"
      ? "Toplu İçe Aktarım"
      : "Tempo";

export const cluster = (id) =>
  id?.startsWith("db/")
    ? "DB · " + id.split("/").slice(1, 3).join("/")
    : id?.split("/").slice(0, 2).join("/") || "unknown";

export const formatBytes = (bytes) => {
  if (!Number.isFinite(bytes) || bytes < 1024) return `${bytes || 0} B`;
  const units = ["KB", "MB", "GB"];
  let u = -1;
  let v = bytes;
  while (v >= 1024 && u < units.length - 1) {
    v /= 1024;
    u++;
  }
  return `${v.toLocaleString("tr-TR", { maximumFractionDigits: 1 })} ${units[u]}`;
};

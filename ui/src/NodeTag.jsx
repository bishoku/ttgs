import React from "react";
import { isDB, short } from "./client";

function DbIcon() {
  return (
    <svg
      width="11"
      height="11"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      aria-hidden="true"
    >
      <ellipse cx="8" cy="4" rx="5.5" ry="2.2" />
      <path d="M2.5 4v8c0 1.2 2.46 2.2 5.5 2.2s5.5-1 5.5-2.2V4" />
      <path d="M2.5 8c0 1.2 2.46 2.2 5.5 2.2s5.5-1 5.5-2.2" />
    </svg>
  );
}

function SvcIcon() {
  return (
    <svg
      width="11"
      height="11"
      viewBox="0 0 16 16"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.6"
      aria-hidden="true"
    >
      <polygon points="8,1.7 13.5,4.8 13.5,11.2 8,14.3 2.5,11.2 2.5,4.8" />
      <circle cx="8" cy="8" r="1.8" fill="currentColor" stroke="none" />
    </svg>
  );
}

export function NodeKindBadge({ id }) {
  const db = isDB(id);
  return (
    <span
      className={`badge kind-badge ${db ? "db" : "svc"}`}
      title={db ? "Veritabanı" : "Mikroservis"}
    >
      {db ? (
        <>
          <DbIcon /> DB
        </>
      ) : (
        <>
          <SvcIcon /> SRV
        </>
      )}
    </span>
  );
}

export function NodeChip({ id, onRemove }) {
  const db = isDB(id);
  return (
    <span
      className={`node-chip ${db ? "is-db" : "is-svc"}`}
      title={`${db ? "Veritabanı" : "Mikroservis"}: ${id}`}
    >
      <NodeKindBadge id={id} />
      <code>{short(id)}</code>
      {onRemove && (
        <button
          type="button"
          className="node-chip-rm"
          aria-label={`${short(id)} seçimden çıkar`}
          onClick={onRemove}
        >
          ×
        </button>
      )}
    </span>
  );
}

export function NodeIdentity({ id }) {
  return (
    <div className="row-identity">
      <div className="row-title-line">
        <NodeKindBadge id={id} />
        <strong>{short(id)}</strong>
      </div>
      <small className="muted-id">{id}</small>
    </div>
  );
}

import { short } from "./client";

export function computeBaselineReplay(dag) {
  const nodes = dag?.Nodes || [];
  const n = nodes.length;
  const finish = new Array(n).fill(0);
  const parent = new Array(n).fill(-1);
  const ties = {};
  for (let i = 0; i < n; i++) {
    const v = nodes[i];
    let p = -1;
    for (const j of v.Pred || []) {
      if (p < 0 || finish[j] > finish[p]) p = j;
    }
    parent[i] = p;
    if (p >= 0) {
      finish[i] = finish[p];
      for (const j of v.Pred || []) {
        if (j !== p && finish[j] === finish[p]) {
          (ties[i] ||= []).push(j);
        }
      }
    }
    finish[i] += v.NS || 0;
  }
  const path = [];
  for (let p = dag?.Response ?? n - 1; p >= 0; p = parent[p]) {
    path.push(p);
  }
  path.reverse();
  const total = n ? finish[dag?.Response ?? n - 1] : 0;
  const latest = new Array(n).fill(total);
  const slack = new Array(n).fill(0);
  for (let i = n - 1; i >= 0; i--) {
    slack[i] = latest[i] - finish[i];
    for (const p of nodes[i].Pred || []) {
      latest[p] = Math.min(latest[p], latest[i] - (nodes[i].NS || 0));
    }
  }
  return { NS: total, Path: path, Finish: finish, Slack: slack, Ties: ties };
}

export function summarizeCriticalBreakdown(record, dag, outcome) {
  const nodes = dag?.Nodes || [];
  if (!nodes.length) return null;
  const base = outcome?.Baseline || computeBaselineReplay(dag);
  const sim = outcome?.Simulated || base;
  const spans = record?.Spans || {};
  const calls = new Map((record?.Calls || []).map((c) => [c.ID, c]));

  let localNS = 0;
  let rpcNS = 0;
  let dbNS = 0;
  let addedNS = 0;

  let prevFinish = 0;
  for (const idx of sim.Path || []) {
    const node = nodes[idx];
    const baseWeight = node.NS || 0;
    const stepTotal = sim.Finish[idx] - prevFinish;
    const added = stepTotal - baseWeight;
    prevFinish = sim.Finish[idx];

    if (added > 0) addedNS += added;
    if (baseWeight <= 0) continue;

    if (node.Role === "db") {
      dbNS += baseWeight;
    } else {
      const sp = spans[node.Span];
      const call = calls.get(node.Span);
      if (
        call?.Type === "rpc" ||
        (sp && node.Span !== record?.Root && (sp.Kind === "CLIENT" || sp.Kind === "SERVER"))
      ) {
        rpcNS += baseWeight;
      } else {
        localNS += baseWeight;
      }
    }
  }
  const totalNS = Math.max(1, sim.NS || 1);
  return {
    totalNS: sim.NS,
    baselineNS: base.NS,
    localNS,
    rpcNS,
    dbNS,
    addedNS,
    localPct: (localNS * 100) / totalNS,
    rpcPct: (rpcNS * 100) / totalNS,
    dbPct: (dbNS * 100) / totalNS,
    addedPct: (addedNS * 100) / totalNS,
  };
}

function nodeAddedNS(sim, idx) {
  const preds = sim._nodes[idx].Pred || [];
  let prev = 0;
  for (const p of preds) {
    if (sim.Finish[p] > prev) prev = sim.Finish[p];
  }
  return sim.Finish[idx] - prev - (sim._nodes[idx].NS || 0);
}

export function buildLogicalDag(record, dag, outcome) {
  const rawNodes = dag?.Nodes || [];
  if (!rawNodes.length) return { nodes: [], edges: [] };

  const base = outcome?.Baseline || computeBaselineReplay(dag);
  const sim = outcome?.Simulated || base;
  sim._nodes = rawNodes;

  const beforeSet = new Set(base.Path || []);
  const afterSet = new Set(sim.Path || []);
  const calls = new Map((record?.Calls || []).map((c) => [c.ID, c]));
  const spans = record?.Spans || {};
  const applied = outcome?.Applied || {};

  // Determine which raw compiler nodes carry meaningful semantic information.
  const keep = new Array(rawNodes.length).fill(false);
  const rootStartIdx = 0;
  const respIdx = dag?.Response ?? rawNodes.length - 1;
  keep[rootStartIdx] = true;
  keep[respIdx] = true;

  for (let i = 0; i < rawNodes.length; i++) {
    const n = rawNodes[i];
    const addNS = outcome ? nodeAddedNS(sim, i) : 0;
    if (n.Role === "db") {
      keep[i] = true;
    } else if (n.Role === "join" && (n.Pred || []).length > 1) {
      keep[i] = true;
    } else if ((n.Role === "request" || n.Role === "response") && addNS !== 0) {
      keep[i] = true;
    } else if ((n.Role === "local" || n.Role === "spawn-delay") && (n.NS || 0) > 0) {
      keep[i] = true;
    }
  }

  // Contract bypassed nodes into direct edges between kept nodes.
  const predsByRaw = rawNodes.map((n) => [...(n.Pred || [])]);
  const keptPredsMemo = new Map();
  function resolveKeptPreds(i) {
    if (keptPredsMemo.has(i)) return keptPredsMemo.get(i);
    const seen = new Set();
    const stack = [...(predsByRaw[i] || [])];
    const visiting = new Set();
    while (stack.length) {
      const p = stack.pop();
      if (keep[p]) {
        seen.add(p);
      } else if (!visiting.has(p)) {
        visiting.add(p);
        for (const gp of predsByRaw[p] || []) stack.push(gp);
      }
    }
    const out = [...seen].sort((a, b) => a - b);
    keptPredsMemo.set(i, out);
    return out;
  }

  const keptIndices = [];
  for (let i = 0; i < rawNodes.length; i++) {
    if (keep[i]) keptIndices.push(i);
  }

  const rawToLogical = new Map();
  let nodes = keptIndices.map((rawIdx, pos) => {
    rawToLogical.set(rawIdx, pos);
    const n = rawNodes[rawIdx];
    const sp = spans[n.Span];
    const call = calls.get(n.Span);
    const addNS = outcome ? nodeAddedNS(sim, rawIdx) : 0;
    const baseNS = n.NS || 0;
    const simNS = baseNS + addNS;
    const slackNS = sim.Slack?.[rawIdx] ?? 0;

    const wasCrit = beforeSet.has(rawIdx);
    const isCrit = afterSet.has(rawIdx);
    let status = "parallel-slack";
    if (n.Role === "join") {
      status = isCrit ? "barrier-critical" : "barrier";
    } else if (rawIdx === rootStartIdx || rawIdx === respIdx) {
      status = "endpoint";
    } else if (isCrit && !wasCrit && outcome) {
      status = "critical-new";
    } else if (isCrit) {
      status = "critical-both";
    } else if (wasCrit && !isCrit && outcome) {
      status = "critical-old";
    }

    let title = short(n.Service);
    let subtitle = n.Op || n.Role;
    let groupKey = "";

    if (rawIdx === rootStartIdx) {
      title = `Giriş · ${short(n.Service)}`;
      subtitle = record?.Endpoint?.split(" · ")?.[1] || n.Op || "İstek başlangıcı";
    } else if (rawIdx === respIdx) {
      title = `Yanıt · ${short(n.Service)}`;
      subtitle = `Toplam ${(sim.NS / 1e6).toLocaleString("tr-TR", { maximumFractionDigits: 2 })} ms`;
    } else if (n.Role === "db") {
      const target = call?.Target || n.Service;
      title = `DB · ${short(target)}`;
      subtitle = `${short(n.Service)} sorgusu`;
      groupKey = `db:${n.Service}:${target}:${sp?.Parent || ""}`;
    } else if (n.Role === "request") {
      const target = call?.Target || n.Service;
      title = `RPC İstek → ${short(target)}`;
      subtitle = `${short(call?.Source || n.Service)} → ${short(target)}`;
    } else if (n.Role === "response") {
      const target = call?.Target || n.Service;
      title = `RPC Yanıt ← ${short(target)}`;
      subtitle = `${short(target)} → ${short(call?.Source || n.Service)}`;
    } else if (n.Role === "join") {
      title = "Paralel Bariyer";
      subtitle = `${(n.Pred || []).length} dal birleşir`;
    } else if (n.Role === "spawn-delay") {
      title = `${short(n.Service)} · Başlatma Gecikmesi`;
      subtitle = "Paralel dal gecikmesi";
    } else {
      const isServer = sp?.Kind === "SERVER" && n.Span !== record?.Root;
      const isClient = sp?.Kind === "CLIENT";
      if (isServer) {
        title = `${short(n.Service)} (Sunucu)`;
        subtitle = n.Op || "Servis içi işlem";
      } else if (isClient && call?.Type === "rpc") {
        title = `RPC Bekleme · ${short(call.Target)}`;
        subtitle = `${short(n.Service)} ağ/bekleme`;
      } else {
        title = `${short(n.Service)} · Yerel`;
        subtitle = n.Op || "Uygulama işlemi";
      }
    }

    return {
      id: String(pos),
      rawIndices: [rawIdx],
      spanId: n.Span,
      service: n.Service,
      role: n.Role,
      title,
      subtitle,
      groupKey,
      baseNS,
      addNS,
      simNS,
      slackNS,
      status,
      isCrit,
      wasCrit,
      hasRule: Boolean(applied[n.Charge]),
      count: 1,
      preds: resolveKeptPreds(rawIdx).map((p) => rawToLogical.get(p)).filter((v) => v !== undefined),
      width: n.Role === "join" || rawIdx === rootStartIdx || rawIdx === respIdx ? 148 : 200,
      height: n.Role === "join" || rawIdx === rootStartIdx || rawIdx === respIdx ? 46 : 62,
    };
  });

  // Build adjacency to detect linear serial chains of identical DB calls (e.g. 40x DB with 1ms local gaps)
  const succs = nodes.map(() => []);
  for (let i = 0; i < nodes.length; i++) {
    for (const p of nodes[i].preds) succs[p].push(i);
  }

  const collapsed = new Set();
  const mergedNodeByHead = new Map();
  for (let i = 0; i < nodes.length; i++) {
    if (collapsed.has(i) || !nodes[i].groupKey) continue;
    // Try walking a linear chain: DB -> (optional single local on same parent) -> same DB ...
    const chainIdxs = [i];
    let cur = i;
    while (succs[cur].length === 1) {
      const next = succs[cur][0];
      if (nodes[next].preds.length !== 1) break;
      if (nodes[next].groupKey === nodes[i].groupKey) {
        chainIdxs.push(next);
        cur = next;
        continue;
      }
      // Allow a single local gap node between identical DB calls
      if (
        nodes[next].role === "local" &&
        succs[next].length === 1 &&
        nodes[succs[next][0]].preds.length === 1 &&
        nodes[succs[next][0]].groupKey === nodes[i].groupKey
      ) {
        const afterNext = succs[next][0];
        chainIdxs.push(next, afterNext);
        cur = afterNext;
        continue;
      }
      break;
    }
    const dbCount = chainIdxs.filter((k) => nodes[k].groupKey === nodes[i].groupKey).length;
    if (dbCount >= 4) {
      const head = nodes[i];
      let baseSum = 0;
      let addSum = 0;
      let minSlack = Infinity;
      let anyCrit = false;
      let anyNewCrit = false;
      let anyWasCrit = false;
      const rawAll = [];
      for (const k of chainIdxs) {
        const item = nodes[k];
        baseSum += item.baseNS;
        addSum += item.addNS;
        if (item.slackNS < minSlack) minSlack = item.slackNS;
        anyCrit ||= item.isCrit;
        anyNewCrit ||= item.status === "critical-new";
        anyWasCrit ||= item.wasCrit;
        rawAll.push(...item.rawIndices);
        if (k !== i) collapsed.add(k);
      }
      const tail = nodes[cur];
      const nextAfterChain = succs[cur];
      let status = "parallel-slack";
      if (anyNewCrit) status = "critical-new";
      else if (anyCrit) status = "critical-both";
      else if (anyWasCrit && outcome) status = "critical-old";

      mergedNodeByHead.set(i, {
        ...head,
        rawIndices: rawAll,
        title: `${dbCount}× Seri ${head.title}`,
        subtitle: `Ardışık ${dbCount} sorgu (+${dbCount}× RTT)`,
        baseNS: baseSum,
        addNS: addSum,
        simNS: baseSum + addSum,
        slackNS: minSlack === Infinity ? 0 : minSlack,
        status,
        isCrit: anyCrit,
        wasCrit: anyWasCrit,
        count: dbCount,
        tailIdx: cur,
        nextAfterChain,
      });
      // Rewire successors of tail to point to head i
      for (const s of nextAfterChain) {
        nodes[s].preds = nodes[s].preds.map((p) => (p === cur ? i : p));
      }
      void tail;
    }
  }

  const finalNodes = [];
  const oldToNew = new Map();
  for (let i = 0; i < nodes.length; i++) {
    if (collapsed.has(i)) continue;
    const item = mergedNodeByHead.get(i) || nodes[i];
    oldToNew.set(i, finalNodes.length);
    finalNodes.push({ ...item, id: String(finalNodes.length) });
  }

  const edges = [];
  for (let i = 0; i < finalNodes.length; i++) {
    const seenP = new Set();
    const mappedPreds = [];
    for (const p of finalNodes[i].preds) {
      const np = oldToNew.get(p);
      if (np !== undefined && np !== i && !seenP.has(np)) {
        seenP.add(np);
        mappedPreds.push(np);
        const isCriticalEdge = finalNodes[np].isCrit && finalNodes[i].isCrit;
        const wasCriticalEdge = finalNodes[np].wasCrit && finalNodes[i].wasCrit;
        edges.push({
          id: `${np}-${i}`,
          sources: [String(np)],
          targets: [String(i)],
          critical: isCriticalEdge,
          wasCritical: wasCriticalEdge,
        });
      }
    }
    finalNodes[i].preds = mappedPreds;
  }

  return { nodes: finalNodes, edges };
}

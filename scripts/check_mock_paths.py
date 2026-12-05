"""Compare TTGS replay with an independent waterfall reference for the bundled mock."""
import argparse
import gzip
import json
import time
from itertools import groupby
from pathlib import Path
from urllib.request import Request, urlopen

FIXTURE = Path(__file__).resolve().parents[1] / "testdata/pilot-traces.ndjson.gz"
TARGETS = {"db/test/shop//orders-main", *("test/shop/" + name for name in
           ("catalog", "payment", "ledger", "stock", "risk", "identity", "audit"))}
# Number of branches in each successive wait, from the fixture's causal contract.
GROUPS = {"/serial-db": [1]*40, "/parallel-db": [10], "/barriers": [5]*8,
          "/serial-rpc": [1]*3, "/fanout": [3], "/nested": [1, 1], "/pair": [1],
          "/slack10": [2], "/slack20": [2], "/detached": [], "/control": []}


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def attrs(items):
    return {item["key"]: item["value"].get("stringValue") for item in items}


def read_reference(trace):
    spans = []
    servers = {}
    for batch in trace["resourceSpans"]:
        service = attrs(batch["resource"]["attributes"])["service.name"]
        for scope in batch["scopeSpans"]:
            for span in scope["spans"]:
                spans.append(span)
                if span["kind"] == "SPAN_KIND_SERVER" and span.get("parentSpanId"):
                    servers[span["parentSpanId"]] = (service, span["spanId"])
    roots = [s for s in spans if not s.get("parentSpanId")]
    if len(roots) != 1:
        return None
    root = roots[0]
    endpoint = attrs(root["attributes"])["http.route"]
    if endpoint not in GROUPS:
        return None
    calls = []
    for span in spans:
        if span["kind"] != "SPAN_KIND_CLIENT":
            continue
        meta = attrs(span.get("attributes", []))
        db = meta.get("db.namespace")
        if endpoint in ("/serial-db", "/parallel-db", "/barriers") and not db:
            continue  # The enclosing orders RPC has no matching rule.
        target = "db/test/shop//" + db if db else "test/shop/" + servers[span["spanId"]][0]
        calls.append(dict(id=span["spanId"], parent=span["parentSpanId"], target=target,
                          start=int(span["startTimeUnixNano"]), end=int(span["endTimeUnixNano"]),
                          joined=meta.get("ttgs.join") == "all", detached=meta.get("ttgs.detached") == "true"))
    active = sorted((c for c in calls if not c["detached"]), key=lambda c: (c["start"], c["id"]))
    groups = [list(group) for _, group in groupby(active, key=lambda c: c["start"])]
    require([len(g) for g in groups] == GROUPS[endpoint], f"{endpoint}: unexpected waterfall shape")
    for g in groups:
        if len(g) > 1:
            require(all(c["joined"] and c["parent"] == g[0]["parent"] for c in g),
                    f"{endpoint}: no evidence of sibling join")
    if endpoint == "/nested":
        outer, inner = active
        require(inner["parent"] == servers[outer["id"]][1] and inner["end"] <= outer["end"],
                "nested RPC is missing its enclosing server")
    else:
        for left, right in zip(groups, groups[1:]):
            require(max(c["end"] for c in left) <= right[0]["start"], "fixture waits overlap")
    return endpoint, (root["traceId"], int(root["endTimeUnixNano"])-int(root["startTimeUnixNano"]), calls, groups)


def verify(detail, reference, delays_ns):
    trace_id, observed, calls, groups = reference
    outcome = detail["outcome"]
    nodes = detail["trace"]["DAG"]["Nodes"]
    require(detail["trace"]["Record"]["Trace"] == trace_id, "wrong trace returned")
    result = {}
    for phase, additions in (("Baseline", {}), ("Simulated", delays_ns)):
        replay = outcome[phase]
        # Project the chosen path onto the reference calls. The two halves of an RPC
        # have one invocation ID and count once, including for a nested call.
        ids = {c["id"] for c in calls}
        chosen = list(dict.fromkeys(nodes[i]["Charge"] for i in replay["Path"] if nodes[i]["Charge"] in ids))
        expected_ns = observed
        ties = False
        require(len(chosen) == len(groups), f"{phase}: wrong number of critical calls")
        for selected, group in zip(chosen, groups):
            finishes = {c["id"]: c["end"] + additions.get(c["target"], 0) for c in group}
            latest = max(finishes.values())
            require(finishes.get(selected) == latest, f"{phase}: wrong critical branch")
            ties |= sum(end == latest for end in finishes.values()) > 1
            expected_ns += latest - max(c["end"] for c in group)
        require(replay["NS"] == expected_ns, f"{phase}: expected {expected_ns} ns, got {replay['NS']}")
        require(any(replay["Ties"].get(str(i)) for i in replay["Path"]) == ties, f"{phase}: wrong tie state")
        result[phase] = expected_ns
        if phase == "Simulated":
            result["tied"] = ties
            names = {c["id"]: c["target"] for c in calls}
            result["critical_targets"] = list(dict.fromkeys(names[i] for i in chosen))
    expected_hits = {c["id"]: delays_ns[c["target"]] for c in calls if c["target"] in delays_ns}
    require({key: match["NS"] for key, match in outcome["Applied"].items()} == expected_hits, "wrong rule matches")
    require(detail["pathImpact"]["MatchedRTTNS"] == sum(expected_hits.values()), "wrong total RTT")
    result["root_delta_ns"] = result["Simulated"] - result["Baseline"]
    result["critical_call_count"] = len(groups)
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--url", default="http://127.0.0.1:8080")
    parser.add_argument("--counterfactual", action="store_true",
                        help="Replay mixed RTTs, then remove each target rule in isolation")
    args = parser.parse_args()

    def api(path, body=None):
        request = Request(args.url.rstrip("/")+"/api/"+path,
                          data=json.dumps(body).encode() if body is not None else None,
                          headers={"Content-Type": "application/json"})
        with urlopen(request, timeout=30) as response:
            return json.load(response)

    def complete(path, body):
        job = api(path, body)["id"]
        deadline = time.monotonic()+240
        while time.monotonic() < deadline:
            state = api("jobs/"+job)["State"]
            if state == "complete":
                return job
            require(state in ("queued", "running"), f"{job}: {state}")
            time.sleep(.25)
        raise TimeoutError(job)

    require(api("config")["source"] == "http://mocktempo:3200", "bundled mock deployment required")
    refs = {}
    with gzip.open(FIXTURE, "rt") as file:
        for line in file:
            parsed = read_reference(json.loads(line)["trace"])
            if parsed:
                refs[parsed[0]] = parsed[1]
    require(refs.keys() == GROUPS.keys(), "missing reference endpoint")
    ds = complete("datasets", {"Start":1764547200,"End":1764547212,"Query":"{}","Limit":3})
    index = api("jobs/"+ds+"/index")
    coverage = index["Endpoints"]
    require(all(coverage.get("test/shop/gateway · "+ep) == {"eligible":1} for ep in refs),
            "unexpected endpoint coverage")
    require(coverage.get("test/shop/gateway · /missing") == {"orphan":1}, "missing exclusion")
    report = {"dataset":ds,"reference":"testdata/pilot-traces.ndjson.gz","coverage":coverage,"runs":[]}
    def replay(name, delays_ms):
        rules = [{"Target": target, "AdditionalRTTMS": ms} for target, ms in sorted(delays_ms.items())]
        run = complete("runs", {"Dataset": ds, "Scenario": {"Name": name, "Rules": rules}})
        delays_ns = {target: ms * 1_000_000 for target, ms in delays_ms.items()}
        rows = {}
        for endpoint, ref in refs.items():
            detail = api(f"jobs/{run}/trace/{ref[0]}")
            rows[endpoint] = verify(detail, ref, delays_ns)
        return {"run": run, "endpoints": rows}

    if args.counterfactual:
        # Unequal fan-out branches with a tie for second place, plus a short branch
        # that overtakes its sibling on both slack endpoints.
        delays = {"test/shop/" + service: ms for service, ms in (
            ("catalog", 9), ("payment", 6), ("ledger", 6), ("risk", 5),
            ("identity", 2), ("stock", 30), ("shipping", 8), ("audit", 7))}
        delays["db/test/shop//orders-main"] = 3
        full = replay("Mixed RTTs", delays)
        report["target_rtt_ms"] = delays
        report["full_scenario"] = full
        for removed in sorted(delays):
            remaining = {target: ms for target, ms in delays.items() if target != removed}
            reduced = replay("Without " + removed, remaining)
            savings = {ep: full["endpoints"][ep]["Simulated"] - row["Simulated"]
                       for ep, row in reduced["endpoints"].items()}
            report["runs"].append({"removed": removed, "run": reduced["run"],
                                   "root_saving_ns": savings,
                                   "remaining_ties": [ep for ep, row in reduced["endpoints"].items()
                                                      if row["tied"]],
                                   "critical_targets": {ep: row["critical_targets"]
                                                        for ep, row in reduced["endpoints"].items()}})
    else:
        for ms in (0, 2, 5, 10, 30):
            run = replay(f"Waterfall +{ms} ms", dict.fromkeys(TARGETS, ms))
            report["runs"].append({"additional_rtt_ms": ms, **run})
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()

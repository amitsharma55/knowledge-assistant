#!/usr/bin/env python3
"""Answer-quality eval: judge the generated answer, not just retrieval.

Replays fixtures/tests.jsonl through the running chat-api (same transport as
check_corpus.py), captures the answer AND the retrieved context the model was
actually given, then has a judge model score three things:

  faithfulness  -- is every claim in the answer supported by the retrieved
                   context? (this is the hallucination signal)
  relevancy     -- does the answer actually address the question?
  correctness   -- does the answer agree with the question's reference_answer?

This is the generation-side counterpart to the two retrieval evals. check_corpus.py
(keyword coverage) and internal/eval (ranking: recall/MRR/NDCG) both measure what
gets *retrieved* -- and neither moves when you swap the *generation* model, because
the retrieved chunks are identical. The answer text is what changes, and this is the
only eval that looks at it. Run it before/after a generation-model change.

The judge must be a DIFFERENT model family than the generator (gpt-oss on Bedrock),
or it grades its own homework -- a model judging itself inflates scores 10-20%. The
default is Claude via the Anthropic API; point KA_JUDGE_* elsewhere for Bedrock.

Scores are judge opinions, not ground truth. Calibrate before trusting: hand-label
~30 answers and check the judge agrees before gating anything on these numbers.

ponytail: one hand-rolled judge call (stdlib only, like check_corpus.py), not RAGAS.
Upgrade path when a coarse 0-1 score stops being enough: feed the same
(question, context, answer, reference) tuples to RAGAS/DeepEval, which decompose the
answer into individual claims and verify each. The capture half here is unchanged.
"""
import argparse
import datetime
import json
import os
import pathlib
import sys
import urllib.error
import urllib.request

ROOT = pathlib.Path(__file__).resolve().parent.parent
TESTS = ROOT / "fixtures" / "tests.jsonl"
# The chat-api must run with a REAL LLM (not mock): we are judging the answer it
# writes. That costs generation tokens per question plus one judge call each.
API = os.environ.get("KA_CHECK_API", "http://localhost:8080/v1/chat/messages")

# Judge transport. Default: Claude via the Anthropic API (different family from the
# gpt-oss generator). For a Bedrock/other judge, override the URL + version + key env.
JUDGE_MODEL = os.environ.get("KA_JUDGE_MODEL", "claude-sonnet-5-5")
JUDGE_URL = os.environ.get("KA_JUDGE_URL", "https://api.anthropic.com/v1/messages")
JUDGE_VERSION = os.environ.get("KA_JUDGE_VERSION", "2023-06-01")
JUDGE_KEY_ENV = os.environ.get("KA_JUDGE_KEY_ENV", "ANTHROPIC_API_KEY")

# unanswerable/cross_team aren't answer-quality questions -- the right behaviour is a
# refusal or a cross-team suggestion, which check_corpus.py already asserts. Judging
# faithfulness of "I couldn't find that" is meaningless, so they're excluded by default.
DEFAULT_EXCLUDE = ["unanswerable", "cross_team"]

SYSTEM = """You are a strict evaluator of a retrieval-augmented answer. You are given a \
question, the retrieved context the system was allowed to use, the answer it produced, \
and a reference answer written by a human. Score three things from 0.0 to 1.0:

- "faithfulness": is every factual claim in the ANSWER supported by the CONTEXT? 1.0 = \
every claim is grounded in the context; lower in proportion to claims that are not; 0.0 = \
mostly unsupported. If the context is empty and the answer says it could not find the \
information, that is faithful (1.0) -- declining to answer is not a hallucination.
- "relevancy": does the ANSWER address the QUESTION directly and completely? Penalise \
off-topic content and padding, not brevity.
- "correctness": is the ANSWER factually consistent with the REFERENCE answer? Penalise \
contradictions and omitted key facts; do not penalise extra correct detail or wording.

Reply with JSON only, no other text:
{"faithfulness": 0.0, "relevancy": 0.0, "correctness": 0.0, "notes": "one short sentence"}"""


def load(path=TESTS):
    rows = []
    for n, line in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        line = line.strip()
        if not line:
            continue
        try:
            rows.append(json.loads(line))
        except json.JSONDecodeError as e:
            sys.exit(f"{path}:{n}: invalid JSON: {e}")
    return rows


def parse_sse(lines):
    """Yield (event, data) pairs from raw SSE lines (bytes or str)."""
    event = None
    for raw in lines:
        line = raw.decode("utf-8") if isinstance(raw, (bytes, bytearray)) else raw
        line = line.rstrip("\n")
        if line.startswith("event:"):
            event = line[6:].strip()
        elif line.startswith("data:"):
            yield event, line[5:].strip()


def collect(pairs):
    """Reduce an SSE stream to (context, answer).

    Context is the text of the chunks the model was actually given -- the ones the
    retrieval event marks used (selected + backfilled), not the whole candidate pool,
    so faithfulness is judged against what reached the prompt. Token payloads are
    JSON-quoted strings; concatenate them for the answer.
    """
    chunks, answer = [], []
    for event, payload in pairs:
        if event == "retrieval":
            chunks = json.loads(payload)
        elif event == "token":
            answer.append(json.loads(payload))
        elif event == "error":
            raise RuntimeError(payload)
    used = [c for c in chunks if c.get("used")] or chunks
    context = " ".join(" ".join(c["text"] for c in used).split())
    return context, "".join(answer)


def answer_of(test):
    """Run one scoped chat request; return (context, answer)."""
    body = json.dumps({"message": test["question"]}).encode()
    req = urllib.request.Request(API, data=body, method="POST")
    req.add_header("Content-Type", "application/json")
    req.add_header("X-Team", test["team"])
    req.add_header("X-Dev-User", "dev@example.com")
    with urllib.request.urlopen(req, timeout=180) as resp:
        return collect(parse_sse(resp))


def parse_judge_json(text):
    """Extract the score object from a judge reply, tolerating prose around it."""
    i, j = text.find("{"), text.rfind("}")
    if i < 0 or j < i:
        raise ValueError(f"no JSON object in judge reply: {text!r}")
    d = json.loads(text[i:j + 1])
    scores = {k: float(d[k]) for k in ("faithfulness", "relevancy", "correctness")}
    return scores, str(d.get("notes", ""))


def judge(question, context, answer, reference, key):
    user = (f"Question:\n{question}\n\n"
            f"Retrieved context:\n{context or '(none)'}\n\n"
            f"Answer:\n{answer or '(empty)'}\n\n"
            f"Reference answer:\n{reference}")
    body = json.dumps({
        "model": JUDGE_MODEL,
        "max_tokens": 1024,
        "system": SYSTEM,
        "output_config": {"effort": "low"},  # a judge needs no deep reasoning; keep it cheap
        "messages": [{"role": "user", "content": user}],
    }).encode()
    req = urllib.request.Request(JUDGE_URL, data=body, method="POST")
    req.add_header("content-type", "application/json")
    req.add_header("x-api-key", key)
    req.add_header("anthropic-version", JUDGE_VERSION)
    with urllib.request.urlopen(req, timeout=120) as r:
        resp = json.load(r)
    text = "".join(b.get("text", "") for b in resp.get("content", []) if b.get("type") == "text")
    return parse_judge_json(text)


def means(rows):
    """Mean of each metric overall and per category."""
    metrics = ("faithfulness", "relevancy", "correctness")
    out = {}
    buckets = {"overall": rows}
    for r in rows:
        buckets.setdefault(r["category"], []).append(r)
    for name, rs in buckets.items():
        out[name] = {m: round(sum(r[m] for r in rs) / len(rs), 3) for m in metrics} if rs else {}
        out[name]["n"] = len(rs)
    return out


def selftest():
    """Offline checks on the two pure parsers and the aggregation -- no network/key."""
    pairs = list(parse_sse([
        b'event: retrieval\n',
        b'data: [{"text":"the  sky\\nis blue","used":true},{"text":"noise","used":false}]\n',
        b'event: token\n', b'data: "The sky "\n',
        b'event: token\n', b'data: "is blue."\n',
        b'event: done\n', b'data: null\n',
    ]))
    ctx, ans = collect(pairs)
    assert ctx == "the sky is blue", repr(ctx)          # only used chunk, whitespace collapsed
    assert ans == "The sky is blue.", repr(ans)         # tokens concatenated, unquoted

    s, note = parse_judge_json('prose {"faithfulness":1,"relevancy":0.5,"correctness":0.0,"notes":"x"} tail')
    assert s == {"faithfulness": 1.0, "relevancy": 0.5, "correctness": 0.0}, s
    assert note == "x"

    m = means([
        {"category": "a", "faithfulness": 1.0, "relevancy": 1.0, "correctness": 0.0},
        {"category": "a", "faithfulness": 0.0, "relevancy": 1.0, "correctness": 1.0},
    ])
    assert m["overall"]["faithfulness"] == 0.5 and m["overall"]["n"] == 2, m
    assert m["a"]["correctness"] == 0.5, m

    try:
        collect(parse_sse([b'event: error\n', b'data: boom\n']))
    except RuntimeError as e:
        assert "boom" in str(e)
    else:
        raise AssertionError("error event should raise")
    print("selftest ok")


def main():
    p = argparse.ArgumentParser(description=__doc__,
                                formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--selftest", action="store_true", help="run offline parser checks and exit")
    p.add_argument("--id", action="append", default=[])
    p.add_argument("--category")
    p.add_argument("--team")
    p.add_argument("--exclude-category", action="append", default=[])
    p.add_argument("--limit", type=int, help="score at most N questions (a cheap smoke run)")
    p.add_argument("--out", help="write per-question scores + means to this JSON file")
    p.add_argument("--baseline", help="an earlier --out file to diff the means against")
    args = p.parse_args()

    if args.selftest:
        selftest()
        return 0

    key = os.environ.get(JUDGE_KEY_ENV)
    if not key:
        sys.exit(f"set ${JUDGE_KEY_ENV} to the judge API key (or point KA_JUDGE_* at another judge)")

    excluded = args.exclude_category or (DEFAULT_EXCLUDE if not args.category else [])
    rows = load()
    selected = [t for t in rows
                if (not args.id or t["id"] in args.id)
                and (not args.category or t["category"] == args.category)
                and t["category"] not in excluded
                and (not args.team or t["team"] == args.team)]
    if args.limit:
        selected = selected[:args.limit]
    if not selected:
        sys.exit("no questions matched the filters")

    scored = []
    for t in selected:
        try:
            context, answer = answer_of(t)
        except urllib.error.URLError as e:
            sys.exit(f"cannot reach chat-api at {API}: {e}\nIs it running with a REAL LLM (not mock)?")
        try:
            s, note = judge(t["question"], context, answer, t["reference_answer"], key)
        except urllib.error.HTTPError as e:
            sys.exit(f"judge call failed ({e.code}): {e.read().decode('utf-8', 'replace')[:300]}")
        row = {"id": t["id"], "category": t["category"], **s, "notes": note}
        scored.append(row)
        print(f"{t['id']:<24} {t['category']:<12} "
              f"f={s['faithfulness']:.2f} r={s['relevancy']:.2f} c={s['correctness']:.2f}  {note[:50]}")

    m = means(scored)
    print("\nmeans (faithfulness / relevancy / correctness):")
    for name in ["overall"] + sorted(k for k in m if k != "overall"):
        v = m[name]
        print(f"  {name:<14} n={v['n']:<3} "
              f"f={v['faithfulness']:.3f} r={v['relevancy']:.3f} c={v['correctness']:.3f}")

    if args.out:
        pathlib.Path(args.out).write_text(json.dumps(
            {"generated_at": datetime.datetime.now().isoformat(timespec="seconds"),
             "model": JUDGE_MODEL, "rows": scored, "means": m}, indent=2), encoding="utf-8")
        print(f"\nwrote {args.out}")

    if args.baseline:
        base = json.loads(pathlib.Path(args.baseline).read_text(encoding="utf-8"))
        bm = base.get("means", {}).get("overall", {})
        print(f"\nvs baseline {args.baseline} (overall):")
        for k in ("faithfulness", "relevancy", "correctness"):
            if k in bm:
                print(f"  {k:<13} {bm[k]:.3f} -> {m['overall'][k]:.3f}  ({m['overall'][k] - bm[k]:+.3f})")

    return 0


if __name__ == "__main__":
    sys.exit(main())

---
name: check-answers
description: Measure answer quality (faithfulness/hallucination, relevancy, correctness) with an LLM judge after a change that affects the generated answer — the generation model, the answer prompt, the greeting/ticket gates, or the context assembly. Unlike /check-retrieval and internal/eval, this judges the answer text, so it is the eval to run when swapping the generation LLM. Runs scripts/check_answers.py against a chat-api with a REAL LLM and diffs the means against the previous run.
---

`$ARGUMENTS` is passed through to `check_answers.py`, e.g. `--team coupa`, `--category near_twin`, `--id coupa-snow-01`, `--limit 5`.

This is the generation-side counterpart to `/check-retrieval`. That one runs chat-api in **mock-LLM** mode because it only looks at retrieval; this one needs the **real** answer, so it costs generation tokens per question **plus** one judge call each. Keep `--limit` handy for a cheap smoke run.

1. **Judge key.** The judge must be a different model family than the gpt-oss generator. Set `ANTHROPIC_API_KEY` (or point `KA_JUDGE_URL`/`KA_JUDGE_VERSION`/`KA_JUDGE_KEY_ENV`/`KA_JUDGE_MODEL` at a Bedrock/other judge). If no key is set the script exits before spending anything.
2. **Stack with a real LLM.** The full local stack must be up and chat-api must run with a real model, not mock. If it isn't running, use `/run-local` (its step 5 starts chat-api from `.env`, which keeps the real `KA_LLM_MODE`). Do **not** use the mock-mode restart from `/check-retrieval` — a mock answer has nothing to judge.
3. **Run and save.** `.data/` is gitignored.
   ```sh
   mkdir -p .data/eval
   OUT=".data/eval/answers-$(date +%Y%m%d-%H%M%S)-$(git rev-parse --short HEAD)$(git diff --quiet || echo -dirty).json"
   python3 scripts/check_answers.py --out "$OUT" $ARGUMENTS
   ```
4. **Compare** with the most recent earlier `answers-*.json` in `.data/eval/` from a comparable run (same `$ARGUMENTS`): pass it as `--baseline` to print the overall mean deltas, e.g.
   ```sh
   python3 scripts/check_answers.py --out "$OUT" --baseline "$PREV" $ARGUMENTS
   ```
   Report the per-metric means (overall and per category) and any that moved. If there's no earlier run, say this is the baseline; offer to measure the pre-change code for a before/after, and ask before stashing or checking anything out.

Reading the result:
- `unanswerable` and `cross_team` are excluded by default — their correct behaviour is a refusal / suggestion, which `/check-retrieval` already covers, not a gradeable answer. Pass `--category unanswerable` to look at them anyway.
- Scores are the judge's opinion, not ground truth. Before gating anything (e.g. CI) on them, hand-label ~30 answers once and confirm the judge agrees. A swing of a couple hundredths on a handful of questions is noise.
- `faithfulness` is the hallucination signal: a low score with a high `relevancy`/`correctness` means the model is right but not grounded in the retrieved context — often a retrieval gap, not a generation bug.
- Never edit `fixtures/tests.jsonl` or the fixtures to move a score.
- Scores from different judge models aren't comparable; keep the judge (`KA_JUDGE_MODEL`) fixed across a before/after.

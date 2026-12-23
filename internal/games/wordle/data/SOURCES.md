# Word data provenance

The artifacts in this directory are **build outputs** of `cmd/genwords` and
`cmd/gendaily` (WORDLE_SPEC §2). They are committed, so a regeneration is a
reviewable diff — never edit them by hand; rerun the tools.

| Artifact | What it is | Regeneration |
|---|---|---|
| `allowed.txt` | every valid five-letter guess (lemmas + generated regular inflections + irregulars) | wholesale |
| `answers.txt` | admitted answers: `word<TAB>rank`, **append-only by position** (practice IDs sign positions) | append-only merge |
| `daily_order.txt` | the daily schedule, positional (day N = line N) | `gendaily -preserve <dealt slots>` |
| `freq.txt` | pinned copy of the frequency build input | verbatim copy |

## Upstream sources

### Open English WordNet 2025 (WNDB format)

- URL: https://en-word.net/static/english-wordnet-2025.zip (9.6 MB)
- sha256: `38b16326159f51853626b7d24a44c453fa88ab33f06fce5ec8fc5996d1c2be93`
- Downloaded: 2026-12-22
- License: CC-BY 4.0 — attribution: Open English WordNet team, 2025 edition
  (https://en-word.net). Modifications: filtered to single-word `[a-z]`
  lemmas; five-letter view taken for answers/allowed; regular inflections
  generated from short bases; five-letter exception-list forms kept.

### Frequency list (wordfreq)

- Source: `wordfreq` Python package (MIT), `top_n_list("en", 30000)`,
  extracted 2026-12-22, committed verbatim as `freq.txt`.
- 29,152 usable entries (848 skipped: contractions such as `it's`,
  possessives, non-alpha tokens — none can intersect the pure-`[a-z]`
  lemma set).
- Its one job is the answer admission cut (WORDLE_SPEC §3): lemmas with
  rank <= 20,000 become answers. The cut is an admission gate: existing
  answers keep their positions forever; regenerations only append.

## Regeneration

```sh
# 1. fetch the WNDB zip (hash must match the one above), unpack to upstream/oewn2025/
curl -sSL -o english-wordnet-2025.zip https://en-word.net/static/english-wordnet-2025.zip
sha256sum english-wordnet-2025.zip
unzip english-wordnet-2025.zip -d upstream

# 2. produce a fresh freq.txt from wordfreq
python3 -c "
from wordfreq import top_n_list
with open('freq.txt', 'w') as f:
    for i, w in enumerate(top_n_list('en', 30000), 1):
        f.write(f'{w}\t{i}\n')"

# 3. regenerate artifacts and review the printed tail (the eyeball pass)
go run ./cmd/genwords -src upstream/oewn2025 -freq freq.txt -out internal/games/wordle/data

# 4. re-deal only future slots when answers grew
go run ./cmd/gendaily -preserve <number of slots already dealt>
```

## Current generation (2026-12-22)

| Metric | Value |
|---|---|
| Five-letter lemmas (n 3,504 / v 1,203 / a 1,000 / r 123) | 4,515 |
| Irregular forms from `.exc` (five letters) | 229 |
| Generated regular inflections (five letters) | 2,847 |
| `allowed.txt` | 7,293 |
| `answers.txt` (rank <= 20,000) | 1,575 (daily cycle ~4.3 years) |
| Eyeball verdict on the admission tail | accepted — playable throughout; `tudor` noted as the only borderline entry |

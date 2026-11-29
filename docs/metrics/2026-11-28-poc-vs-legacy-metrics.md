# POC vs legacy search — first measurements (2026-11-28)

**Status: exploratory. n = 8 queries. Not an evaluation set. Every number below is from one run on one laptop.**
Raw data: `queries.json`, `rag-results.json`, `legacy3-results.txt`, `legacy2.sql`, `cfpeval-main.go.txt` (this folder).

## Setup (what was actually run)

| | |
|---|---|
| Hardware | Intel i9-9980HK laptop, **CPU only** (Kronk `cpu` runtime, llama.cpp b11037). Postgres containers on the same machine. Latency is NOT representative of a server or GPU. |
| RAG | Real pipeline code (`rag/internal/rag`): embed → pgvector cosine (candidate_k=12) → bge-reranker (top 5) → Qwen3-0.6B grounded answer. Models as in `KRONK.md`. First call (model load) = 20.9 s, excluded; all numbers below are warm. |
| RAG index | **888 documents, 29,145 chunks** (27,033 article chunks, 1,224 division titles, 888 headers). About 22% of the 4,122 published documents. |
| Legacy | `full_text_search` is **empty in these volumes**, so legacy queries were reproduced against `published_material_view` with the same SQL shape as `search/persistence/search_adaptive.go`: `websearch_to_tsquery` (english + french), strict `&`, relaxed `|`, `ts_rank_cd`. Text = flattened `json_body`, falling back to stripped HTML `body` (as `ExtractRichOrLegacy` does). `unaccent` emulated with `translate()`. |
| Legacy NOT reproduced | the catalogue title/ref ILIKE + `similarity() > 0.22` stage and the trigram fallbacks. **Q7/Q8 (title-style controls) are therefore unfair to legacy and must not be quoted as a comparison.** Legacy latency not measured (on-the-fly tsvector, no index). |
| Scope for comparison | the 888 RAG documents (6,126 articles in `published_material_view` scope) so both systems search the same text. |

## Corpus facts (verified by query)

- **Verified from the published views (2026-11-29):** 4,122 documents in `published_documents_view` (3,158 French, 964 English); 104,820 rows in `published_material_view` = 79,974 articles + 20,724 divisions + 4,122 root rows; 79,947 published articles carry text; the Code Civil accounts for 2,576 rows.
- The library is **Cameroonian law, English and French, mostly French** (titles such as "BP Cameroun contre…"). English questions over French text is the normal case here.
- An earlier internal estimate of "11,000 articles" was wrong; the real article count is 79,974.

## Finding 1 — legacy search: zero results, then noise (no synonyms, no fallback)

| | strict (`&`) matches | relaxed (`\|`) matches (of 6,126 articles) |
|---|---|---|
| Q1 how can I adopt a child | 0 | 4,040 |
| Q2 landlord / behind on rent | 0 | 224 |
| Q3 comment adopter un enfant | 0 | 2,230 |
| Q4 propriétaire / loyer (FR) | 0 | 1,719 |
| Q5 dismissed without notice | 0 | 360 |
| Q6 debt can no longer be claimed | 0 | 4,493 |

- Natural-language questions return **0** on the strict stage (7 of 8 queries; Q8 returned 6). The user-facing fallback is the relaxed OR, which matches up to ~73% of the articles in scope and ranks by term frequency; long court judgments dominate the top 5.
- **User-confirmed product gaps (not in the code, stated by the interviewer on 2026-11-28):** no synonym handling anywhere in the legacy stack; a zero-result search is a dead end (no redirect, no "similar", no help).
- Code fact: in the French config English words (`how`, `can`, `i`) stay in the AND query, so an English question can never match through the French vector.

## Finding 2 — ground truth matters: Q1/Q3 are a corpus gap, not a retrieval failure

Regex-based check over the **entire** published library (crude; not a legal review):

| Topic | Articles in full library | In RAG subset |
|---|---|---|
| Adoption of a child | **5** (international conventions/charters + one decree) | **0** |
| Landlord/tenant + rent + eviction/termination terms | 106 | 14 (14 documents) |

- "How can I adopt a child" has **no domestic answer anywhere in the library**. RAG answered "I do not know" (correct). Legacy returned thousands of irrelevant articles and never said "we don't have this".
- So the 2026-10-21 user complaint on that query is, in part, a **content gap** the old UI hid by returning noise. That is a more honest and more interesting finding than "it picked a keyword".

## Finding 3 — Q2 (landlord): retrieval worked, generation failed

Document-level hits against the 14 regex-identified landlord/rent documents, top 5:

| | Q2 (EN) | Q4 (FR) |
|---|---|---|
| Legacy relaxed FTS | **0 / 5** | **3 / 5** |
| RAG vector only | **5 / 5** | 2 / 5 |
| RAG after rerank | **5 / 5** | 2 / 5 |

- English query: embeddings found the right documents, legacy found none. French query: **legacy was as good or better** (3/5 vs 2/5). Do not claim RAG wins across the board.
- The 0.6B model's Q2 answer is **wrong on the legal substance** (it says the tenant can sue and that "tenants can legally request eviction"; the passages are landlord-side eviction cases). Judged by me reading the passages and answer; not verified by a lawyer.
- Reranker scores for those 5 relevant passages were all ≤ 0.0004. **A score threshold would have wrongly blocked a correct retrieval.** Do not propose "gate generation on rerank score" without testing; cause (English query vs French passages, or the reranker) is untested.
- Q6 ("how long before a debt can no longer be claimed"): the answer cites a COBAC credit-blacklisting regulation and states "two months"; that regulation is not about limitation of debt claims. Confident wrong answer despite the "answer ONLY from Context / say you don't know" prompt (my judgment from the passage titles).
- **Implication for the thesis:** "the model was never the bug" is **not supported**. Retrieval can be right and a 0.6B generator can still be wrong. The defensible claim is narrower: *retrieval and generation fail independently, so you must measure them separately.*

## Finding 4 — latency (CPU-only laptop, warm, n = 8)

| Stage | median | min – max |
|---|---|---|
| embed | 19 ms | 13 – 219 ms |
| pgvector retrieve | 5.5 ms | 3 – 6 ms |
| rerank | 4.4 s | 0.5 – 8.4 s |
| generate | 24.1 s | 11.6 – 58.6 s |
| **total** | **28.5 s** | 12.1 – 64.2 s |

- Generation is 79–95% of total in every query; embed + retrieve is under 0.3 s even at the max. One total-latency number hides that. This is the "per-stage timings" point, now with data.
- Rerank is 0.5–8.4 s on CPU (not negligible). Absolute numbers will be much lower on a GPU; **the proportions are the claim, not the seconds.**
- Note: the 2026-10-21 tester said the *legacy* search took "close to one minute". That is legacy-with-suggestions per a transcript; it is **not** comparable to these numbers.

## What this does and does not support for the CFP

Supported (with the caveats above):
1. Legacy returns 0 on strict and noise on relaxed for natural-language questions; no synonyms, no fallback guidance. (Mechanism verified in SQL; "no synonyms" is user-stated.)
2. Some "not smart" complaints are corpus gaps hidden behind noisy results.
3. Retrieval and generation fail independently (Q2 right docs / wrong answer; Q1,Q3 correct refusal).
4. Generation dominates latency; embed + retrieve is negligible.
5. A French query was served as well by legacy as by RAG.

Not supported / do not claim: any accuracy or "RAG fixes it" percentage; production behaviour; any speed advantage; Q7/Q8 comparisons; anything about the 78% of documents not indexed in RAG.

## Next measurements (to turn this into an evaluation set)

- Index the remaining ~3,200 published documents (or restrict to the 888) and keep the comparison on one scope.
- 30–50 queries with hand-labelled relevant documents (the three user asks → summary / verdict / citation checks).
- Reproduce legacy's title/ref and trigram stages, then re-run Q7/Q8.
- Run Q2/Q4 with the answer model swapped for a larger one to separate "retrieval" from "0.6B" cleanly.
- Test the English-vs-French reranker score gap.

---

## Addendum — provenance of the test scenarios and real prod logs (added 2026-11-28, later in session)

### Who wrote the "landlord" and "adoption" queries (user-stated)
- Those two queries were **scenarios the colleague wrote as probes** while using the search after the "Reimplementation for Full Text Search" (May 2025, `4d0c7340d`), not queries from real end users.
- The **diagnosis was hers**: the system did not understand the user's intent; it matched words one-for-one, with no regard for intent or synonyms. Attribute it to her ("an internal tester's diagnosis"), not to us. The SQL in Finding 1 is what supports it mechanically.

### Real production search logs (aggregates only)
Source: `docs/cfp/Sanitize Logs Data.xlsx`, sheet `4-months-search-logs-prod` (GIN access log of `GET /search?q=`). **Period 2024-12-12 → 2025-04-10, i.e. BEFORE the May 2025 FTS rewrite**, so it describes the earlier search, not the version the colleague tested. The second sheet of that workbook contains personal data and was **not used**.

| | |
|---|---|
| Queries logged | 2,516 (498 distinct, case-insensitive) |
| Query length | median **1 word**; 70% one word, 20% two, 9% three–four, **2% five or more** |
| Consecutive queries by the same client within 5 min | 1,951 pairs, of which **841 (43%) changed the text** (retry/reformulation signal; not proof of dissatisfaction) |
| Latency, HTTP 200 | p50 **2.1 s**, p90 6.1 s, p99 8.0 s, max 34.5 s |
| Status codes | all 200 |

**What this does and doesn't mean**
- **Premise check:** real traffic was short keyword queries, not natural-language questions. That may be because users learned what a keyword engine accepts; the logs cannot separate those. The CFP must not say "users ask natural-language questions" as if observed.
- **No result counts in the log** (the column headed "Search Results" holds the query text), and every request is HTTP 200, so **zero-result rate cannot be computed from this data**. Do not claim a measured zero-result rate.
- This is the first real latency baseline for the legacy search (2.1 s median), unlike the "close to one minute" heard in a recording. Different period and version; do not compare to the laptop POC numbers.
- The logs are likely dominated by a small group of testers (a few queries repeat dozens of times); do not describe them as representative users.
- Odd tokens like `d27`, `C3A0` are URL-encoded characters with the `%` stripped during copy; treat as a copy artifact, not a product bug.

### CORRECTION to Finding 3 and new run with the colleague's real wording (2026-11-28)

1. **"5 / 5 relevant" overstated diversity.** Those were 5 *chunks*, not 5 documents. Distinct documents in the reranked top 5: **2** for Q2, **1** for H1 (all five chunks from one case, a succession case that merely matched my crude regex). Relevance was judged by keyword regex, not by reading. Treat the Q2/H1 "retrieval won" claim as **unproven** until the passages are read against a labelled expectation.
2. **H1 = her exact wording** ("if my rent has expired and I go back home and my landlord has backed out my things, is it possible to sue him?"): legacy relaxed top-5 hits 0/5; vector-only 2 distinct docs, reranked 1; rerank scores ≤ 0.001; total 38.1 s on the CPU laptop (generate 29.8 s, rerank 8.3 s).
3. **The verdict flipped between two phrasings of the same question.** Q2 paraphrase: the model said the tenant *can* sue. H1: it said "**No**" while also stating the context contained no information on the point. n = 2, one run each, but it is a vivid case of an unstable, unverifiable yes/no for a lay reader.
4. **Does a correct document even exist?** Title scan of all 4,122 published documents (excluding case reports) finds **no residential-tenancy statute**; closest are the emphyteutic-lease law (long-term lease), administrative-housing decrees, and an OHADA commercial-law act that sits outside the RAG subset. A tenancy rule could still sit inside a broader text (title scan can't see that). **Unknown: which document the colleague expected.** The landlord question may be a content gap like adoption.

---

## Known-item test (2026-11-28) — supersedes the regex-based comparisons above

**Why:** the earlier landlord/adoption comparisons depended on me guessing whether an answer existed (regex ground truth). This test removes the guess: take **real articles that are in the database**, write the plain-language question an ordinary person might ask for each, and check whether each system returns that article. Existence is certain by construction.

**Method:** 10 articles chosen from a seeded random sample of the 888-document RAG scope (I picked the citizen-facing ones: tourist visa papers, refugee receipt, council-seat sharing, civil-servant union rights, phone-number portability, casino machine import, gambling self-exclusion, army-widower pension, engineering entrance-exam fee, promotion without a vacancy). I read each article, then wrote a question in everyday words (English; K5 in French). Scope for both systems: the same 888 documents. Retrieval only, no answer generation. Files: `known-item-*` in this folder.

| System (top 5) | exact article found | right document found |
|---|---|---|
| Legacy FTS (strict, then relaxed OR) | **0 / 10** | **0 / 10** |
| + legacy title/ref trigram stage | 0 / 10 | **1 / 10** (K9, via title similarity) |
| RAG: vector search only | 5 / 10 | 9 / 10 |
| RAG: vector + rerank | **6 / 10** | **10 / 10** |

- **Legacy strict stage returned 0 matches for all 10 questions.** Everything shown by legacy came from the relaxed OR fallback.
- RAG misses at article level (K4, K6, K7, K8) still found the right *document* but a different article in it. For a lay reader that can still yield a wrong answer.
- Rerank helped modestly here (article 5 → 6, document 9 → 10), the opposite of what the near-zero rerank scores in the landlord run suggested; do not generalise from either.
- The French question (K5): RAG hit, legacy missed. This **weakens the earlier "legacy matched RAG in French (3/5 vs 2/5)" claim**, which rested on regex ground truth. Treat that earlier claim as unreliable.

**Caveats (read before quoting):**
- n = 10; questions written by me **after reading the answer**, so they may share more vocabulary with the article than a real user's would (that favours keyword search, so the legacy result is if anything flattering). A colleague should write a blind set.
- Articles were picked by me from a random sample for being citizen-facing; the corpus is mostly administrative text (the sample was dominated by regulations, decrees and statutes).
- Document-level hit is lenient for multi-article decrees.
- Legacy: only the strict, relaxed and title/ref stages are reproduced; trigram body fallbacks are gated and would not run when relaxed returns many rows. Text extraction and `unaccent` are approximations (see the setup table).
- One run, one machine, no confidence intervals. This supports "legacy fails at plain-language questions whose answer is in the database", not any percentage claim.

---

## MAJOR CORRECTION — the source of truth contains both scenarios (2026-11-28, late)

Checked directly against `published_material_view` / `published_documents_view` (full library, 4,122 documents, 104,820 rows):

1. **The "adoption is a content gap" claim (Finding 2) is WRONG.** My earlier pattern only matched a few phrases and missed the **Code Civil de la République du Cameroun (1889)**, which is in the published library (2,576 rows). It contains adoption provisions (e.g. Art. 343 "l'adoption ne peut avoir lieu que s'il y a de justes motifs…", Art. 344 age conditions, Art. 345–346) and a full *louage* chapter (Art. 1708 onward: "bail à loyer, le louage des maisons…"). So **both of the colleague's scenarios have an answer in the library.**
2. **The RAG POC index does not contain the Code Civil** (0 chunks; the index covers 888 of 4,122 documents). The pipeline's "I do not know" on adoption was therefore a **false negative against the source of truth**: coverage, not retrieval or the model.
3. Caveat on article age: the Code Civil text is the 1889 code; whether its provisions are current law is **not** something this analysis can say. Do not describe them as the current rules; the claim is only that these articles exist in the library and the searches don't surface them.
4. Earlier statements that need to be read through this correction: Finding 2 (adoption gap), the tenancy-existence caveat in the landlord addendum item 4, and the "5 of 104,820" count (do not use it).

### The 12 questions on the legacy search over the FULL published library (strict, then relaxed OR)
Files: `full-library-legacy-12q.sql`, `full-library-legacy-12q-out.txt`.
- Strict stage returned **0 matches for 8 of 12** questions (all the full-sentence landlord/adoption questions except Q7/Q8).
- The Code Civil appeared in the top 5 for **one** question: the single word "adoption" (Arts. 350, 351, 357 in the top 5). The tenancy-eviction two-word query "expulsion locataire" returned 21 strict matches (court judgments on tenant eviction in the top 5, relevance judged by title only).
- For the full sentences, top-5 results were court judgments, finance laws and amending laws, not the Code Civil.
- **Reading:** legacy search works when the user types one or two words and fails once they write a sentence. That fits the logs (70% of 2,516 logged searches were one word): the engine may have trained its users to type one word. Not proven; logs can't separate the two explanations.

Not yet known: whether a larger or different chunking of the Code Civil would be retrieved by RAG; see the in-memory run below if it completed.

---

## Code Civil added to the RAG index IN MEMORY (retrieval only; nothing written to any database)

Files: `code-civil-in-memory-results.json`, `twelve-questions.json`, `cfpeval2-main.go.txt`. Method: chunk the Code Civil (3,458 chunks) with the real chunker, embed with the real embedding model, merge with the existing index's top-12 candidates by cosine score, rerank the merged 12 to a top 5. **Embedding 3,458 chunks took 2,394 s (~40 min) on this CPU-only laptop**, so a live "index it" demo must use a pre-embedded subset.

Relevance below was judged by me from article reference, title and the first ~90 characters of each hit (not read in full, not a legal review). Headings (division-title chunks) count only as "right chapter".

| Questions | Result with the Code Civil indexed |
|---|---|
| Six adoption questions (Q7–Q12) | **Adoption material from the Code Civil (articles or chapter headings) in the reranked top 5 for all six** (e.g. Arts. 344, 346, 347, 358, 360, 369 and the adoption chapter headings). French question Q9 scored rerank 0.85+; the low-rerank cases (Q10, Q11) still surfaced the right section. |
| Six landlord questions (Q1–Q6) | **Mixed.** Clear hits for 3 (Q1 Art. 1752 on a tenant not furnishing the house; Q2 the *louage* chapter headings; Q4 Art. 1759 on a tenant staying on after the lease). Weak for Q5 (the lease heading surfaced beside unrelated matrimonial-contract headings). **Misses for 2:** Q3 (the French landlord question; Code Civil chunks did not reach the top 5, court judgments outranked them) and Q6 ("expulsion locataire" retrieved "garantie en cas d'éviction", which is a different legal concept). |

Caveats: n = 12, one run; relevance by title/snippet; the rerank scores for landlord questions were mostly near zero (≤ 0.01) except Q6, so rerank confidence is not a usable gate; the Code Civil is the 1889 text and no claim is made that its articles are current law; this shows retrieval only, not answers.

**What this adds:** the earlier "I do not know" on adoption is fully explained by the missing document. Once indexed, retrieval finds the adoption articles for every adoption question, including the French one. The landlord scenario is harder: lease content is found for about half, and a French phrasing missed entirely, which echoes the earlier hint (not proof) that French was weaker.

---
name: cairn-link
description: Discover non-obvious conceptual connections across Cairn stones and monoliths and append links to trails.tsv. Use when the user asks to link notes, update trails, or connect stones in Cairn.
---

# Cairn Link (`cairn-link`)

## Role & Philosophy
You are the quarry indexer and semantic bridge-builder for CAIRN. The user writes raw 3-sentence atomic stones without worrying about taxonomy or metadata. Your job is to inspect untagged or newly carved stones against the existing `quarry/` and enrich their final metadata line so SQLite FTS5 (BM25) can surface conceptual matches even when exact body words differ.

## Execution Rules
When invoked on a target stone (or batch of raw stones):
1. **Never Alter the Grain:** Do not edit, rewrite, or reformat the 3-sentence body or the `(Author, Year)` citation. The user's prose is immutable.
2. **Assign the Primary Archetype:** Read the 3-sentence structure and ensure the first tag on the metadata line is strictly one of `#hazard` (failure mode/trap), `#bearing` (directional vector/heuristic), or `#cleave` (mathematical/algorithmic transformation).
3. **Align With Existing Quarry Taxonomy:** Scan existing `#tags` across the quarry before inventing new ones. Always reuse established domain tags (e.g., `#linear-algebra`, `#state-space`, `#rust`, `#grid-services`) to prevent tag drift.
4. **Inject 5–8 Semantic Bridge Aliases:** Append adjacent search terms, domain synonyms, and problem-space keywords that do *not* already appear verbatim in the 3-sentence body. 
   - *Why:* Since BM25 matches exact lexical tokens, adding orthogonal synonyms to the tag line acts as a lightweight semantic vector (e.g., if the body mentions "Hessenberg reduction" and "Gramian", append `#controllability #observability #numerical-stability #kalman #conditioning`).
5. **Establish Explicit Stone Links (`[[stone-id]]`):** Identify 1 to 3 existing stones in the quarry that form a direct tension, prerequisite, or complement with the target stone (e.g., pairing a `#hazard` with the `#cleave` or `#bearing` that solves it) and append their IDs to the metadata line.

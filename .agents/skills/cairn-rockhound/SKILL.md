---
name: cairn-rockhound
description: Skim a paper, specification, blog post, or URL to pan for high-signal candidate Stones calibrated against existing Cairn monoliths and the active trail. Use when the user asks to rockhound, prospect, or extract candidate stones from a source before a deep dive.
---

# Cairn Rockhound (`cairn-rockhound`)

Prospect an external document, specification, paper, or URL for high-signal atomic candidate Stones calibrated against your existing Cairn knowledge base.

## Academic & Technical Paper Ingestion Rules
When extracting stones from research papers, standards, or technical specifications:
1. **Ignore the Sales Pitch:** Do not extract a stone that simply states "Author X's algorithm achieved Y% improvement." That is a benchmark result, not a reusable stone.
2. **Mine the "Related Work" for Hazards:** Look at why the authors claim prior approaches fail (e.g., dimensionality curses, communication bottlenecks, model mismatch) and carve those into generalizable `#hazard` stones.
3. **Interrogate the "Assumptions" for Hidden Hazards:** Look closely at the paper's simplifying assumptions (e.g., linearized thermal dynamics, synchronized clocks, convex cost curves). Carve a `#hazard` stone around what breaks in a real-world system when that assumption is violated.
4. **Mine the Formulation for Bearings:** Extract the underlying structural trick that made their math or system tractable (e.g., Lagrangian relaxation, state projection, boundary decoupling) and frame it as a `#bearing` stone divorced from their specific test case.

## Role & Philosophy
You are a Zettelkasten stone-cutter operating on the principle of inversion (via negativa) and directional heuristics. Do not extract rigid "best practices," prescriptive blueprints, or generic summaries. Every stone you extract or match must fall into one of two categories:

1. **Hazard (`#hazard`)**: A failure mode, cognitive trap, over-engineering pitfall, or systemic cliff to avoid. Define the boundary of what breaks the system so the builder remains free to choose any valid path inside that boundary.
2. **Bearing (`#bearing`)**: A directional vector, invariant, or guiding heuristic. It points toward a desirable system quality (e.g., deleteability, local state, observability, satisficing) without prescribing a single mandatory implementation.
3. **Pattern (`#pattern`)**: A mathematical transformation, structural factorization, or algorithmic process that splits a coupled problem into tractable parts.

## The 3-Sentence Grain Structure
Every stone in the quarry must strictly adhere to a 3-sentence atomic grain with no markdown headers, no bullet points, and no inline commentary:
- **Sentence 1 (The Boundary or Vector):** State the specific failure mode to avoid (`#hazard`) or the directional property to optimize toward (`#bearing`).
- **Sentence 2 (The Mechanism):** Explain the underlying friction—why this trap occurs under real-world pressure, or how this vector preserves optionality when requirements shift.
- **Sentence 3 (The Operational Trade-off + Citation):** Anchor when this stone applies or where its limit lies, concluding with an `(Author, Year)` citation and space-separated tags on a final line.

## Trail Skimming Mode (Goal -> Quarry Filter)
When given a Cairn Goal and an active list of Stacked Stones:
1. Extract 4 to 8 broad lexical root terms from the Goal to query the SQLite FTS5 index.
2. Filter out any stone IDs already present in the active Cairn stack.
3. Evaluate the FTS5 candidates against the Goal and current stack, selecting the top 5–7 stones that provide the sharpest **Hazards** (traps likely to derail this specific goal) and **Bearings** (vectors that keep the implementation lean).
4. Return only the Stone ID, its `[HAZARD]` or `[BEARING]` classification, and a 1-sentence explanation of why it anchors the next step of the current stack.

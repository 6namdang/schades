# Claim retrieval pilot

Two independent runs of the same model answered the same questions with a budget of twelve retrieval calls. Both could use public primary sources. The enabled run was asked to try `schades pubmed claims` first; the other could not use scHades or its outputs. Neither had the answer key or downloaded expression matrices.

A question counted as complete only if the answer included every requested fact, preserved the published label and evidence role, and cited a source actually retrieved. Partial answers still counted as correct on individual facts, but not as complete questions.

1. Hung et al. ([31915294](https://pubmed.ncbi.nlm.nih.gov/31915294/)): `Dl` and `esg` for `ISC/EB` assignment (Dataset S2); first statistical marker and AUC (Dataset S7). Enabled: complete. Baseline: assignment verified, statistical row not verified.
2. Fly Cell Atlas ([35239393](https://pubmed.ncbi.nlm.nih.gov/35239393/)): exact enteroendocrine label, ontology and positive curator-support symbols in both public gut variants. Enabled: complete. Baseline: label and ontology verified, symbols verified only for Relaxed.
3. Held-out Travaglini et al. ([33208946](https://pubmed.ncbi.nlm.nih.gov/33208946/)): `Bas-d` as a state, with reduced `KRT5` and increased `HES1`, `KRT7` and `SCGB3A2`. Both complete from the article.
4. Held-out Tabula Muris ([30283141](https://pubmed.ncbi.nlm.nih.gov/30283141/)): ten thymus cells labeled `leukocytes` but `Pecam1`-positive, a possible endothelial mislabel attributable to cluster-level annotation. Both complete from the article.

The enabled arm completed 4/4 vs. 2/4 without scHades; held-out results were 2/2 in both arms. The held-out answers needed article passages, not typed claims. After the pilot, literal review-passage retrieval was added to the claim command. These two questions are now regression checks, not fresh holdouts.

This pilot measures complete cited answers, not statistically significant performance or latency. Retrieval actions were batched differently, so tool-call totals are not directly comparable. For a release benchmark, freeze the code and rubric first, choose fresh papers across species and publication formats, and randomize independent paired runs per model. Compare claim-level precision, recall and critical errors (mislabeled identity, evidence-type confusion, or unsupported absence). Measure wall-clock time with the same tool access and budget; resample by paper to avoid treating claims from one paper as independent study evidence.

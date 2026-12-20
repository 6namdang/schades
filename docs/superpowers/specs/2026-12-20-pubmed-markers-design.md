# Retrieve published marker evidence for one paper

An agent should be able to inspect a paper's evidence in one call, without
confusing the genes used to assign cell identity with everything enriched
in a cluster. The agent decides which genes to curate.

## Interface

`schades pubmed markers --pmid 31915294 --cluster "ISC/EB"`

Require one positive PMID. Omit `--cluster` to return every supported
cluster in the paper. Match a whole published label, trimming whitespace;
never split `ISC/EB` into two cell types. Preserve the spelling and case of
labels and genes. No ontology mapping, subtype expansion, cross-paper
aggregation, differential-expression computation or fetching known count
matrices. The same label in explicitly different study contexts (tissue,
condition, technology or analysis) produces separate groups with `context`;
the filter returns all such groups. Keep unscoped evidence separate from
context-specific evidence rather than assigning it to every group.
Existing search and body commands stay unchanged. The Go CLI still runs
without an external language runtime or model.

## Approaches

Tables alone give precise row references but leave the agent to extract
prose. The selected approach also extracts explicit statements with the
supporting sentence. This covers evidence reported only in Results while
leaving unclear associations for review. A gene merely mentioned near a
cluster is not evidence.

## Sources and output

Resolve PMID to PMCID using the existing Entrez client. Use structured
article text, inline tables and article supplements where available through
[PMC's programmatic services](https://pmc.ncbi.nlm.nih.gov/tools/developers/)
including [PMC Cloud](https://pmc.ncbi.nlm.nih.gov/tools/cloud/). Keep
section, paragraph, inline markup and file references. Do not equate GEO
files with article attachments. Support XLSX, CSV and TSV tables. Allow
repeatable `--supplement PATH` for local tables and `--article PATH` for
local JATS XML or plain text when the publisher's files aren't distributed
through those services. Mark local files as user supplied, not independently
verified against a PMID. Reject a conflicting embedded PMID. A supplied
article replaces the remote body. Inspect generically named table files
within limits; skip matrix sheets and files labeled as raw counts.
Limit network time, file sizes and decompressed workbook sizes; do not
execute formulas or follow arbitrary links. Do not persist remote files.

Emit JSON with `pmid`, `pmcid` when known, `sources`, `clusters` and
`review`. Each cluster includes its original `cell_type` and three arrays:

- `identification_markers`: an explicit assignment statement or a column
  such as "markers used for identity".
- `enriched_genes`: genes explicitly described as enriched for that
  population. Flag open-ended lists such as "and so forth" as partial.
- `statistical_markers`: author-reported gene-level differential-expression
  rows linked to a cluster. Preserve source order, contrasts, original
  column names and values, including any fold change, adjusted p-value or
  expression fractions. Do not invent a log base, rescale values, apply
  thresholds or substitute gene-set statistics. Attribute contrasts to
  the explicitly designated target only; send undirected pairs to review.

Keep gene order deterministic and combine duplicate gene references within
an identity or enrichment list without losing citations. Do not collapse
distinct statistical rows. Evidence points to the exact source, section
and sentence or file, sheet, row and column. Only extract unambiguous
gene lists and cluster links, not negations, comparisons with unclear
direction or ambiguous marker columns. Include relevant uncertain passages
or table references under `review`. Preserve alternate surface labels:
for example, `ISC/EBs` in "the ISC/EBs cluster" may match `ISC/EB` only
when the singular is independently established and no distinct plural
label conflicts. Do not apply this rule to gene symbols. The first release
supports recognizable patterns across species, not arbitrary natural
language: explicit identity and enrichment statements with direct gene
lists, labeled cluster/marker columns, and cluster/gene/statistic rows.
Document supported forms and surface unrecognized candidate formats.

Each source reports whether it was read, unavailable, unsupported, failed
or limited, with reasons. Empty arrays mean no supported evidence found in
the sources inspected; they never assert absence in the publication.
Expose incomplete coverage explicitly. Return usable results even when one
source fails. Invalid arguments exit 2; fatal lookup or transport failure
with no usable source exits 1; a resolved record with no accessible material
returns explicit unavailability in JSON. Diagnostics go to stderr.

## Verification

Use reproducible offline fixtures drawn from the structure of
[Hung et al.](https://pmc.ncbi.nlm.nih.gov/articles/PMC6983450/) and an
independent statistical table. Check that Dataset S2's `technology` sheet
assigns `Dl` and `esg` to `ISC/EB`, and that the open-ended Results list
including `Df31`, `mamo`, `Unr`, `Eip75B`, `fs(1)h` and `Blimp-1` remains
separate. Do not assert that this paper provides particular statistical
columns without reading them. Test unrelated labels, ambiguous and negative
sentences, duplicate citations, missing columns, corrupt and inaccessible
attachments, exact filtering and stable output. Compare a live lookup
against the fixtures, reporting access gaps separately. Run Go tests,
vet and cross-platform builds. Parser libraries and internal file layout
are implementation choices.

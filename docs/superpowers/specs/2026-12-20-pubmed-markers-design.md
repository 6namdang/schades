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
The existing body command stays unchanged. Title and keyword search use
field-scoped terms instead of a forced phrase and show the sent and
translated Entrez queries. FlyRNAi discovery keeps unknown-stage specific
studies and lists same-tissue atlas references separately. The Go CLI runs
without an external language runtime or model.

## Approaches

Typed tables give precise row references. The initial implementation
returns supporting prose as rendered passages for the agent to interpret.
A gene merely mentioned near a cluster is not evidence, and the tool does
not automatically infer prose associations.

## Sources and output

Resolve PMID to PMCID using the existing Entrez client. Use structured
article text, inline tables and article supplements where available through
[PMC's programmatic services](https://pmc.ncbi.nlm.nih.gov/tools/developers/)
including [PMC Cloud](https://pmc.ncbi.nlm.nih.gov/tools/cloud/). Keep
section, paragraph, rendered text and file references. Do not equate GEO
files with article attachments. Support XLSX, CSV and TSV tables. Allow
repeatable `--supplement PATH` for local tables and `--article PATH` for
local JATS XML, saved PMC HTML or plain text when the files aren't distributed
through those services. Mark local files as user supplied, not independently
verified against a PMID. Reject a conflicting embedded PMID. A supplied
article replaces the remote body. Inspect generically named table files
within limits; skip matrix sheets and files labeled as raw counts.
Limit network time, file sizes and decompressed workbook sizes; do not
execute formulas or follow arbitrary links. Do not persist remote files.

Emit JSON with `pmid`, `pmcid` when known, `sources`, `clusters` and
`review`. Each cluster includes its original `cell_type` and distinct evidence arrays:

- `identification_markers`: values from explicit assignment columns,
  such as "markers used for identity".
- `enriched_genes`: values in explicitly labeled enrichment columns.
  Flag open-ended lists such as "and so forth" as partial.
- `statistical_markers`: author-reported gene-level differential-expression
  rows linked to a cluster. Preserve source order, contrasts, original
  column names and values, including any fold change, adjusted p-value or
  expression fractions. Do not invent a log base, rescale values, apply
  thresholds or substitute gene-set statistics. Attribute contrasts to
  the explicitly designated target only; send undirected pairs to review.
- `computed_marker_lists`: explicit computed marker lists without
  gene-level statistics, kept separate from statistical rows.

Keep table order and original cells, including published marker lists as
verbatim values. Do not collapse statistical rows. Evidence points to the
exact source, section/paragraph or file, sheet, row and column. Unclear
tables are returned under `review` with a bounded raw preview; a sheet
name is not enough to assign a label. Prose is kept under `passages`
without label reconciliation. The first release supports labeled
cluster/marker columns and cluster/gene/statistic rows across species.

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

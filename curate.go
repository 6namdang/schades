package main

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
)

type panelGene struct {
	Gene      string         `json:"gene"`
	Rank      int            `json:"rank"`
	In        float64        `json:"pct_in"`
	Out       float64        `json:"pct_out"`
	Lists     int            `json:"lists_including_this_one"`
	PeerRanks map[string]int `json:"peer_ranks"`
}
type panels map[string]map[string]panelGene

func readPanels(r io.Reader) (panels, error) {
	c := csv.NewReader(r)
	h, err := c.Read()
	if err != nil {
		return nil, err
	}
	col := map[string]int{}
	for i, k := range h {
		k = strings.TrimSpace(strings.TrimPrefix(k, "\ufeff"))
		if _, ok := col[k]; ok {
			return nil, fmt.Errorf("duplicate column %q", k)
		}
		col[k] = i
	}
	for _, k := range []string{"cluster", "gene", "rank", "pct_in", "pct_out"} {
		if _, ok := col[k]; !ok {
			return nil, fmt.Errorf("missing column %s", k)
		}
	}
	p := panels{}
	for n := 2; ; n++ {
		row, e := c.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			return nil, e
		}
		field := func(k string) string { return strings.TrimSpace(row[col[k]]) }
		id, g := field("cluster"), field("gene")
		rank, a := strconv.Atoi(field("rank"))
		in, b := strconv.ParseFloat(field("pct_in"), 64)
		out, d := strconv.ParseFloat(field("pct_out"), 64)
		if id == "" || g == "" || a != nil || rank < 1 || b != nil || d != nil || !(in >= 0 && in <= 100 && out >= 0 && out <= 100) {
			return nil, fmt.Errorf("invalid marker at record %d (expected positive rank and percentages 0..100)", n)
		}
		if p[id] == nil {
			p[id] = map[string]panelGene{}
		}
		if _, ok := p[id][g]; ok {
			return nil, fmt.Errorf("duplicate %s gene %s", id, g)
		}
		p[id][g] = panelGene{Gene: g, Rank: rank, In: in, Out: out}
	}
	if len(p) == 0 {
		return nil, fmt.Errorf("empty marker table")
	}
	return p, nil
}

type peerPanel struct {
	ID         string  `json:"cluster"`
	Shared     int     `json:"shared_genes"`
	Similarity float64 `json:"jaccard"`
}
type panelReview struct {
	Contrasts []evidenceContrast                  `json:"label_overlap"`
	Cluster   string                              `json:"cluster"`
	Peers     []peerPanel                         `json:"peers"`
	Shared    []panelGene                         `json:"shared_with_peers"`
	Distinct  []panelGene                         `json:"outside_peer_lists"`
	Evidence  map[string]map[string][]markerClaim `json:"claims_by_label_then_gene"`
}

func reviewPanel(p panels, id string, counts map[string]int, claims []markerClaim) panelReview {
	genes := p[id]
	result := panelReview{Cluster: id, Peers: []peerPanel{}, Shared: []panelGene{}, Distinct: []panelGene{}, Evidence: map[string]map[string][]markerClaim{}}
	for other, list := range p {
		if other == id {
			continue
		}
		common := 0
		for g := range genes {
			if _, ok := list[g]; ok {
				common++
			}
		}
		if common > 0 {
			result.Peers = append(result.Peers, peerPanel{other, common, float64(common) / float64(len(list)+len(genes)-common)})
		}
	}
	slices.SortFunc(result.Peers, func(a, b peerPanel) int {
		return cmp.Or(cmp.Compare(b.Similarity, a.Similarity), cmp.Compare(a.ID, b.ID))
	})
	result.Peers = result.Peers[:min(3, len(result.Peers))]
	for g, m := range genes {
		m.Lists = counts[g]
		m.PeerRanks = map[string]int{}
		for _, peer := range result.Peers {
			if x, ok := p[peer.ID][g]; ok {
				m.PeerRanks[peer.ID] = x.Rank
			}
		}
		if len(m.PeerRanks) > 0 {
			result.Shared = append(result.Shared, m)
		} else {
			result.Distinct = append(result.Distinct, m)
		}
	}
	// Preserve the input rank as a soft prior. Penalize broadly recurring
	// genes for discrimination only; they can still support lineage.
	score := func(m panelGene) float64 { return (m.In - m.Out) / math.Sqrt(float64(m.Rank)) }
	order := func(a, b panelGene) int {
		return cmp.Or(cmp.Compare(score(b), score(a)), cmp.Compare(a.Rank, b.Rank), cmp.Compare(a.Gene, b.Gene))
	}
	slices.SortFunc(result.Shared, order)
	slices.SortFunc(result.Distinct, func(a, b panelGene) int {
		adjusted := func(m panelGene) float64 { return max(0, score(m)) / math.Sqrt(float64(m.Lists)) }
		return cmp.Or(cmp.Compare(adjusted(b), adjusted(a)), order(a, b))
	})
	for _, cl := range claims {
		key := cl.Gene
		if _, ok := genes[key]; !ok {
			key = cl.GeneID
			if _, ok := genes[key]; !ok {
				continue
			}
		}
		if result.Evidence[cl.CellType] == nil {
			result.Evidence[cl.CellType] = map[string][]markerClaim{}
		}
		byGene := result.Evidence[cl.CellType]
		byGene[key] = append(byGene[key], cl)
	}
	result.Contrasts = contrastClaims(result)
	return result
}

const reviewGuide = "Label overlap counts only supplied claims, not biological specificity or confidence. Review shared genes for lineage and outside_peer_lists for subtype. Missing from a ranked list does not mean absent. Check positive pct_in minus pct_out and inspect peers for mixed signals. Look up missing evidence with pubmed claims or drscdb gene. Check species, tissue, direction and source for each gene. Compare the closest alternative explicitly. Choose one most specific supported cell_type. Keep region, uncertainty and alternatives separate unless anatomy defines the supported type. Retain only input genes with cited positive evidence for that identity. If unsupported use unknown and no markers."

func curateWithClient(ctx context.Context, client geoClient, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("curate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	path := fs.String("markers", "", "")
	cluster := fs.String("cluster", "", "")
	var files, pmids []string
	brain := fs.Bool("fly-brain", false, "include reviewed adult Drosophila brain markers")
	label := fs.String("panel-label", "", "")
	fs.Func("pmid", "", func(s string) error { pmids = append(pmids, s); return nil })
	fs.Func("claims", "", func(s string) error { files = append(files, s); return nil })
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *path == "" || fs.NArg() != 0 {
		return fmt.Errorf("use curate --markers FILE.csv [--cluster ID] [--claims FILE.json ...]")
	}
	f, err := os.Open(*path)
	if err != nil {
		return err
	}
	defer f.Close()
	p, err := readPanels(f)
	if err != nil {
		return err
	}
	if *cluster != "" && p[*cluster] == nil {
		return fmt.Errorf("unknown cluster %q", *cluster)
	}
	if *label != "" && *cluster == "" {
		return fmt.Errorf("--panel-label requires --cluster")
	}
	var claims []markerClaim
	var bundles []claimBundle
	if *brain {
		bundles = append(bundles, adultFlyBrain())
	}
	warnings := []string{}
	studies := []claimStudy{}
	seen := map[string]bool{}
	for _, file := range files {
		data, e := os.ReadFile(file)
		if e != nil {
			return e
		}
		var bundle claimBundle
		if e = json.Unmarshal(data, &bundle); e != nil {
			return fmt.Errorf("%s: %w", file, e)
		}
		if bundle.SchemaVersion != "1" || bundle.Claims == nil {
			return fmt.Errorf("%s: expected pubmed claims JSON", file)
		}
		bundles = append(bundles, bundle)
	}
	if len(pmids) > 0 {
		b, e := retrievePanels(ctx, client, pmids)
		if e != nil {
			return e
		}
		bundles = append(bundles, b)
	}
	for _, bundle := range bundles {
		studies = append(studies, bundle.Studies...)
		if bundle.NextOffset != nil {
			warnings = append(warnings, fmt.Sprintf("Claims page ends at offset %d. Check remaining pages.", *bundle.NextOffset))
		}
		for _, cl := range bundle.Claims {
			if cl.ID == "" || cl.PMID == "" || cl.CellType == "" || (cl.Gene == "" && cl.GeneID == "") {
				return fmt.Errorf("%s: incomplete claim", cl.ID)
			}
			if strings.HasPrefix(cl.ID, "sha256:") {
				copy := cl
				copy.ID = ""
				if finalizeClaim(copy).ID != cl.ID {
					return fmt.Errorf("claim content mismatch %s", cl.ID)
				}
			}
			if seen[cl.ID] {
				continue
			}
			seen[cl.ID] = true
			switch cl.Kind {
			case claimIdentification, claimEnriched, claimStatistical, claimComputed, claimCuratorSupport:
				if !cl.Partial && positiveClaim(cl) {
					claims = append(claims, cl)
				}
			}
		}
	}
	slices.SortFunc(claims, func(a, b markerClaim) int { return cmp.Compare(a.ID, b.ID) })
	counts := map[string]int{}
	ids := []string{}
	for id, list := range p {
		for g := range list {
			counts[g]++
		}
		if *cluster == "" || *cluster == id {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	reviews := []panelReview{}
	for _, id := range ids {
		reviews = append(reviews, reviewPanel(p, id, counts, claims))
	}
	result := map[string]any{"instructions": reviewGuide, "clusters_compared": len(p), "reviews": reviews, "studies": studies, "warnings": warnings}
	if *label != "" {
		panel := shortlist(reviews[0], *label)
		result["panel_label"] = *label
		result["candidate_markers"] = panel
		if len(panel) < 3 {
			result["warnings"] = append(warnings, "Fewer than three cited candidates. Retrieve more evidence or abstain.")
		}
	}
	return json.NewEncoder(out).Encode(result)
}

type evidenceContrast struct {
	Label  string   `json:"label"`
	Unique []string `json:"only_this_label"`
	Shared []string `json:"also_other_labels"`
	PMIDs  []string `json:"pmids"`
}

// Count distinct genes, not passages. Exclusivity is local to supplied claims.
func contrastClaims(r panelReview) []evidenceContrast {
	hits := map[string]int{}
	for _, byGene := range r.Evidence {
		for g := range byGene {
			hits[g]++
		}
	}
	rows := []evidenceContrast{}
	for label, byGene := range r.Evidence {
		row := evidenceContrast{Label: label, Unique: []string{}, Shared: []string{}}
		for g, claims := range byGene {
			if hits[g] == 1 {
				row.Unique = append(row.Unique, g)
			} else {
				row.Shared = append(row.Shared, g)
			}
			for _, c := range claims {
				row.PMIDs = append(row.PMIDs, c.PMID)
			}
		}
		slices.Sort(row.PMIDs)
		row.PMIDs = slices.Compact(row.PMIDs)
		slices.Sort(row.Unique)
		slices.Sort(row.Shared)
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b evidenceContrast) int {
		return cmp.Or(cmp.Compare(len(b.Unique)+len(b.Shared), len(a.Unique)+len(a.Shared)), cmp.Compare(a.Label, b.Label))
	})
	return rows
}

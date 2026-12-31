package main

import "strings"

// Davie et al. Figure 1E, verified against the page image, not PDF reading
// order (which interleaves columns). Preserve the authors' compound labels.
func adultFlyBrain() claimBundle {
	const pmid = "29909982"
	const url = "https://konstantinides-lab.com/wp-content/uploads/2021/10/14_Davie.pdf#page=3"
	const digest = "9f60688d575654f18f6207afd306be131bf56ea8312bd02ac616e429319f8e62"
	const source = "davie-2018-fig1e"
	const panel = "Figure 1E"
	groups := []struct{ region, label, genes string }{
		{"central brain", "OPN: adPN/lPN", "otp hth Oaz acj6 C15 tnc kn"},
		{"central brain", "Poxn", "CG14687 Poxn Dh31 Gad1 grn HLH3B Dr Sox21b"},
		{"central brain", "DN1", "CNMa cry Dh31 Clk CR45566 Pdfr gl"},
		{"central brain", "Clock", "Pdf CG17777 CG18599 tim vri Clk cry Dh44 Nplp1"},
		{"optic lobe", "Dm8/Tm5c", "CG2016 CG33777 CG5910 otk2 CR43856 Sulf1 ort"},
		{"optic lobe", "T1", "Eaat1 CG14274 hbn Crz GILT1 orb ome Awh"},
		{"optic lobe", "Tm1/TmY8", "Pka-C3 CG2016 Tk CG14340 CG42458 Drgx"},
		{"optic lobe", "T4/T5", "CG14340 CNMaR acj6 Drgx Lim1 SiaT Scp2"},
		{"optic lobe", "Pm1/Pm2", "Hmx svp hth Lim3"},
		{"optic lobe", "Pm3", "AstA CG10257 Vsx2 Vsx1 Lim3"},
		{"optic lobe", "C2/C3", "CG14989 Gad1 Ets65A hbn CG13698 Dll"},
		{"optic lobe", "Mi1", "sosie Pka-C3 Mmp2 Tk bsh CG2016"},
	}
	b := claimBundle{SchemaVersion: "1", Ruleset: claimRulesetVersion, Studies: []claimStudy{{
		PMID: pmid, Title: "A Single-Cell Transcriptome Atlas of the Aging Drosophila Brain", Coverage: "partial",
		Sources:  []markerSource{{ID: source, Kind: "figure", Origin: "embedded", Label: panel, URL: url, SHA256: digest, Status: "read"}},
		Warnings: []string{"Adult Drosophila melanogaster brain only. Representative Seurat markers from Figure 1E, not the full Table S3. Compare multiple genes and check competing groups."},
	}}}
	for _, g := range groups {
		for _, gene := range strings.Fields(g.genes) {
			b.Claims = append(b.Claims, finalizeClaim(markerClaim{PMID: pmid, CellType: g.label, Gene: gene, Kind: claimComputed,
				Context:  map[string]string{"species": "Drosophila melanogaster", "stage": "adult", "tissue": "brain", "region": g.region},
				Evidence: claimEvidence{SourceID: source, URL: url, SHA256: digest, Anchor: panel, Field: g.label, Quote: gene}}))
		}
	}
	b.Total = len(b.Claims)
	return b
}

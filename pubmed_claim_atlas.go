package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

type atlasClaimBinding struct {
	Project, Label, Tissue, Variant string
	ProjectID, Annotation, Category int
}

func reviewedAtlasAnnotations(pmid string) []atlasClaimBinding {
	if pmid != flyAtlasPMID {
		return nil
	}
	return []atlasClaimBinding{
		{Project: "vx399w", ProjectID: 9562, Annotation: 468753, Category: 15,
			Label: "enteroendocrine cell", Tissue: "gut", Variant: "10x Stringent"},
		{Project: "vx81yd", ProjectID: 9580, Annotation: 470240, Category: 15,
			Label: "enteroendocrine cell", Tissue: "gut", Variant: "10x Relaxed"},
	}
}

func (c geoClient) atlasClaims(ctx context.Context, study *claimStudy, q claimQuery) []markerClaim {
	if c.atlas == "" || (q.Kind != "" && q.Kind != claimCuratorSupport) {
		return nil
	}
	var claims []markerClaim
	for _, entry := range reviewedAtlasAnnotations(study.PMID) {
		if q.Cluster != "" && q.Cluster != entry.Label ||
			q.Tissue != "" && literatureCompare("tissue", q.Tissue, entry.Tissue) != "match" {
			continue
		}
		params := url.Values{
			"annot_id": {strconv.Itoa(entry.Annotation)},
			"cat_idx":  {strconv.Itoa(entry.Category)},
			"cat_name": {entry.Label},
		}
		address := strings.TrimRight(c.atlas, "/") + "/projects/" + entry.Project + "/get_annot_info?" + params.Encode()
		source := markerSource{
			ID: fmt.Sprintf("s%d", len(study.Sources)+1), Kind: "curator_annotation", Origin: "fly_cell_atlas_asap",
			Name: entry.Project, Label: entry.Variant + " / " + entry.Label, URL: address,
		}
		raw, err := c.getMarkerFile(ctx, address, 2<<20)
		source.finish(raw, err)
		if err == nil {
			var rows []markerClaim
			rows, err = atlasAnnotationClaims(study.PMID, entry, source, raw)
			if err == nil && len(rows) == 0 {
				source.Status, source.Reason = "unavailable", "no active consensus curator genes in this tissue/category"
			} else if err == nil {
				claims = append(claims, rows...)
			} else {
				source.finish(raw, err)
			}
		}
		study.Sources = append(study.Sources, source)
	}
	return claims
}

type atlasAnnotationGene struct {
	Symbol    string `json:"symbol"`
	EnsemblID string `json:"ensembl_id"` // the field holds FBgn IDs for these Fly Cell Atlas projects
}

func atlasAnnotationClaims(pmid string, entry atlasClaimBinding, source markerSource, raw []byte) ([]markerClaim, error) {
	var result struct {
		Annotation int    `json:"annot_id"`
		Category   int    `json:"cat_idx"`
		Label      string `json:"cat_name"`
		Project    int    `json:"project_id"`
		Bookmark   string `json:"bookmark_status"`
		Records    []struct {
			Label     string `json:"name"`
			Origin    string `json:"origin"`
			Comment   string `json:"comment"`
			Obsolete  *bool  `json:"obsolete"`
			ProjectID int    `json:"project_id"`
			Project   struct {
				Key string `json:"key"`
			} `json:"project"`
			Ontologies []struct {
				Identifier string `json:"identifier"`
			} `json:"cell_ontology_terms"`
			Up   []atlasAnnotationGene `json:"up_genes"`
			Down []atlasAnnotationGene `json:"down_genes"`
		} `json:"clas"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, err
	}
	if result.Project != entry.ProjectID || result.Annotation != entry.Annotation ||
		result.Category != entry.Category || result.Label != entry.Label {
		return nil, errors.New("Fly Cell Atlas record does not match the reviewed project and category")
	}
	if result.Bookmark != "consensus" {
		return nil, nil
	}
	var claims []markerClaim
	for i, row := range result.Records {
		const manual = "SCope manual"
		tissue, _, _ := strings.Cut(strings.TrimPrefix(row.Comment, "Tissues: "), ".")
		if row.Obsolete == nil || *row.Obsolete || row.Label != entry.Label || row.Origin != manual ||
			row.Project.Key != entry.Project || row.ProjectID != entry.ProjectID ||
			!strings.HasPrefix(row.Comment, "Tissues: ") || literatureCompare("tissue", entry.Tissue, tissue) != "match" {
			continue
		}
		ontology := ""
		if len(row.Ontologies) == 1 {
			ontology = row.Ontologies[0].Identifier
		}
		context := map[string]string{"tissue": tissue, "project": entry.Project, "atlas_variant": entry.Variant}
		for _, group := range []struct {
			genes           []atlasAnnotationGene
			field, relation string
		}{{row.Up, "up_genes", "up"}, {row.Down, "down_genes", "down"}} {
			for j, gene := range group.genes {
				symbols := claimGenes(gene.Symbol, false)
				if len(symbols) != 1 {
					continue
				}
				claims = append(claims, finalizeClaim(markerClaim{
					PMID: pmid, CellType: row.Label, Ontology: ontology, Gene: symbols[0], GeneID: gene.EnsemblID,
					Kind: claimCuratorSupport, Relation: group.relation, Context: context,
					Evidence: claimEvidence{
						SourceID: source.ID, URL: source.URL, SHA256: source.SHA256,
						Field: fmt.Sprintf("clas[%d].%s[%d].symbol", i, group.field, j), Quote: gene.Symbol,
					},
				}))
			}
		}
	}
	return claims, nil
}

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"strings"
)

type bioStudiesFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Type string `json:"type"`
}

type bioStudiesSection struct {
	Files       []bioStudiesFile    `json:"files"`
	Subsections []bioStudiesSection `json:"subsections"`
}

// BioStudies indexes Europe PMC supplements even for some articles without
// objects in PMC Cloud. Use only its accession-scoped inventory and file host.
func (c geoClient) markerBioStudies(ctx context.Context, p *markerPacket, add func(markerSource, int64)) {
	if c.bioStudies == "" || c.bioStudiesFTP == "" || p.PMCID == "" || ctx.Err() != nil {
		return
	}
	acc := "S-E" + p.PMCID
	address := strings.TrimRight(c.bioStudies, "/") + "/" + acc
	var study struct {
		Accession string            `json:"accno"`
		Section   bioStudiesSection `json:"section"`
	}
	i := p.source(markerSource{Kind: "supplement_inventory", Origin: "biostudies", Name: acc, URL: address})
	raw, err := c.getMarkerFile(ctx, address, 2<<20)
	if err == nil {
		err = json.Unmarshal(raw, &study)
		if err == nil && study.Accession != acc {
			err = errors.New("BioStudies accession does not match the linked PMC article")
		}
	}
	p.Sources[i].finish(raw, err)
	if err != nil {
		return
	}
	var files []bioStudiesFile
	var visit func(bioStudiesSection)
	visit = func(s bioStudiesSection) {
		files = append(files, s.Files...)
		for _, child := range s.Subsections {
			visit(child)
		}
	}
	visit(study.Section)
	if len(files) == 0 {
		p.Sources[i].Status, p.Sources[i].Reason = "unavailable", "BioStudies inventory contains no files"
		return
	}
	var info struct {
		RelativePath string `json:"relPath"`
		// Some accessions have private submissions. Never follow alternate
		// endpoints or request credentials.
		Public bool `json:"isPublic"`
	}
	j := p.source(markerSource{Kind: "supplement_location", Origin: "biostudies", Name: acc, URL: address + "/info"})
	raw, err = c.getMarkerFile(ctx, address+"/info", 2<<20)
	if err == nil {
		err = json.Unmarshal(raw, &info)
		if err == nil && (!info.Public || !validMarkerPath(info.RelativePath) ||
			!strings.HasPrefix(info.RelativePath, "S-EPMC/") || path.Base(info.RelativePath) != acc) {
			err = errors.New("BioStudies did not provide a public location scoped to the article")
		}
	}
	p.Sources[j].finish(raw, err)
	if err != nil {
		return
	}
	seen := map[string]bool{}
	for _, file := range files {
		if file.Type != "file" || !validMarkerPath(file.Path) || file.Size < 0 || seen[file.Path] {
			continue
		}
		seen[file.Path] = true
		target := (&url.URL{Path: "/" + info.RelativePath + "/Files/" + file.Path}).EscapedPath()
		add(markerSource{Kind: "supplement", Origin: "biostudies", Name: path.Base(file.Path),
			URL: strings.TrimRight(c.bioStudiesFTP, "/") + target}, file.Size)
	}
}

package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

type panelSupport struct {
	Gene     string   `json:"gene"`
	ClaimIDs []string `json:"claim_ids"`
	PMIDs    []string `json:"pmids"`
}

func positiveClaim(c markerClaim) bool {
	for key, value := range c.Values {
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "logfc", "log2fc", "avg_logfc", "avg_log2fc", "avg log fc", "avg_diff":
			v, e := strconv.ParseFloat(strings.TrimSpace(value), 64)
			if e != nil || !(v > 0) {
				return false
			}
		case "direction":
			if !strings.EqualFold(strings.TrimSpace(value), "up") {
				return false
			}
		}
	}
	return !strings.Contains(strings.ToLower(c.Relation), "negative") && !strings.Contains(strings.ToLower(c.Relation), "downregulat")
}

// Build a shortlist for a reviewer-selected literal source label. Independent
// PMIDs outrank repeated mentions. No inferred synonym or parent expansion.
func shortlist(r panelReview, label string) []panelSupport {
	out := []panelSupport{}
	for _, group := range [][]panelGene{r.Distinct, r.Shared} {
		for _, g := range group {
			if g.In <= g.Out {
				continue
			}
			s := panelSupport{Gene: g.Gene}
			for _, c := range r.Evidence[label][g.Gene] {
				if c.Evidence.URL == "" || c.Evidence.SHA256 == "" {
					continue
				}
				s.PMIDs = append(s.PMIDs, c.PMID)
				s.ClaimIDs = append(s.ClaimIDs, c.ID)
			}
			if len(s.ClaimIDs) == 0 {
				continue
			}
			slices.Sort(s.PMIDs)
			s.PMIDs = slices.Compact(s.PMIDs)
			slices.Sort(s.ClaimIDs)
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b panelSupport) int { return cmp.Compare(len(b.PMIDs), len(a.PMIDs)) })
	return out[:min(10, len(out))]
}

func retrievePanels(ctx context.Context, c geoClient, ids []string) (claimBundle, error) {
	for _, id := range ids {
		if !pubmedID.MatchString(id) {
			return claimBundle{}, fmt.Errorf("invalid PMID %q", id)
		}
	}
	if len(ids) > 10 {
		return claimBundle{}, fmt.Errorf("at most 10 PMIDs")
	}
	slices.Sort(ids)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	b := c.pubmedClaims(ctx, claimQuery{PMIDs: slices.Compact(ids), Limit: int(^uint(0) >> 1)})
	return b, ctx.Err()
}

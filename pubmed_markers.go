package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const markerFileLimit = 16 << 20
const markerDownloadLimit = 64 << 20
const markerDecodeLimit = 96 << 20
const markerMaxAttachments = 48

var errMarkerLimit = errors.New("marker evidence limit exceeded")
var markerGSE = regexp.MustCompile(`\bGSE[1-9][0-9]*\b`)
var markerMatrix = regexp.MustCompile(`(?i)\b(raw.counts?|count.matrix|expression.matrix|gene.by.cell|counts?)\b`)

type markerPacket struct {
	PMID         string          `json:"pmid"`
	PMCID        string          `json:"pmcid,omitempty"`
	Title        string          `json:"title,omitempty"`
	Cluster      string          `json:"cluster_filter,omitempty"`
	Coverage     string          `json:"coverage"`
	Sources      []markerSource  `json:"sources"`
	Passages     []markerPassage `json:"passages"`
	Clusters     []markerCluster `json:"clusters"`
	Review       []markerReview  `json:"review"`
	GEO          []markerPointer `json:"geo_accessions"`
	reviewRows   int
	observeTable func(string, markerTable)
}

type markerPointer struct {
	Accession string   `json:"accession"`
	URL       string   `json:"url"`
	Sources   []string `json:"source_ids"`
}

type markerSource struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Origin string `json:"origin"`
	Name   string `json:"name,omitempty"`
	Label  string `json:"label,omitempty"`
	URL    string `json:"source_url,omitempty"`
	Href   string `json:"published_href,omitempty"`
	Path   string `json:"local_path,omitempty"`
	Member string `json:"archive_member,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

func (p *markerPacket) source(s markerSource) int {
	i := len(p.Sources)
	s.ID = fmt.Sprintf("s%d", i+1)
	p.Sources = append(p.Sources, s)
	return i
}

func (p *markerPacket) addGEO(accession, source string) {
	for i := range p.GEO {
		row := &p.GEO[i]
		if row.Accession == accession {
			for _, id := range row.Sources {
				if id == source {
					return
				}
			}
			row.Sources = append(row.Sources, source)
			return
		}
	}
	p.GEO = append(p.GEO, markerPointer{
		accession, geoViewer + accession, []string{source},
	})
}

func runPubMedMarkers(ctx context.Context, args []string, out io.Writer, client geoClient, fail func(int, error) int) int {
	flags := flag.NewFlagSet("pubmed markers", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	pmid := flags.String("pmid", "", "PubMed ID")
	cluster := flags.String("cluster", "", "exact published cell-type label")
	article := flags.String("article", "", "local JATS XML, saved PMC HTML, or UTF-8 text")
	reviewRows := flags.Int("review-rows", 200, "maximum raw rows per unclassified table (0 for metadata only)")
	var supplements []string
	flags.Func("supplement", "local XLSX, CSV, TSV or ZIP; repeatable", func(value string) error {
		if strings.TrimSpace(value) == "" || len(supplements) >= markerMaxAttachments {
			return errors.New("expected a nonempty supplement path (maximum 48)")
		}
		supplements = append(supplements, value)
		return nil
	})
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, geoUsage)
			return 0
		}
		return fail(2, err)
	}
	blank := false
	flags.Visit(func(f *flag.Flag) {
		blank = blank || ((f.Name == "cluster" || f.Name == "article") && strings.TrimSpace(f.Value.String()) == "")
	})
	id, label := strings.TrimSpace(*pmid), strings.TrimSpace(*cluster)
	if !pubmedID.MatchString(id) || flags.NArg() != 0 || blank || *reviewRows < 0 || *reviewRows > markerMaxRows {
		return fail(2, errors.New("expected pubmed markers --pmid ID [--cluster LABEL] [--article PATH] [--supplement PATH ...] [--review-rows 0–25000]"))
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	packet, err := client.pubmedMarkers(ctx, id, label, *article, supplements, *reviewRows)
	if err != nil {
		return fail(1, err)
	}
	if err := json.NewEncoder(out).Encode(packet); err != nil {
		return fail(1, err)
	}
	return 0
}

func (c geoClient) pubmedMarkers(ctx context.Context, pmid, cluster, localArticle string, localSupplements []string, reviewRows int) (*markerPacket, error) {
	return c.buildMarkerPacket(ctx, pmid, cluster, localArticle, localSupplements, reviewRows, true, nil)
}

func (c geoClient) buildMarkerPacket(ctx context.Context, pmid, cluster, localArticle string, localSupplements []string, reviewRows int, linkGEO bool, observeTable func(string, markerTable)) (*markerPacket, error) {
	p := &markerPacket{
		PMID: pmid, Cluster: cluster, Coverage: "partial", Sources: []markerSource{},
		Passages: []markerPassage{}, Clusters: []markerCluster{}, Review: []markerReview{}, GEO: []markerPointer{}, reviewRows: reviewRows,
		observeTable: observeTable,
	}
	i := p.source(markerSource{Kind: "abstract", Origin: "pubmed", URL: "https://pubmed.ncbi.nlm.nih.gov/" + pmid + "/"})
	abstractXML, abstractErr := c.entrezXML(ctx, "efetch.fcgi", url.Values{"db": {"pubmed"}, "id": {pmid}, "rettype": {"abstract"}, "retmode": {"xml"}})
	var abstract markerArticle
	if abstractErr == nil {
		abstract, abstractErr = parseMarkerAbstract(abstractXML, pmid, p.Sources[i].ID)
	}
	p.Sources[i].finish(abstractXML, abstractErr)
	if abstractErr == nil && len(abstract.passages) == 0 {
		p.Sources[i].Status, p.Sources[i].Reason = "unavailable", "PubMed record contains no abstract"
	}
	p.Title, p.Passages = abstract.title, append(p.Passages, abstract.passages...)
	id, pmcErr := c.pubmedPMCID(ctx, pmid)
	if pmcErr == nil && id != "" {
		if pubmedID.MatchString(id) {
			p.PMCID = "PMC" + id
		} else {
			pmcErr = errors.New("invalid linked PMC ID")
		}
	}
	if p.PMCID == "" {
		i := p.source(markerSource{Kind: "article_lookup", Origin: "pubmed", URL: "https://pubmed.ncbi.nlm.nih.gov/" + pmid + "/"})
		p.Sources[i].finish(nil, pmcErr)
		if pmcErr == nil {
			p.Sources[i].Status, p.Sources[i].Reason = "unavailable", "no linked PMC ID"
		}
	}
	var local markerArticle
	if localArticle != "" {
		i := p.source(markerSource{Kind: "article", Origin: "user_supplied", Path: localArticle, Name: filepath.Base(localArticle)})
		data, err := readLocalMarkerFile(localArticle)
		if err == nil {
			switch strings.ToLower(filepath.Ext(localArticle)) {
			case ".xml":
				local, err = parseMarkerArticle(data, p.Sources[i].ID)
			case ".html", ".htm":
				local, err = markerHTMLArticle(data, p.Sources[i].ID)
			case ".txt":
				local, err = markerPlainArticle(data, p.Sources[i].ID)
			default:
				err = errors.New("local article must be .xml, .html or .txt")
			}
			if err == nil && (local.pmid != "" && local.pmid != pmid || local.pmcid != "" && p.PMCID != "" && local.pmcid != p.PMCID) {
				return nil, errors.New("local article identifiers do not match the requested paper")
			}
		}
		p.Sources[i].finish(data, err)
		p.addArticle(i, local)
	}
	var cloud markerCloud
	if p.PMCID != "" {
		cloud = c.markerCloudInventory(ctx, p)
		if localArticle == "" {
			local = c.remoteMarkerArticle(ctx, p, id, cloud)
		}
	}
	c.markerSupplements(ctx, p, cloud, local.attachments, localSupplements)
	if linkGEO {
		c.markerGEOLinks(ctx, p)
	}
	for _, passage := range p.Passages {
		for _, accession := range markerGSE.FindAllString(passage.Text, -1) {
			p.addGEO(accession, passage.Source)
		}
	}
	if abstractErr != nil && p.PMCID == "" && len(p.Passages) == 0 && len(p.Clusters) == 0 && len(p.Review) == 0 {
		return nil, abstractErr
	}
	if len(p.Passages) == 0 && len(p.Clusters) == 0 && len(p.Review) == 0 {
		p.Coverage = "unavailable"
	}
	return p, nil
}

func (p *markerPacket) addArticle(index int, article markerArticle) {
	s := &p.Sources[index]
	if s.Status == "read" && len(article.passages) == 0 && len(article.tables) == 0 {
		s.Status, s.Reason = "unavailable", "source contains no structured article body"
	}
	if article.title != "" {
		p.Title = article.title
	}
	p.Passages = append(p.Passages, article.passages...)
	for _, table := range article.tables {
		p.addTable(s.ID, table)
	}
}

func (c geoClient) remoteMarkerArticle(ctx context.Context, p *markerPacket, pmcNumericID string, cloud markerCloud) markerArticle {
	page := strings.TrimRight(c.pmc, "/") + "/articles/" + p.PMCID + "/"
	var metadata markerArticle
	accept := func(i int, data []byte, err error, html bool) bool {
		var article markerArticle
		if err == nil {
			if html {
				article, err = markerHTMLArticle(data, p.Sources[i].ID)
				if err == nil && article.pmid == "" && article.pmcid == "" {
					err = errors.New("PMC HTML contains no article identifiers")
				}
			} else {
				article, err = parseMarkerArticle(data, p.Sources[i].ID)
			}
			if err == nil && ((article.pmid != "" && article.pmid != p.PMID) || (article.pmcid != "" && article.pmcid != p.PMCID)) {
				err = errors.New("article identifiers do not match the requested paper")
				article = markerArticle{}
			}
		}
		p.Sources[i].finish(data, err)
		if err == nil {
			metadata.attachments = append(metadata.attachments, article.attachments...)
			p.addArticle(i, article)
		}
		return p.Sources[i].Status == "read"
	}
	if cloud.article != "" {
		address := cloud.url(cloud.article)
		i := p.source(markerSource{Kind: "article", Origin: "pmc_cloud", URL: address, Name: path.Base(cloud.article)})
		data, err := c.getMarkerFile(ctx, address, markerFileLimit)
		if accept(i, data, err, false) {
			return metadata
		}
	}
	query := url.Values{"db": {"pmc"}, "id": {pmcNumericID}, "retmode": {"xml"}}
	i := p.source(markerSource{Kind: "article", Origin: "pmc_eutils", URL: c.eutils + "/efetch.fcgi?" + query.Encode(), Href: page})
	data, err := c.entrezXML(ctx, "efetch.fcgi", query)
	if accept(i, data, err, false) || c.pmc == "" {
		return metadata
	}
	i = p.source(markerSource{Kind: "article", Origin: "pmc_html", URL: page})
	data, err = c.getMarkerFile(ctx, page, markerFileLimit)
	accept(i, data, err, true)
	return metadata
}

func (c geoClient) markerGEOLinks(ctx context.Context, p *markerPacket) {
	i := p.source(markerSource{
		Kind: "geo_links", Origin: "pubmed", URL: c.eutils + "/elink.fcgi?" +
			url.Values{"dbfrom": {"pubmed"}, "db": {"gds"}, "id": {p.PMID}}.Encode(),
	})
	links, err := c.pubmedGEOLinks(ctx, []string{p.PMID})
	if err == nil && len(links[p.PMID]) > 0 {
		var rows []geoSummary
		rows, err = c.summaries(ctx, links[p.PMID])
		for _, row := range rows {
			if geoAccession.MatchString(row.Accession) {
				p.addGEO(row.Accession, p.Sources[i].ID)
			}
		}
	}
	p.Sources[i].finish(nil, err)
}

type markerCloudObject struct {
	Key  string `xml:"Key"`
	Size int64  `xml:"Size"`
}

type markerCloud struct {
	base, article string
	files         []markerCloudObject
}

func (cloud markerCloud) url(key string) string {
	return cloud.base + (&url.URL{Path: "/" + key}).EscapedPath()
}

func (c geoClient) markerCloudInventory(ctx context.Context, p *markerPacket) markerCloud {
	cloud := markerCloud{base: strings.TrimRight(c.pmcCloud, "/")}
	if cloud.base == "" {
		return cloud
	}
	address := cloud.base + "/?" + url.Values{"list-type": {"2"}, "prefix": {p.PMCID + "."}}.Encode()
	i := p.source(markerSource{Kind: "supplement_inventory", Origin: "pmc_cloud", URL: address})
	data, err := c.getMarkerFile(ctx, address, 2<<20)
	var inventory struct {
		XMLName   xml.Name            `xml:"ListBucketResult"`
		Truncated bool                `xml:"IsTruncated"`
		Contents  []markerCloudObject `xml:"Contents"`
	}
	if err == nil {
		err = xml.Unmarshal(data, &inventory)
	}
	p.Sources[i].finish(data, err)
	if err != nil {
		return cloud
	}
	version := -1
	for _, obj := range inventory.Contents {
		dir, file, ok := strings.Cut(obj.Key, "/")
		raw, prefixed := strings.CutPrefix(dir, p.PMCID+".")
		v, err := strconv.Atoi(raw)
		if !ok || !prefixed || err != nil || v <= 0 || !validMarkerPath(obj.Key) {
			continue
		}
		if v > version {
			version, cloud.article, cloud.files = v, "", nil
		}
		if v != version {
			continue
		}
		if file == dir+".xml" {
			cloud.article = obj.Key
		} else if !strings.HasPrefix(file, dir+".") {
			cloud.files = append(cloud.files, obj)
		}
	}
	if inventory.Truncated {
		p.Sources[i].Status, p.Sources[i].Reason = "limited", "PMC Cloud inventory has more keys than the first page; latest version could not be established"
		cloud.article, cloud.files = "", nil
	} else if version < 0 {
		p.Sources[i].Status, p.Sources[i].Reason = "unavailable", "no version distributed in PMC Cloud; publication supplements may still exist"
	}
	return cloud
}

func markerMatrixName(name string) bool {
	base := strings.ToLower(path.Base(name))
	if ext := path.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	return markerMatrix.MatchString(strings.NewReplacer("_", " ", "-", " ").Replace(base))
}

func markerSupported(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".xlsx", ".csv", ".tsv", ".zip":
		return true
	}
	return false
}

func (c geoClient) markerSupplements(ctx context.Context, p *markerPacket, cloud markerCloud, refs []markerAttachment, local []string) {
	objects := map[string][]markerCloudObject{}
	for _, obj := range cloud.files {
		objects[path.Base(obj.Key)] = append(objects[path.Base(obj.Key)], obj)
	}
	seen := map[string]bool{}
	remoteRead := map[string]bool{}
	references := map[string]markerSource{}
	remaining := int64(markerDownloadLimit)
	decodeBudget := int64(markerDecodeLimit)
	readCount := 0
	addRemote := func(s markerSource, size int64) {
		switch {
		case markerMatrixName(s.Name):
			s.Status, s.Reason = "skipped", "filename indicates counts or an expression matrix"
		case !markerSupported(s.Name):
			s.Status, s.Reason = "unsupported", "not a supported table or table archive"
		case s.URL == "":
			s.Status, s.Reason = "unavailable", "published attachment is not available in the PMC Cloud inventory"
		case strings.EqualFold(path.Ext(s.Name), ".zip") && !strings.Contains(strings.ToLower(s.Name+" "+s.Label), "table"):
			s.Status, s.Reason = "unsupported", "remote ZIP is not identified as a table archive"
		case size > min(markerFileLimit, remaining) || remaining <= 0 || readCount >= markerMaxAttachments || decodeBudget <= 0:
			s.Status, s.Reason = "limited", "remote supplement size or fetch budget exceeded"
		}
		i := p.source(s)
		if s.Status != "" {
			return
		}
		readCount++
		data, err := c.getMarkerFile(ctx, s.URL, min(markerFileLimit, remaining))
		remaining -= int64(len(data))
		p.Sources[i].finish(data, err)
		if err == nil {
			p.readSupplement(i, data, &decodeBudget)
			if p.Sources[i].Status == "read" {
				remoteRead[s.Name] = true
			}
		}
	}
	addCloud := func(s markerSource, obj markerCloudObject) {
		if obj.Key != "" {
			s.URL, s.Origin = cloud.url(obj.Key), "pmc_cloud"
		}
		addRemote(s, obj.Size)
	}
	for _, filename := range local {
		name := filepath.Base(filename)
		i := p.source(markerSource{Kind: "supplement", Origin: "user_supplied", Path: filename, Name: name})
		if markerMatrixName(name) {
			p.Sources[i].Status, p.Sources[i].Reason = "skipped", "filename indicates counts or an expression matrix"
			continue
		}
		if !markerSupported(name) {
			p.Sources[i].Status, p.Sources[i].Reason = "unsupported", "not a supported table or table archive"
			continue
		}
		if decodeBudget <= 0 {
			p.Sources[i].finish(nil, errMarkerLimit)
			continue
		}
		data, err := readLocalMarkerFile(filename)
		p.Sources[i].finish(data, err)
		if err == nil {
			p.readSupplement(i, data, &decodeBudget)
		}
	}
	for _, ref := range refs {
		u, err := url.Parse(ref.href)
		if err != nil {
			continue
		}
		name := path.Base(u.Path)
		var obj markerCloudObject
		if len(objects[name]) == 1 {
			obj = objects[name][0]
		}
		key := obj.Key
		if key == "" {
			key = ref.href
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		s := markerSource{Kind: "supplement", Origin: "article_reference", Name: name, Label: ref.label, Href: ref.href}
		references[name] = s
		addCloud(s, obj)
	}
	for _, obj := range cloud.files {
		name := path.Base(obj.Key)
		if !seen[obj.Key] && markerPossibleSupplement(name) {
			addCloud(markerSource{Kind: "supplement", Name: name}, obj)
		}
	}
	needFallback := len(remoteRead) == 0
	for name := range references {
		needFallback = needFallback || (markerSupported(name) && !markerMatrixName(name) && !remoteRead[name])
	}
	if needFallback && remaining > 0 && readCount < markerMaxAttachments && decodeBudget > 0 {
		cloudRead := remoteRead
		remoteRead = map[string]bool{}
		c.markerBioStudies(ctx, p, func(s markerSource, size int64) {
			if !cloudRead[s.Name] && markerPossibleSupplement(s.Name) {
				ref := references[s.Name]
				s.Label, s.Href = ref.Label, ref.Href
				addRemote(s, size)
			}
		})
	}
}

func markerPossibleSupplement(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".jpg", ".jpeg", ".gif", ".png", ".svg", ".webp", ".tif", ".tiff":
		return false // treat graphics as supplements only when published as such
	}
	return true
}

func (p *markerPacket) readSupplement(i int, data []byte, budget *int64) {
	source := p.Sources[i]
	if int64(len(data)) > *budget {
		p.Sources[i].finish(data, fmt.Errorf("%w: packet processing budget", errMarkerLimit))
		return
	}
	*budget -= int64(len(data))
	var tables []markerTable
	var err error
	switch strings.ToLower(path.Ext(source.Name)) {
	case ".csv", ".tsv":
		var t markerTable
		t, err = markerDelimited(source.Name, data)
		if err == nil {
			tables = []markerTable{t}
		}
	case ".xlsx":
		tables, err = markerWorkbook(data, budget)
	case ".zip":
		var z *markerZIP
		z, err = openMarkerZIP(data, budget)
		if err != nil {
			break
		}
		for _, file := range z.reader.File {
			if z.files[file.Name] == nil {
				continue
			}
			name := path.Base(file.Name)
			j := p.source(markerSource{Kind: "supplement_member", Origin: source.Origin, Name: name,
				URL: source.URL, Path: source.Path, Member: file.Name, Href: source.Href})
			if markerMatrixName(name) {
				p.Sources[j].Status, p.Sources[j].Reason = "skipped", "filename indicates counts or an expression matrix"
			} else if !markerSupported(name) || strings.EqualFold(path.Ext(name), ".zip") {
				p.Sources[j].Status, p.Sources[j].Reason = "unsupported", "not a supported table member"
			} else {
				member, memberErr := z.read(file.Name)
				p.Sources[j].finish(member, memberErr)
				if memberErr == nil {
					p.readSupplement(j, member, budget)
				}
			}
		}
	}
	p.Sources[i].finish(data, err)
	for _, t := range tables {
		p.addTable(source.ID, t)
	}
}

type markerHTTPError int

func (e markerHTTPError) Error() string { return fmt.Sprintf("HTTP %d", e) }

func (s *markerSource) finish(data []byte, err error) {
	if data != nil {
		s.SHA256 = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	s.Status = "read"
	if err == nil {
		return
	}
	s.Status, s.Reason = "failed", err.Error()
	var status markerHTTPError
	if errors.Is(err, errMarkerLimit) {
		s.Status = "limited"
	} else if errors.As(err, &status) {
		switch int(status) {
		case http.StatusNotFound, http.StatusGone:
			s.Status = "unavailable"
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests:
			s.Status = "blocked"
		}
	}
}

func (c geoClient) getMarkerFile(ctx context.Context, address string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := c.get(ctx, address)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, markerHTTPError(res.StatusCode)
	}
	return readMarkerBytes(res.Body, limit)
}

func readLocalMarkerFile(name string) ([]byte, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular user-supplied file")
	}
	return readMarkerBytes(f, markerFileLimit)
}

func readMarkerBytes(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: file is larger than %d bytes", errMarkerLimit, limit)
	}
	return data, err
}

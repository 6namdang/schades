package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

type pubmedBody struct {
	PMID       string `json:"pmid"`
	PMCID      string `json:"pmcid,omitempty"`
	Title      string `json:"title,omitempty"`
	Body       string `json:"body,omitempty"`
	BodySource string `json:"body_source,omitempty"`
	Available  bool   `json:"available"`
	BodyError  string `json:"body_error,omitempty"`
	Source     string `json:"source_url,omitempty"`
}

func (c geoClient) pubmedBody(ctx context.Context, pmid string) (pubmedBody, error) {
	result := pubmedBody{PMID: pmid}
	pmcid, err := c.pubmedPMCID(ctx, pmid)
	if err != nil {
		return pubmedBody{}, err
	}
	if pmcid == "" {
		result.BodyError = "no public PMC full text is linked to this PMID"
		return result, nil
	}
	result.PMCID = "PMC" + pmcid
	result.Source = strings.TrimRight(c.pmc, "/") + "/articles/" + result.PMCID + "/"
	title, body, err := c.pmcXMLBody(ctx, pmcid)
	if err != nil {
		return pubmedBody{}, err
	}
	result.Title = title
	if body != "" {
		result.Body, result.BodySource, result.Available = body, "pmc-xml", true
		return result, nil
	}
	body, err = c.pmcHTMLBody(ctx, result.PMCID)
	if err != nil {
		return pubmedBody{}, err
	}
	if body == "" {
		result.BodyError = "PMC has a record for this PMID but no public full-text body"
		return result, nil
	}
	result.Body, result.BodySource, result.Available = body, "pmc-html", true
	return result, nil
}

func (c geoClient) pubmedPMCID(ctx context.Context, pmid string) (string, error) {
	var response struct {
		LinkSets []struct {
			LinkSetDBs []struct {
				LinkName string   `json:"linkname"`
				Links    []string `json:"links"`
			} `json:"linksetdbs"`
		} `json:"linksets"`
	}
	err := c.entrez(ctx, "elink.fcgi", url.Values{
		"dbfrom":   {"pubmed"},
		"db":       {"pmc"},
		"linkname": {"pubmed_pmc"},
		"id":       {pmid},
	}, &response)
	if err != nil {
		return "", err
	}
	for _, set := range response.LinkSets {
		for _, db := range set.LinkSetDBs {
			if db.LinkName == "pubmed_pmc" && len(db.Links) > 0 {
				return db.Links[0], nil
			}
		}
	}
	return "", nil
}

func (c geoClient) pmcXMLBody(ctx context.Context, pmcid string) (string, string, error) {
	data, err := c.entrezXML(ctx, "efetch.fcgi", url.Values{
		"db":      {"pmc"},
		"id":      {pmcid},
		"retmode": {"xml"},
	})
	if err != nil {
		return "", "", err
	}
	var set struct {
		Articles []struct {
			Front struct {
				Meta struct {
					Title string `xml:"title-group>article-title"`
				} `xml:"article-meta"`
			} `xml:"front"`
			Body struct {
				Inner string `xml:",innerxml"`
			} `xml:"body"`
		} `xml:"article"`
	}
	if err := xml.Unmarshal(data, &set); err != nil {
		return "", "", fmt.Errorf("invalid PMC full-text XML: %w", err)
	}
	if len(set.Articles) == 0 {
		return "", "", nil
	}
	article := set.Articles[0]
	return xmlPlain(article.Front.Meta.Title), xmlPlain(article.Body.Inner), nil
}

func (c geoClient) pmcHTMLBody(ctx context.Context, pmcid string) (string, error) {
	if c.pmc == "" {
		return "", errors.New("PMC full-text source is not configured")
	}
	res, err := c.get(ctx, strings.TrimRight(c.pmc, "/")+"/articles/"+url.PathEscape(pmcid)+"/")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return "", nil
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("PMC full-text page returned HTTP %d", res.StatusCode)
	}
	data, err := readGEOMetadata(res.Body)
	if err != nil {
		return "", err
	}
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return "", fmt.Errorf("invalid PMC full-text page: %w", err)
	}
	node := findArticleBody(doc)
	if node == nil {
		return "", nil
	}
	return tidyHTMLText(htmlText(node)), nil
}

func tidyHTMLText(text string) string {
	for _, mark := range []string{".", ",", ";", ":", ")", "]"} {
		text = strings.ReplaceAll(text, " "+mark, mark)
	}
	return strings.ReplaceAll(text, "( ", "(")
}

func findArticleBody(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "section" {
		for _, attr := range n.Attr {
			if attr.Key == "class" && strings.Contains(attr.Val, "main-article-body") {
				return n
			}
		}
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if found := findArticleBody(child); found != nil {
			return found
		}
	}
	return nil
}

func htmlText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(n)
	return xmlPlain(b.String())
}
